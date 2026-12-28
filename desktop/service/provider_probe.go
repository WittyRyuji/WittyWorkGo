/*
    WITTYCODE APPLICATION

	ProviderService cold-start disk model cache, background live-probe retry orchestration, and capability lookup

    File    : desktop/service/provider_probe.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:45
	Note	: Non-sensitive model metadata caches in <DataLocal>/cache/provider_models.json and self-heals via bounded background retries.
*/

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"wittycode/core/provider"
	"wittycode/core/provider/acp"
)

// modelCachePath returns <DataLocal>/cache/provider_models.json for non-sensitive cold-start model caching.
// modelCachePath 返回用于冷启动秒级恢复模型目录的本地缓存文件路径 <DataLocal>/cache/provider_models.json。
func (p *Provider) modelCachePath() string {
	if p.local == nil {
		return ""
	}
	return p.local.CacheProviderModelsFile()
}

// loadModelCache hydrates cached non-sensitive provider model configs from disk into memory.
// loadModelCache 在服务初始化时从本地磁盘缓存恢复各后端的已知模型列表。
func (p *Provider) loadModelCache() {
	path := p.modelCachePath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var doc providerModelCacheFile
	if json.Unmarshal(raw, &doc) != nil || len(doc.Providers) == 0 {
		return
	}
	restoredVariantsByProfile := make(map[string]map[string]map[string]string)
	p.mu.Lock()
	for k, v := range doc.Providers {
		if len(v) == 0 {
			continue
		}
		if strings.HasPrefix(k, "acp-") {
			profileID := strings.TrimPrefix(k, "acp-")
			if isDefaultACPPlaceholder(v, profileID) {
				continue
			}
			savedVariants := extractEffortVariants(profileID, v)
			// Fold effort-suffixed ACP model entries (such as AGY's High/XHigh/Medium/Low variants) immediately on cold load.
			folded, foldedVariants := acp.FoldModelInfos(profileID, configsToACPModelInfos(profileID, v))
			mergedVariants := mergeEffortVariantMaps(savedVariants, stringifyEffortVariants(foldedVariants))
			if len(mergedVariants) > 0 {
				restoredVariantsByProfile[profileID] = mergedVariants
			}
			if len(folded) > 0 {
				cfgs := modelInfosToConfigs(folded)
				attachEffortVariants(profileID, cfgs, mergedVariants)
				p.modelCache[k] = cfgs
				continue
			}
		}
		p.modelCache[k] = cloneModelConfigs(v)
	}
	p.mu.Unlock()

	// Warm the live ACP Host memory cache (and effort-variant wire map) from disk so Switcher.Models and RunAgent work in <1ms.
	if p.acp != nil {
		for k, v := range doc.Providers {
			if !strings.HasPrefix(k, "acp-") {
				continue
			}
			profileID := strings.TrimPrefix(k, "acp-")
			if isDefaultACPPlaceholder(v, profileID) {
				continue
			}
			if variants := restoredVariantsByProfile[profileID]; len(variants) > 0 {
				p.acp.SeedEffortVariants(profileID, variants)
			}
			p.acp.SeedCachedModels(profileID, configsToACPModelInfos(profileID, v))
		}
	}
}

// lookupModelCapabilities resolves cached or configured model capabilities (including SupportsImages and ContextWindow) with zero network I/O.
// lookupModelCapabilities 零网络解析模型缓存或 BYOK 配置中的真实多模态与上下文窗口能力，避免历史图片在跨轮清洗时被误剥离。
func (p *Provider) lookupModelCapabilities(modelID string) (provider.Capabilities, bool) {
	want := strings.TrimSpace(modelID)
	if want == "" {
		return provider.Capabilities{}, false
	}
	toCaps := func(cfg ProviderModelConfigDTO) provider.Capabilities {
		effs := make([]provider.Effort, 0, len(cfg.Efforts))
		for _, e := range cfg.Efforts {
			if norm := provider.NormalizeEffort(e); norm != "" {
				effs = append(effs, norm)
			}
		}
		return provider.Capabilities{
			ContextWindow: cfg.ContextWindow, LongContextThreshold: cfg.LongContextThreshold,
			MaxOutput:     cfg.MaxOutput,
			Images:        cfg.SupportsImages,
			Tools:         true,
			Efforts:       effs,
			DefaultEffort: provider.NormalizeEffort(cfg.DefaultReasoning),
		}
	}
	p.mu.Lock()
	for _, list := range p.modelCache {
		for _, cfg := range list {
			if strings.EqualFold(strings.TrimSpace(cfg.ID), want) {
				p.mu.Unlock()
				return toCaps(cfg), true
			}
		}
	}
	p.mu.Unlock()

	if p.acp != nil && strings.HasPrefix(strings.ToLower(want), "acp:") {
		rest := want[4:]
		if profID, _, ok := strings.Cut(rest, ":"); ok && profID != "" {
			for _, mi := range p.acp.CachedProfileModels(profID) {
				if strings.EqualFold(strings.TrimSpace(mi.ID), want) {
					return mi.Caps, true
				}
			}
		}
	}
	if p.api != nil && strings.HasPrefix(strings.ToLower(want), "api:") {
		_, wantTail, _ := strings.Cut(want, ":")
		if list, err := p.api.Models(context.Background()); err == nil {
			for _, mi := range list {
				if strings.EqualFold(strings.TrimSpace(mi.ID), want) {
					return mi.Caps, true
				}
			}
			// Mirror api.Client.lookupModel shorthand matching: api:<customID> or api:<nativeModel>.
			for _, mi := range list {
				id := strings.TrimSpace(mi.ID)
				customTail := ""
				if strings.HasPrefix(strings.ToLower(id), "api:") {
					if _, afterProv, ok := strings.Cut(id[4:], ":"); ok {
						customTail = afterProv
					}
				}
				if (customTail != "" && strings.EqualFold(customTail, wantTail)) ||
					strings.EqualFold(strings.TrimSpace(mi.NativeID), wantTail) {
					return mi.Caps, true
				}
			}
		}
	}
	return provider.Capabilities{}, false
}

// saveModelCacheLocked atomically persists p.modelCache to <DataLocal>/cache/provider_models.json. Caller holds p.mu.
// saveModelCacheLocked 原子落盘本地模型目录缓存；调用方必须持有 p.mu。
func (p *Provider) saveModelCacheLocked() error {
	path := p.modelCachePath()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	doc := providerModelCacheFile{
		UpdatedAt: time.Now().Unix(),
		Providers: p.modelCache,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.WriteFile(path, raw, 0o644)
		_ = os.Remove(tmp)
	}
	return nil
}

// getCachedModels returns a defensive copy of cached models for providerKey.
// getCachedModels 返回指定提供商缓存模型配置的只读副本。
func (p *Provider) getCachedModels(providerKey string) []ProviderModelConfigDTO {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloneModelConfigs(p.modelCache[providerKey])
}

// setCachedModels replaces one providerKey's cached models and persists the cache file.
// setCachedModels 更新单个提供商的模型缓存并原子写入磁盘。
func (p *Provider) setCachedModels(providerKey string, models []ProviderModelConfigDTO) {
	p.mu.Lock()
	p.modelCache[providerKey] = cloneModelConfigs(models)
	_ = p.saveModelCacheLocked()
	p.mu.Unlock()
}

// clearCachedModels removes one providerKey from the local model cache on sign-out or removal.
// clearCachedModels 在登出或移除后端时清理对应的模型缓存条目。
func (p *Provider) clearCachedModels(providerKey string) {
	p.mu.Lock()
	if _, ok := p.modelCache[providerKey]; ok {
		delete(p.modelCache, providerKey)
		_ = p.saveModelCacheLocked()
	}
	p.mu.Unlock()
}

// applyProbeState overlays the latest background reachability check onto a provider summary entry.
// applyProbeState 将最近一次后台实时连通性探测的失败状态叠加到提供商摘要条目上。
func (p *Provider) applyProbeState(entry *ProviderSummaryDTO) {
	if entry == nil {
		return
	}
	p.mu.Lock()
	st, ok := p.probeState[entry.ID]
	p.mu.Unlock()
	if ok && st.Unreachable {
		entry.Status = "error"
		entry.Enabled = false
		entry.ErrorText = st.ErrorText
	}
}

// clearProbeState removes any recorded unreachable state for providerKey after sign-out, edit, or sign-in.
// clearProbeState 在登出、重新登录或编辑配置后清除该提供商记录的不可达状态。
func (p *Provider) clearProbeState(providerKey string) {
	p.mu.Lock()
	delete(p.probeState, providerKey)
	p.mu.Unlock()
}

// formatProbeError translates raw network/OAuth/ACP probe errors into a compact single-line user diagnostic.
// formatProbeError 将底层网络、OAuth 刷新或 ACP 探测失败转化为简洁单行诊断文本。
func formatProbeError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return "unreachable"
	}
	if idx := strings.IndexByte(msg, '\n'); idx >= 0 {
		msg = strings.TrimSpace(msg[:idx])
	}
	if len(msg) > 160 {
		msg = msg[:157] + "..."
	}
	return msg
}

// bgContext returns the app-scoped background context cancelled on Bundle.Close().
// bgContext 返回随桌面应用关闭一起取消的后台任务上下文。
func (p *Provider) bgContext() context.Context {
	p.mu.Lock()
	c := p.appCtx
	p.mu.Unlock()
	if c == nil {
		return context.Background()
	}
	return c
}

// setAppContext injects the cancellable app-lifetime context into Provider background goroutines.
// setAppContext 注入与应用生命周期绑定的可取消上下文，确保退出时中止 OAuth 轮询与后台探活。
func (p *Provider) setAppContext(ctx context.Context) {
	if ctx == nil {
		return
	}
	p.mu.Lock()
	p.appCtx = ctx
	p.mu.Unlock()
}

// defaultProviderWarmProbeDelay delays background live ACP/OAuth subprocess probing briefly when disk model cache is already warm
// so cold-start UI paint and session hydration run with zero subprocess/CPU contention.
// defaultProviderWarmProbeDelay 在磁盘模型缓存已热时将后台实时探测延迟 1.5 秒，避免启动首屏渲染与外部 ACP 子进程争抢 CPU/磁盘。
var defaultProviderWarmProbeDelay = 1500 * time.Millisecond

// triggerBackgroundModelRefresh asynchronously verifies live reachability and refreshes catalogs without blocking startup.
// Any unreachable provider automatically retries up to 3 times in the background before surfacing an error status.
// triggerBackgroundModelRefresh 在后台并行校验所有已配置 OAuth / BYOK / ACP 后端的真实连通性与模型清单；连不上时自动后台重试 3 次，状态或清单变更时立即推送前端修正。
func (p *Provider) triggerBackgroundModelRefresh() {
	p.mu.Lock()
	if p.bgRefreshRunning || (!p.lastBgRefresh.IsZero() && time.Since(p.lastBgRefresh) < providerModelCacheCooldown) {
		p.mu.Unlock()
		return
	}
	warmCache := len(p.modelCache) > 0
	p.bgRefreshRunning = true
	p.mu.Unlock()

	go func() {
		defer func() {
			p.mu.Lock()
			p.bgRefreshRunning = false
			p.lastBgRefresh = time.Now()
			p.mu.Unlock()
		}()

		bgCtx := p.bgContext()
		if warmCache && defaultProviderWarmProbeDelay > 0 {
			timer := time.NewTimer(defaultProviderWarmProbeDelay)
			select {
			case <-bgCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}

		ctx, cancel := context.WithTimeout(bgCtx, 120*time.Second)
		defer cancel()
		p.runLiveProbe(ctx, providerBgProbeMaxRetries)
	}()
}

// isNonRetryableProbeError reports whether a probe failure is permanent and should skip background reconnect retries.
// isNonRetryableProbeError 判断探测错误是否属于永久性凭据或本地缺失错误（如已登出、invalid_grant），此类错误无需无意义重试。
func isNonRetryableProbeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(err.Error()))
	for _, marker := range []string{
		"not signed in",
		"invalid_grant",
		"plan scope not granted",
		"sign in again",
		"executable file not found",
		"not found in path",
	} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}

// probeWithRetries executes one provider health/catalog check with up to maxRetries background retries on transient failures.
// probeWithRetries 对单个提供商执行带退避等待的连通性探测；遇瞬态网络或超时故障最多自动重试 maxRetries 次。
func probeWithRetries[T any](
	ctx context.Context,
	maxRetries int,
	delays []time.Duration,
	attemptTimeout time.Duration,
	fn func(context.Context) (T, error),
) (T, error) {
	var zero T
	if maxRetries < 0 {
		maxRetries = 0
	}
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		aCtx, aCancel := context.WithTimeout(ctx, attemptTimeout)
		val, err := fn(aCtx)
		aCancel()
		if err == nil {
			return val, nil
		}
		lastErr = err
		if attempt >= maxRetries || isNonRetryableProbeError(err) || ctx.Err() != nil {
			break
		}
		wait := 2 * time.Second
		if attempt < len(delays) {
			wait = delays[attempt]
		} else if len(delays) > 0 {
			wait = delays[len(delays)-1]
		}
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return zero, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return zero, lastErr
}

// commitProviderProbeResult merges one provider's settled probe outcome into cache/probeState and immediately emits EventAuth if changed.
// commitProviderProbeResult 将单个提供商探测完成的结果增量写入缓存与状态表，并在变化时立即推送 EventAuth，无需等待其他慢速重试协程。
func (p *Provider) commitProviderProbeResult(
	providerKey string,
	nextCfgs []ProviderModelConfigDTO,
	probeErr error,
	now time.Time,
) bool {
	changed := false
	cacheChanged := false
	p.mu.Lock()
	if probeErr == nil {
		if len(nextCfgs) > 0 && !modelConfigsEqual(p.modelCache[providerKey], nextCfgs) {
			p.modelCache[providerKey] = cloneModelConfigs(nextCfgs)
			cacheChanged = true
			changed = true
		}
		if prevSt, had := p.probeState[providerKey]; had && prevSt.Unreachable {
			changed = true
		}
		delete(p.probeState, providerKey)
	} else {
		nextSt := providerProbeState{
			Unreachable: true,
			ErrorText:   formatProbeError(probeErr),
			CheckedAt:   now,
		}
		prevSt := p.probeState[providerKey]
		if !prevSt.Unreachable || prevSt.ErrorText != nextSt.ErrorText {
			changed = true
		}
		p.probeState[providerKey] = nextSt
	}
	if cacheChanged {
		_ = p.saveModelCacheLocked()
	}
	p.mu.Unlock()

	if changed {
		emitEvent(p.events, EventAuth, AuthProgressDTO{Backend: "catalog", State: "models_refreshed"})
	}
	return changed
}

// runLiveProbe performs real non-fallback connectivity & catalog checks for all signed-in OAuth, BYOK API, and detected ACP providers.
// Each provider runs concurrently with up to maxRetries automatic retries on transient failures and commits its result incrementally.
// runLiveProbe 并行执行所有已登录 OAuth、BYOK API 与已启用 ACP 后端的真实连通性探测，每个通道在瞬态失败时最多自动重试 maxRetries 次并增量推送前端。
func (p *Provider) runLiveProbe(ctx context.Context, maxRetries int) bool {
	var wg sync.WaitGroup
	var anyChangedMu sync.Mutex
	anyChanged := false
	markChanged := func(c bool) {
		if !c {
			return
		}
		anyChangedMu.Lock()
		anyChanged = true
		anyChangedMu.Unlock()
	}

	p.mu.Lock()
	delays := append([]time.Duration(nil), p.probeRetryDelays...)
	p.mu.Unlock()

	if p.gpt != nil {
		if st, _ := p.gpt.AccountStatus(ctx); st.State == "signed_in" {
			wg.Add(1)
			go func() {
				defer wg.Done()
				models, err := probeWithRetries(ctx, maxRetries, delays, 20*time.Second, func(aCtx context.Context) ([]provider.ModelInfo, error) {
					return p.gpt.FetchLiveModels(aCtx)
				})
				// Re-check sign-in state to avoid writing stale state if user signed out mid-probe.
				if cur, _ := p.gpt.AccountStatus(ctx); cur.State != "signed_in" {
					return
				}
				if err == nil && len(models) > 0 {
					markChanged(p.commitProviderProbeResult("oauth-chatgpt", modelInfosToConfigs(models), nil, time.Now()))
				} else {
					if err == nil {
						err = fmt.Errorf("remote catalog returned no models")
					}
					markChanged(p.commitProviderProbeResult("oauth-chatgpt", nil, err, time.Now()))
				}
			}()
		}
	}

	if p.grok != nil {
		if st, _ := p.grok.AccountStatus(ctx); st.State == "signed_in" {
			wg.Add(1)
			go func() {
				defer wg.Done()
				models, err := probeWithRetries(ctx, maxRetries, delays, 20*time.Second, func(aCtx context.Context) ([]provider.ModelInfo, error) {
					return p.grok.FetchLiveModels(aCtx)
				})
				if cur, _ := p.grok.AccountStatus(ctx); cur.State != "signed_in" {
					return
				}
				if err == nil && len(models) > 0 {
					markChanged(p.commitProviderProbeResult("oauth-grok", modelInfosToConfigs(models), nil, time.Now()))
				} else {
					if err == nil {
						err = fmt.Errorf("remote catalog returned no models")
					}
					markChanged(p.commitProviderProbeResult("oauth-grok", nil, err, time.Now()))
				}
			}()
		}
	}

	if p.api != nil {
		if groups, err := p.api.Providers(); err == nil {
			for _, g := range groups {
				gid := g.ID
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, pErr := probeWithRetries(ctx, maxRetries, delays, 10*time.Second, func(aCtx context.Context) (time.Duration, error) {
						return p.api.ProbeProvider(aCtx, gid)
					})
					markChanged(p.commitProviderProbeResult(gid, nil, pErr, time.Now()))
				}()
			}
		}
	}

	if p.acp != nil {
		for _, id := range []string{"antigravity", "devin", "factory"} {
			st, err := p.AcpStatus(id)
			if err != nil || !st.Found || !st.Enabled {
				continue
			}
			pid := id
			wg.Add(1)
			go func() {
				defer wg.Done()
				timeout := 15 * time.Second
				if pid == "devin" {
					timeout = 35 * time.Second
				}
				probed, pErr := probeWithRetries(ctx, maxRetries, delays, timeout, func(aCtx context.Context) ([]provider.ModelInfo, error) {
					return p.acp.ProbeModels(aCtx, pid, true)
				})
				if pErr == nil {
					cfgs := modelInfosToConfigs(probed)
					if isDefaultACPPlaceholder(cfgs, pid) {
						cfgs = nil
					} else {
						attachEffortVariants(pid, cfgs, p.acp.ProfileEffortVariants(pid))
					}
					markChanged(p.commitProviderProbeResult("acp-"+pid, cfgs, nil, time.Now()))
				} else {
					markChanged(p.commitProviderProbeResult("acp-"+pid, nil, pErr, time.Now()))
				}
			}()
		}
	}

	wg.Wait()

	p.mu.Lock()
	p.lastBgRefresh = time.Now()
	p.mu.Unlock()
	return anyChanged
}

// cloneModelConfigs creates a defensive deep copy of ProviderModelConfigDTO entries including slices and variant maps.
// cloneModelConfigs 返回模型配置切片的深拷贝（含思考档位切片与底层变体映射表），防止并发读写竞态。
func cloneModelConfigs(in []ProviderModelConfigDTO) []ProviderModelConfigDTO {
	if len(in) == 0 {
		return nil
	}
	out := make([]ProviderModelConfigDTO, len(in))
	for i, c := range in {
		cp := c
		if len(c.Efforts) > 0 {
			cp.Efforts = append([]string(nil), c.Efforts...)
		}
		if len(c.AvailableEfforts) > 0 {
			cp.AvailableEfforts = append([]string(nil), c.AvailableEfforts...)
		}
		if len(c.EffortVariants) > 0 {
			vm := make(map[string]string, len(c.EffortVariants))
			for ek, ev := range c.EffortVariants {
				vm[ek] = ev
			}
			cp.EffortVariants = vm
		}
		out[i] = cp
	}
	return out
}

// modelConfigsEqual reports whether two provider model config slices have identical IDs, labels, capabilities, and variant maps.
// modelConfigsEqual 比较两份模型配置清单（含思考档位与底层变体映射）是否完全一致，用于避免无变更时的冗余前端刷新。
func modelConfigsEqual(a, b []ProviderModelConfigDTO) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Label != b[i].Label ||
			a[i].ContextWindow != b[i].ContextWindow ||
			a[i].MaxOutput != b[i].MaxOutput ||
			a[i].DefaultReasoning != b[i].DefaultReasoning ||
			a[i].SupportsImages != b[i].SupportsImages ||
			len(a[i].Efforts) != len(b[i].Efforts) ||
			len(a[i].EffortVariants) != len(b[i].EffortVariants) {
			return false
		}
		for j := range a[i].Efforts {
			if a[i].Efforts[j] != b[i].Efforts[j] {
				return false
			}
		}
		for ek, ev := range a[i].EffortVariants {
			if b[i].EffortVariants[ek] != ev {
				return false
			}
		}
	}
	return true
}

// attachEffortVariants attaches per-model effort -> rawWireModelID maps onto folded ACP ProviderModelConfigDTO entries.
// attachEffortVariants 将 ACP 宿主的思考档位底层映射挂接到对应折叠模型配置条目上以便持久化。
func attachEffortVariants(profileID string, cfgs []ProviderModelConfigDTO, variants map[string]map[string]string) {
	if len(cfgs) == 0 || len(variants) == 0 {
		return
	}
	prefix := "acp:" + strings.ToLower(strings.TrimSpace(profileID)) + ":"
	for i := range cfgs {
		native := strings.TrimSpace(cfgs[i].NativeID)
		if native == "" {
			idLow := strings.ToLower(strings.TrimSpace(cfgs[i].ID))
			if strings.HasPrefix(idLow, prefix) {
				native = strings.TrimSpace(cfgs[i].ID[len(prefix):])
			} else {
				native = strings.TrimSpace(cfgs[i].ID)
			}
		}
		key := strings.ToLower(native)
		if effMap := variants[key]; len(effMap) > 0 {
			cp := make(map[string]string, len(effMap))
			for ek, ev := range effMap {
				cp[ek] = ev
			}
			cfgs[i].EffortVariants = cp
		}
	}
}

// extractEffortVariants collects persisted effort -> rawWireModelID maps from cached ACP ProviderModelConfigDTO entries.
// extractEffortVariants 从磁盘缓存的 ACP 模型配置中还原 baseNativeID -> effort -> rawWireModelID 映射表。
func extractEffortVariants(profileID string, cfgs []ProviderModelConfigDTO) map[string]map[string]string {
	if len(cfgs) == 0 {
		return nil
	}
	prefix := "acp:" + strings.ToLower(strings.TrimSpace(profileID)) + ":"
	var out map[string]map[string]string
	for _, c := range cfgs {
		if len(c.EffortVariants) == 0 {
			continue
		}
		native := strings.TrimSpace(c.NativeID)
		if native == "" {
			idLow := strings.ToLower(strings.TrimSpace(c.ID))
			if strings.HasPrefix(idLow, prefix) {
				native = strings.TrimSpace(c.ID[len(prefix):])
			} else {
				native = strings.TrimSpace(c.ID)
			}
		}
		key := strings.ToLower(native)
		if key == "" {
			continue
		}
		if out == nil {
			out = make(map[string]map[string]string)
		}
		cp := make(map[string]string, len(c.EffortVariants))
		for ek, ev := range c.EffortVariants {
			cp[ek] = ev
		}
		out[key] = cp
	}
	return out
}

// stringifyEffortVariants converts typed provider.Effort variant maps returned by FoldModelInfos into plain string maps.
// stringifyEffortVariants 将 FoldModelInfos 返回的强类型思考档位映射转换为字符串键映射以便合并与序列化。
func stringifyEffortVariants(in map[string]map[provider.Effort]string) map[string]map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]map[string]string, len(in))
	for baseKey, effMap := range in {
		if len(effMap) == 0 {
			continue
		}
		cp := make(map[string]string, len(effMap))
		for eff, wire := range effMap {
			cp[string(eff)] = wire
		}
		out[strings.ToLower(strings.TrimSpace(baseKey))] = cp
	}
	return out
}

// mergeEffortVariantMaps combines persisted and freshly folded effort variant maps, preferring non-empty entries from overlay.
// mergeEffortVariantMaps 合并磁盘恢复的变体映射与现场折叠映射，优先保留新解析出的非空映射项。
func mergeEffortVariantMaps(base, overlay map[string]map[string]string) map[string]map[string]string {
	if len(base) == 0 && len(overlay) == 0 {
		return nil
	}
	out := make(map[string]map[string]string, len(base)+len(overlay))
	for _, src := range []map[string]map[string]string{base, overlay} {
		for bk, effMap := range src {
			if len(effMap) == 0 {
				continue
			}
			dst := out[bk]
			if dst == nil {
				dst = make(map[string]string, len(effMap))
				out[bk] = dst
			}
			for ek, ev := range effMap {
				if strings.TrimSpace(ev) != "" {
					dst[ek] = ev
				}
			}
		}
	}
	return out
}

// isDefaultACPPlaceholder reports whether cfgs is empty or holds only the synthetic single-entry ACP fallback "acp:<profileID>".
// isDefaultACPPlaceholder 判断 ACP 模型配置列表是否为空或仅包含合成占位项 "acp:<profileID>"，避免覆盖有效磁盘缓存。
func isDefaultACPPlaceholder(cfgs []ProviderModelConfigDTO, profileID string) bool {
	if len(cfgs) == 0 {
		return true
	}
	return len(cfgs) == 1 && strings.EqualFold(strings.TrimSpace(cfgs[0].ID), "acp:"+strings.TrimSpace(profileID))
}

// configsToACPModelInfos converts cached ProviderModelConfigDTO entries back into provider.ModelInfo rows for ACP Host startup warmup.
// configsToACPModelInfos 将磁盘缓存中的模型配置行还原为 provider.ModelInfo，供启动时预热 ACP Host 内存目录。
func configsToACPModelInfos(profileID string, cfgs []ProviderModelConfigDTO) []provider.ModelInfo {
	out := make([]provider.ModelInfo, 0, len(cfgs))
	provName := acpDisplayName(profileID)
	prefixLower := "acp:" + strings.ToLower(strings.TrimSpace(profileID)) + ":"
	for _, c := range cfgs {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			continue
		}
		native := id
		if strings.HasPrefix(strings.ToLower(id), prefixLower) {
			native = id[len(prefixLower):]
		}
		efforts := make([]provider.Effort, 0, len(c.Efforts))
		for _, ef := range c.Efforts {
			if norm := provider.NormalizeEffort(ef); norm != "" {
				efforts = append(efforts, norm)
			}
		}
		out = append(out, provider.ModelInfo{
			ID:           id,
			NativeID:     native,
			DisplayName:  strings.TrimSpace(c.Label),
			ProviderID:   "acp:" + profileID,
			ProviderName: provName,
			Kind:         provider.BackendACP,
			Caps: provider.Capabilities{
				ContextWindow: c.ContextWindow,
				MaxOutput:     c.MaxOutput,
				Images:        c.SupportsImages,
				Tools:         true,
				Efforts:       efforts,
				DefaultEffort: provider.NormalizeEffort(c.DefaultReasoning),
			},
		})
	}
	return out
}

// configModelLabels extracts labels from ProviderModelConfigDTO slices.
// configModelLabels 从模型配置行切片中提取显示名列表。
func configModelLabels(models []ProviderModelConfigDTO) []string {
	out := make([]string, 0, len(models))
	for _, m := range models {
		if m.Label != "" {
			out = append(out, m.Label)
		} else if m.ID != "" {
			out = append(out, m.ID)
		}
	}
	return out
}

//endregion -----------------------------------------------------------------
