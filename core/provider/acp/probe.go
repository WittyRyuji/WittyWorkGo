/*
    WITTYCODE APPLICATION

	ACP CLI capability probing, config-option model discovery, and reasoning effort folding

    File    : core/provider/acp/probe.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 05:25
	Note	: Pure Go layer 0 ACP capability prober and reasoning effort folder; split cleanly from protocol.go.
*/

package acp

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"wittycode/core/provider"
)

// region Model Discovery & Effort Folding ----------------------------------
// probeACPModels performs ACP initialize + session/new over stdio to collect advertised models without running a prompt.
// probeACPModels 通过标准 ACP initialize + session/new 握手探测外部代理支持的模型清单（兼容 availableModels 与 Devin configOptions）。
func probeACPModels(
	ctx context.Context,
	h *Host,
	profile Profile,
	stdout io.ReadCloser,
	stdin io.WriteCloser,
	getCLIMeta func() map[string]devinCLIMeta,
) ([]provider.ModelInfo, error) {
	rpc := provider.NewRPCClient(stdout, stdin, nil, nil)
	defer func() { _ = rpc.Close() }()

	var initRes acpInitializeResult
	if err := rpc.Call(ctx, "initialize", acpInitializeParams{
		ProtocolVersion: profile.ProtocolVersion,
		ClientCapabilities: &acpClientCapabilities{
			FS:          &acpFSCapabilities{ReadTextFile: false, WriteTextFile: false},
			Terminal:    false,
			Elicitation: &acpElicitationCapabilities{Form: map[string]any{}},
		},
		ClientInfo: acpClientInfo{
			Name:    h.clientName,
			Version: h.clientVersion,
		},
	}, &initRes); err != nil {
		return nil, err
	}

	probeCWD := "."
	if strings.EqualFold(profile.ID, "devin") {
		// Isolate Devin's scratch model probe in a clean temp directory so it never indexes the active workspace.
		scratchDir := filepath.Join(os.TempDir(), "wittycode-devin-probe")
		if mkErr := os.MkdirAll(scratchDir, 0o755); mkErr == nil {
			probeCWD = scratchDir
		}
	} else if wd, wdErr := os.Getwd(); wdErr == nil && strings.TrimSpace(wd) != "" {
		probeCWD = wd
	}
	var newRes acpSessionNewResult
	if err := rpc.Call(ctx, "session/new", acpSessionNewParams{
		CWD:        probeCWD,
		MCPServers: []any{},
	}, &newRes); err != nil {
		return nil, err
	}
	probeSID := strings.TrimSpace(newRes.SessionID)
	if probeSID != "" {
		defer func() {
			delCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = rpc.Call(delCtx, "session/delete", acpSessionDeleteParams{SessionID: probeSID}, nil)
		}()
	}

	if rawModels := extractRawACPModels(newRes); len(rawModels) > 0 {
		folded, variants := buildFoldedACPModels(profile, rawModels)
		h.setEffortVariants(profile.ID, variants)
		return folded, nil
	}

	if hasConfigOption(newRes.ConfigOptions, "model") {
		var cliMeta map[string]devinCLIMeta
		if getCLIMeta != nil {
			cliMeta = getCLIMeta()
		}
		return probeConfigOptionModels(ctx, rpc, profile, probeSID, newRes.ConfigOptions, cliMeta), nil
	}
	return nil, nil
}

// probeConfigOptionModels extracts Devin-style configOptions models and reads per-model thought_level selections.
// probeConfigOptionModels 从 Devin 风格 configOptions 提取账号可用模型（过滤 fusion-* 组合）并探测各模型真实思考档位。
func probeConfigOptionModels(
	ctx context.Context,
	rpc *provider.RPCClient,
	profile Profile,
	sessionID string,
	initialOpts []acpConfigOption,
	cliMeta map[string]devinCLIMeta,
) []provider.ModelInfo {
	modelOpt := findConfigOption(initialOpts, "model")
	if modelOpt == nil || len(modelOpt.Options) == 0 {
		return nil
	}

	type rawEntry struct {
		id                string
		name              string
		supportsImages    bool
		hasSupportsImages bool
	}
	entries := make([]rawEntry, 0, len(modelOpt.Options))
	seen := make(map[string]struct{}, len(modelOpt.Options))
	for _, ch := range modelOpt.Options {
		val := strings.TrimSpace(ch.Value)
		if val == "" || strings.HasPrefix(strings.ToLower(val), "fusion-") {
			continue
		}
		if _, dup := seen[val]; dup {
			continue
		}
		seen[val] = struct{}{}
		name := strings.TrimSpace(ch.Name)
		if name == "" {
			name = val
		}
		supportsImages := true
		hasSupportsImages := false
		if ch.Meta != nil && ch.Meta.SupportsImages != nil {
			supportsImages = *ch.Meta.SupportsImages
			hasSupportsImages = true
		}
		entries = append(entries, rawEntry{
			id:                val,
			name:              name,
			supportsImages:    supportsImages,
			hasSupportsImages: hasSupportsImages,
		})
	}

	type thoughtSpec struct {
		efforts       []provider.Effort
		defaultEffort provider.Effort
		probed        bool
	}
	levels := make(map[string]thoughtSpec, len(entries))
	// Seed the initially selected model's thought_level directly from session/new without an extra RPC.
	if curModel := strings.TrimSpace(modelOpt.CurrentValue); curModel != "" {
		effs, defEff := extractConfigThoughtLevels(initialOpts)
		levels[curModel] = thoughtSpec{efforts: effs, defaultEffort: defEff, probed: true}
	}

	// Probe each remaining model's genuine thought_level via session/set_config_option while leaving >=3s for cleanup.
	if sessionID != "" {
		for _, entry := range entries {
			if _, ok := levels[entry.id]; ok {
				continue
			}
			if deadline, hasDeadline := ctx.Deadline(); hasDeadline && time.Until(deadline) < 3*time.Second {
				break
			}
			if ctx.Err() != nil {
				break
			}
			callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			var setRes acpSessionSetConfigOptionResult
			err := rpc.Call(callCtx, "session/set_config_option", acpSessionSetConfigOptionParams{
				SessionID: sessionID,
				ConfigID:  "model",
				Value:     entry.id,
			}, &setRes)
			cancel()
			if err != nil {
				continue
			}
			if len(setRes.ConfigOptions) > 0 {
				effs, defEff := extractConfigThoughtLevels(setRes.ConfigOptions)
				levels[entry.id] = thoughtSpec{efforts: effs, defaultEffort: defEff, probed: true}
			}
		}
	}

	out := make([]provider.ModelInfo, 0, len(entries))
	for _, entry := range entries {
		known := lookupDevinCLIMeta(entry.id, cliMeta)
		spec := levels[entry.id]
		display := cleanDevinDisplayName(entry.id, entry.name, spec.efforts, spec.defaultEffort, known.FamilyLabel)
		info := provider.EnrichModelInfo(provider.ModelInfo{
			ID:           fmt.Sprintf("acp:%s:%s", profile.ID, entry.id),
			NativeID:     entry.id,
			DisplayName:  display,
			ProviderID:   "acp:" + profile.ID,
			ProviderName: profile.Name,
			Kind:         provider.BackendACP,
			Caps: provider.Capabilities{
				ContextWindow: known.ContextWindow,
				MaxOutput:     known.MaxOutput,
				Images:        entry.supportsImages,
				Tools:         true,
				Efforts:       spec.efforts,
				DefaultEffort: spec.defaultEffort,
			},
		})
		// Respect Devin's explicit capability flags when reported (do not let builtin specs overwrite them).
		if entry.hasSupportsImages {
			info.Caps.Images = entry.supportsImages
		}
		if spec.probed && len(spec.efforts) == 0 {
			info.Caps.Efforts = nil
			info.Caps.DefaultEffort = provider.EffortDefault
		}
		out = append(out, info)
	}
	return out
}

// findConfigOption returns the first acpConfigOption with matching id, or nil when absent.
// findConfigOption 按 id 查找 configOptions 中的目标配置项。
func findConfigOption(opts []acpConfigOption, id string) *acpConfigOption {
	for i := range opts {
		if opts[i].ID == id {
			return &opts[i]
		}
	}
	return nil
}

// hasConfigOption reports whether opts contains a config option with matching id and at least one choice.
// hasConfigOption 判断 configOptions 中是否包含指定 id 且非空的可选配置项。
func hasConfigOption(opts []acpConfigOption, id string) bool {
	opt := findConfigOption(opts, id)
	return opt != nil && len(opt.Options) > 0
}

// configOptionCurrentValue returns the trimmed currentValue of the named configOption.
// configOptionCurrentValue 返回指定 configOption 当前选中的配置值。
func configOptionCurrentValue(opts []acpConfigOption, id string) string {
	opt := findConfigOption(opts, id)
	if opt == nil {
		return ""
	}
	return strings.TrimSpace(opt.CurrentValue)
}

// extractConfigThoughtLevels decodes normalized supported efforts and default effort from Devin's thought_level configOption.
// extractConfigThoughtLevels 从 Devin 的 thought_level 配置项提取该模型真实支持的思考档位与默认档位。
func extractConfigThoughtLevels(opts []acpConfigOption) ([]provider.Effort, provider.Effort) {
	opt := findConfigOption(opts, "thought_level")
	if opt == nil || len(opt.Options) == 0 {
		return nil, provider.EffortDefault
	}
	rawVals := make([]string, 0, len(opt.Options))
	for _, ch := range opt.Options {
		if v := strings.TrimSpace(ch.Value); v != "" {
			rawVals = append(rawVals, v)
		}
	}
	efforts := provider.ParseEfforts(rawVals)
	def := provider.NormalizeEffort(opt.CurrentValue)
	if len(efforts) > 0 && def != provider.EffortDefault {
		def = provider.ClampEffort(def, efforts)
	}
	return efforts, def
}

// matchConfigThoughtLevel maps a normalized provider.Effort back to the exact wire value advertised in thought_level options.
// matchConfigThoughtLevel 将规范化的 provider.Effort 映射回 Devin thought_level 下拉项对应的精确协议值（如 off -> none）。
func matchConfigThoughtLevel(opts []acpConfigOption, requested provider.Effort) (string, bool) {
	opt := findConfigOption(opts, "thought_level")
	if opt == nil || len(opt.Options) == 0 {
		return "", false
	}
	efforts, _ := extractConfigThoughtLevels(opts)
	target := requested
	if len(efforts) > 0 {
		target = provider.ClampEffort(requested, efforts)
	}
	for _, ch := range opt.Options {
		val := strings.TrimSpace(ch.Value)
		if val != "" && provider.NormalizeEffort(val) == target {
			return val, true
		}
	}
	return "", false
}

// lookupDevinCLIMeta finds exact model_uid metadata or falls back to the longest matching family slug prefix.
// lookupDevinCLIMeta 优先按精确 model_uid 查找 Devin CLI 元数据，未命中时回退到最长匹配的家族 slug 前缀。
func lookupDevinCLIMeta(modelID string, info map[string]devinCLIMeta) devinCLIMeta {
	if len(info) == 0 {
		return devinCLIMeta{}
	}
	if exact, ok := info[modelID]; ok {
		return exact
	}
	bestSlug := ""
	for slug := range info {
		if strings.HasPrefix(modelID, slug+"-") && len(slug) > len(bestSlug) {
			bestSlug = slug
		}
	}
	if bestSlug != "" {
		return info[bestSlug]
	}
	return devinCLIMeta{}
}

// cleanDevinDisplayName removes a trailing repeated default effort word (e.g. "Claude Opus 5.5 Medium" -> "Claude Opus 5.5") when appropriate.
// cleanDevinDisplayName 在 Devin 模型名末尾重复拼接默认思考等级时将其清理为干净的家族显示名。
func cleanDevinDisplayName(modelID, name string, efforts []provider.Effort, def provider.Effort, familyLabel string) string {
	if def == provider.EffortDefault || name == modelID || len(efforts) == 0 {
		return name
	}
	hasDef := false
	for _, ef := range efforts {
		if ef == def {
			hasDef = true
			break
		}
	}
	if !hasDef {
		return name
	}
	trimmed := strings.TrimSpace(name)
	lastSpace := strings.LastIndexAny(trimmed, " \t")
	if lastSpace <= 0 {
		return name
	}
	base := strings.TrimSpace(trimmed[:lastSpace])
	tail := strings.TrimSpace(trimmed[lastSpace+1:])
	if base == "" || provider.NormalizeEffort(tail) != def {
		return name
	}
	if familyLabel != "" && strings.EqualFold(strings.Join(strings.Fields(trimmed), " "), strings.Join(strings.Fields(familyLabel), " ")) {
		return name
	}
	return base
}

// extractRawACPModels returns the raw availableModels list from either nested models.availableModels or top-level availableModels.
// extractRawACPModels 从 session/new 响应的嵌套或顶层字段中提取原始可用模型列表。
func extractRawACPModels(res acpSessionNewResult) []acpAvailableModel {
	if res.Models != nil && len(res.Models.AvailableModels) > 0 {
		return res.Models.AvailableModels
	}
	if len(res.AvailableModels) > 0 {
		return res.AvailableModels
	}
	return nil
}

// buildFoldedACPModels converts raw ACP availableModels into enriched ModelInfo entries and folds per-effort model variants.
// buildFoldedACPModels 将原始 ACP 模型列表转换为标准 ModelInfo，并自动折叠以思考等级拆分的模型变体。
func buildFoldedACPModels(profile Profile, rawModels []acpAvailableModel) ([]provider.ModelInfo, map[string]map[provider.Effort]string) {
	seen := make(map[string]struct{}, len(rawModels))
	unfolded := make([]provider.ModelInfo, 0, len(rawModels))
	for _, rm := range rawModels {
		native := strings.TrimSpace(rm.ModelID)
		if native == "" {
			native = strings.TrimSpace(rm.ID)
		}
		if native == "" {
			continue
		}
		if _, dup := seen[native]; dup {
			continue
		}
		seen[native] = struct{}{}

		display := strings.TrimSpace(rm.Name)
		if display == "" {
			display = strings.TrimSpace(rm.DisplayName)
		}
		if display == "" {
			display = native
		}
		caps := provider.Capabilities{
			Images: true,
			Tools:  true,
		}
		if rm.Meta != nil && rm.Meta.Factory != nil {
			for _, rawEff := range rm.Meta.Factory.SupportedReasoningEfforts {
				ef := provider.NormalizeEffort(rawEff)
				if ef != provider.EffortDefault {
					caps.Efforts = append(caps.Efforts, ef)
				}
			}
			if defEff := provider.NormalizeEffort(rm.Meta.Factory.DefaultReasoningEffort); defEff != provider.EffortDefault {
				caps.DefaultEffort = defEff
			}
		}
		unfolded = append(unfolded, provider.ModelInfo{
			ID:           "acp:" + profile.ID + ":" + native,
			NativeID:     native,
			DisplayName:  display,
			ProviderID:   "acp:" + profile.ID,
			ProviderName: profile.Name,
			Kind:         provider.BackendACP,
			Caps:         caps,
		})
	}
	return FoldModelInfos(profile.ID, unfolded)
}

// FoldModelInfos collapses effort-suffixed ACP model entries (e.g. "Gemini 4 Neon (High)/(XHigh)/(Medium)/(Low)")
// into single canonical models with populated Caps.Efforts, while returning the baseNativeID -> effort -> rawWireID map.
// FoldModelInfos 将按思考等级拆分为多个独立模型 ID 的 ACP 模型条目（如 AGY 的 High/XHigh/Medium/Low）归并为单一逻辑模型，
// 并返回基础模型 ID 与各思考等级对应的底层线缆 modelId 映射表；非思考等级后缀（如 Orchestrator (Neon)）保持原样不误合并。
func FoldModelInfos(profileID string, models []provider.ModelInfo) ([]provider.ModelInfo, map[string]map[provider.Effort]string) {
	if len(models) == 0 {
		return nil, nil
	}
	normProfile := strings.ToLower(strings.TrimSpace(profileID))
	if normProfile == "devin" {
		// Devin models carry explicit configOptions thought_level and image flags; never fold or overwrite them on cache reload.
		out := make([]provider.ModelInfo, len(models))
		copy(out, models)
		return out, nil
	}
	type parsedItem struct {
		orig       provider.ModelInfo
		native     string
		baseNative string
		baseDisp   string
		effort     provider.Effort
		strongPair bool
		key        string
	}
	type groupBucket struct {
		baseNative string
		baseDisp   string
		template   provider.ModelInfo
		efforts    map[provider.Effort]string
		strongAny  bool
		items      []parsedItem
	}

	parsed := make([]parsedItem, 0, len(models))
	groups := make(map[string]*groupBucket)

	for _, m := range models {
		native := strings.TrimSpace(m.NativeID)
		if native == "" {
			_, native = parseACPModelID(m.ID)
		}
		item := parsedItem{orig: m, native: native}
		// Only consider entries that do not already declare explicit multi-effort capabilities via ACP metadata.
		if len(m.Caps.Efforts) == 0 {
			if baseNat, baseDisp, eff, strong := parseACPEffortVariant(native, m.DisplayName); eff != provider.EffortDefault && baseNat != "" {
				item.baseNative = baseNat
				item.baseDisp = baseDisp
				item.effort = eff
				item.strongPair = strong
				item.key = strings.ToLower(baseNat)
			}
		}
		parsed = append(parsed, item)
		if item.key != "" {
			b, ok := groups[item.key]
			if !ok {
				b = &groupBucket{
					baseNative: item.baseNative,
					baseDisp:   item.baseDisp,
					template:   m,
					efforts:    make(map[provider.Effort]string),
				}
				groups[item.key] = b
			}
			b.items = append(b.items, item)
			if _, exists := b.efforts[item.effort]; !exists {
				b.efforts[item.effort] = item.native
			}
			if item.strongPair {
				b.strongAny = true
			}
			if b.baseDisp == "" && item.baseDisp != "" {
				b.baseDisp = item.baseDisp
			}
		}
	}

	emittedGroup := make(map[string]bool, len(groups))
	variants := make(map[string]map[provider.Effort]string)
	out := make([]provider.ModelInfo, 0, len(models))

	for _, item := range parsed {
		if item.key == "" {
			out = append(out, provider.EnrichModelInfo(item.orig))
			continue
		}
		b := groups[item.key]
		shouldFold := len(b.efforts) >= 2 || b.strongAny
		if !shouldFold {
			out = append(out, provider.EnrichModelInfo(item.orig))
			continue
		}
		if emittedGroup[item.key] {
			continue
		}
		emittedGroup[item.key] = true

		effList := make([]provider.Effort, 0, len(b.efforts))
		for ef := range b.efforts {
			effList = append(effList, ef)
		}
		sortACPEffortsAsc(effList)

		defEff := chooseDefaultACPEffort(effList)
		folded := b.template
		folded.NativeID = b.baseNative
		folded.ID = "acp:" + normProfile + ":" + b.baseNative
		if b.baseDisp != "" {
			folded.DisplayName = b.baseDisp
		}
		folded.Caps.Efforts = effList
		folded.Caps.DefaultEffort = defEff
		out = append(out, provider.EnrichModelInfo(folded))

		cpMap := make(map[provider.Effort]string, len(b.efforts))
		for ef, rawID := range b.efforts {
			cpMap[ef] = rawID
		}
		variants[item.key] = cpMap
	}
	return out, variants
}

// parseACPEffortVariant extracts an optional trailing reasoning effort from nativeID ("...-xhigh") and/or displayName ("... (XHigh)").
// parseACPEffortVariant 从原始 ACP 模型 ID 或展示名末尾识别标准思考等级后缀，非思考等级括号后缀（如 Neon/Carbon/Argon）严格忽略。
func parseACPEffortVariant(nativeID, displayName string) (baseNative, baseDisplay string, eff provider.Effort, strong bool) {
	nat := strings.TrimSpace(nativeID)
	disp := strings.TrimSpace(displayName)

	var idBase string
	idEff := provider.EffortDefault
	if idx := strings.LastIndexAny(nat, "-_:/"); idx > 0 && idx < len(nat)-1 {
		cand := provider.NormalizeEffort(nat[idx+1:])
		if cand != provider.EffortDefault {
			idBase = strings.TrimSpace(nat[:idx])
			idEff = cand
		}
	}

	var dispBase string
	dispEff := provider.EffortDefault
	if strings.HasSuffix(disp, ")") {
		if open := strings.LastIndexByte(disp, '('); open > 0 {
			inner := strings.TrimSpace(disp[open+1 : len(disp)-1])
			cand := provider.NormalizeEffort(inner)
			if cand != provider.EffortDefault {
				dispBase = strings.TrimSpace(disp[:open])
				dispEff = cand
			}
		}
	}

	switch {
	case idEff != provider.EffortDefault && dispEff != provider.EffortDefault:
		if idEff != dispEff {
			return "", "", provider.EffortDefault, false
		}
		return idBase, dispBase, idEff, true
	case idEff != provider.EffortDefault:
		cleanDisp := disp
		if cleanDisp == "" || strings.EqualFold(cleanDisp, nat) {
			cleanDisp = idBase
		}
		return idBase, cleanDisp, idEff, false
	case dispEff != provider.EffortDefault:
		return slugifyACPModelName(dispBase), dispBase, dispEff, false
	default:
		return "", "", provider.EffortDefault, false
	}
}

// slugifyACPModelName builds a deterministic ASCII slug when an ACP agent uses opaque IDs with "(Effort)" display names.
// slugifyACPModelName 在 ACP 代理采用不透明模型 ID 且仅在展示名标注思考等级时生成稳定的基础模型标识。
func slugifyACPModelName(name string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// sortACPEffortsAsc orders canonical Effort values from lowest intensity (off) to highest (max).
// sortACPEffortsAsc 按思考强度从低到高对标准 Effort 列表排序。
func sortACPEffortsAsc(efforts []provider.Effort) {
	rank := func(e provider.Effort) int {
		switch e {
		case provider.EffortOff:
			return 0
		case provider.EffortMinimal:
			return 1
		case provider.EffortLow:
			return 2
		case provider.EffortMedium:
			return 3
		case provider.EffortHigh:
			return 4
		case provider.EffortXHigh:
			return 5
		case provider.EffortMax:
			return 6
		default:
			return 99
		}
	}
	sort.Slice(efforts, func(i, j int) bool {
		return rank(efforts[i]) < rank(efforts[j])
	})
}

// chooseDefaultACPEffort selects the default reasoning effort for a folded ACP model (preferring medium -> high -> first available).
// chooseDefaultACPEffort 为归并后的 ACP 模型挑选默认思考等级（优先 medium，其次 high，再回落首个可用等级）。
func chooseDefaultACPEffort(sorted []provider.Effort) provider.Effort {
	for _, pref := range []provider.Effort{provider.EffortMedium, provider.EffortHigh, provider.EffortLow} {
		for _, e := range sorted {
			if e == pref {
				return e
			}
		}
	}
	if len(sorted) > 0 {
		return sorted[0]
	}
	return provider.EffortDefault
}

// pickVariantForEffort resolves the exact raw ACP modelId matching requested effort, clamping cleanly to the nearest supported tier.
// pickVariantForEffort 根据目标思考等级从变体映射表中挑选最匹配的底层 ACP modelId，超界时平滑钳位至最接近的可用档位。
func pickVariantForEffort(effMap map[provider.Effort]string, requested provider.Effort) string {
	if requested != provider.EffortDefault {
		if raw, ok := effMap[requested]; ok && raw != "" {
			return raw
		}
	}
	supported := make([]provider.Effort, 0, len(effMap))
	for ef := range effMap {
		supported = append(supported, ef)
	}
	sortACPEffortsAsc(supported)
	if requested != provider.EffortDefault {
		clamped := provider.ClampEffort(requested, supported)
		if raw, ok := effMap[clamped]; ok && raw != "" {
			return raw
		}
	}
	def := chooseDefaultACPEffort(supported)
	if raw, ok := effMap[def]; ok && raw != "" {
		return raw
	}
	for _, ef := range supported {
		if raw := effMap[ef]; raw != "" {
			return raw
		}
	}
	return ""
}

//endregion -----------------------------------------------------------------
