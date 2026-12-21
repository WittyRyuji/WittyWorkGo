/*
    WITTYCODE APPLICATION

	ProviderService OAuth PKCE/Device sign-in orchestration and external ACP CLI profile configuration persistence

    File    : desktop/service/provider_auth.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:45
	Note	: Emits async auth completion on EventAuth and persists ACP custom paths atomically in <DataRoot>/auth/acp.json.
*/

package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wittycode/core/locale"
)

// StartOAuthSignIn begins an interactive OAuth sign-in flow for "gpt" or "grok" and emits completion on EventAuth.
// StartOAuthSignIn 启动 ChatGPT PKCE 或 Grok 设备码登录，并在后台完成授权后向 EventAuth 推送状态更新。
func (p *Provider) StartOAuthSignIn(ctx context.Context, backend string) (SignInChallengeDTO, error) {
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case "gpt", "openai", "oauth-chatgpt":
		if p.gpt == nil {
			return SignInChallengeDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.backend_not_configured", locale.NewArg("backend", "gpt")))
		}
		ch, err := p.gpt.StartSignIn(ctx)
		if err != nil {
			return SignInChallengeDTO{}, err
		}
		go func() {
			rec, waitErr := p.gpt.WaitSignIn(p.bgContext())
			if waitErr != nil {
				emitEvent(p.events, EventAuth, AuthProgressDTO{Backend: "gpt", State: "error", ErrorText: waitErr.Error()})
				return
			}
			mCtx, cancel := context.WithTimeout(p.bgContext(), 8*time.Second)
			if models, mErr := p.gpt.FetchLiveModels(mCtx); mErr == nil && len(models) > 0 {
				p.setCachedModels("oauth-chatgpt", modelInfosToConfigs(models))
				p.clearProbeState("oauth-chatgpt")
			}
			cancel()
			emitEvent(p.events, EventAuth, AuthProgressDTO{Backend: "gpt", State: "signed_in", Email: rec.Email})
		}()
		return SignInChallengeDTO{Backend: "gpt", AuthURL: ch.AuthURL, UserCode: ch.UserCode}, nil

	case "grok", "oauth-grok":
		if p.grok == nil {
			return SignInChallengeDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.backend_not_configured", locale.NewArg("backend", "grok")))
		}
		ch, err := p.grok.StartSignIn(ctx)
		if err != nil {
			return SignInChallengeDTO{}, err
		}
		go func() {
			waitErr := p.grok.WaitSignIn(p.bgContext())
			if waitErr != nil {
				emitEvent(p.events, EventAuth, AuthProgressDTO{Backend: "grok", State: "error", ErrorText: waitErr.Error()})
				return
			}
			mCtx, cancel := context.WithTimeout(p.bgContext(), 8*time.Second)
			if models, mErr := p.grok.FetchLiveModels(mCtx); mErr == nil && len(models) > 0 {
				p.setCachedModels("oauth-grok", modelInfosToConfigs(models))
				p.clearProbeState("oauth-grok")
			}
			cancel()
			emitEvent(p.events, EventAuth, AuthProgressDTO{Backend: "grok", State: "signed_in"})
		}()
		return SignInChallengeDTO{Backend: "grok", AuthURL: ch.AuthURL, UserCode: ch.UserCode}, nil

	default:
		return SignInChallengeDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.config.invalid_format"))
	}
}

// SignOutOAuth signs out the active OAuth account for "gpt" or "grok" and emits EventAuth.
// SignOutOAuth 退出 ChatGPT 或 Grok 订阅登录状态并通知前端刷新。
func (p *Provider) SignOutOAuth(ctx context.Context, backend string) error {
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case "gpt", "openai", "oauth-chatgpt":
		if p.gpt == nil {
			return nil
		}
		if err := p.gpt.SignOut(ctx); err != nil {
			return err
		}
		p.clearCachedModels("oauth-chatgpt")
		p.clearProbeState("oauth-chatgpt")
		emitEvent(p.events, EventAuth, AuthProgressDTO{Backend: "gpt", State: "signed_out"})
		return nil
	case "grok", "oauth-grok":
		if p.grok == nil {
			return nil
		}
		if err := p.grok.SignOut(ctx); err != nil {
			return err
		}
		p.clearCachedModels("oauth-grok")
		p.clearProbeState("oauth-grok")
		emitEvent(p.events, EventAuth, AuthProgressDTO{Backend: "grok", State: "signed_out"})
		return nil
	default:
		return formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.config.invalid_format"))
	}
}

// AcpStatus returns local discovery status, path mode, and cached models for one ACP profile.
// AcpStatus 查询单个外部 ACP CLI 档案的探测状态、路径配置与缓存模型列表。
func (p *Provider) AcpStatus(profileID string) (AcpProfileStatusDTO, error) {
	if p.acp == nil {
		return AcpProfileStatusDTO{ID: profileID, Mode: "auto"}, nil
	}
	id := strings.ToLower(strings.TrimSpace(profileID))
	found, binPath, explicitPath, _ := p.acp.ProfileStatus(id)

	p.mu.Lock()
	pref, hasPref := p.acpPrefs[id]
	p.mu.Unlock()

	enabled := true
	mode := "auto"
	customPath := explicitPath
	if hasPref {
		enabled = pref.Enabled
		if pref.Mode == "custom" {
			mode = "custom"
		}
		customPath = pref.CustomPath
	}

	var modelNames []string
	if found {
		if mem := p.acp.DiscoveredProfileModels(id); len(mem) > 0 {
			modelNames = modelDisplayNames(mem)
		} else if cached := p.getCachedModels("acp-" + id); !isDefaultACPPlaceholder(cached, id) {
			modelNames = configModelLabels(cached)
		} else {
			modelNames = modelDisplayNames(p.acp.CachedProfileModels(id))
		}
	}
	return AcpProfileStatusDTO{
		ID:           id,
		Found:        found,
		ResolvedPath: binPath,
		CustomPath:   customPath,
		Mode:         mode,
		Enabled:      enabled,
		Models:       modelNames,
	}, nil
}

// SetAcpConfig persists ACP enable toggle and path mode into auth/acp.json and updates the live ACP host.
// SetAcpConfig 将 ACP CLI 开关与路径模式持久化到 auth/acp.json 并刷新运行时宿主探测状态。
func (p *Provider) SetAcpConfig(ctx context.Context, req SetAcpConfigReq) (AcpProfileStatusDTO, error) {
	id := strings.ToLower(strings.TrimSpace(req.ProfileID))
	if id == "" {
		return AcpProfileStatusDTO{}, formatBoundaryError(p.router, locale.NewError(locale.SurfaceDesktop, "provider.config.missing_id"))
	}
	mode := "auto"
	custom := ""
	if strings.EqualFold(strings.TrimSpace(req.Mode), "custom") {
		mode = "custom"
		custom = strings.TrimSpace(req.CustomPath)
	}

	if p.acp != nil {
		p.acp.SetProfilePath(id, custom)
	}
	p.mu.Lock()
	p.acpPrefs[id] = acpProfilePref{
		Enabled:    req.Enabled,
		Mode:       mode,
		CustomPath: custom,
	}
	_ = p.saveACPPrefsLocked()
	p.mu.Unlock()

	p.clearProbeState("acp-" + id)
	if p.acp != nil && os.Getenv("WITTYCODE_OFFLINE") != "1" {
		if found, _, _, _ := p.acp.ProfileStatus(id); found && req.Enabled {
			timeout := 20 * time.Second
			if id == "devin" {
				timeout = 35 * time.Second
			}
			probeCtx, cancel := context.WithTimeout(ctx, timeout)
			probed, pErr := p.acp.ProbeModels(probeCtx, id, true)
			cancel()
			if pErr != nil {
				p.mu.Lock()
				p.probeState["acp-"+id] = providerProbeState{
					Unreachable: true,
					ErrorText:   formatProbeError(pErr),
					CheckedAt:   time.Now(),
				}
				p.mu.Unlock()
			} else {
				cfgs := modelInfosToConfigs(probed)
				if !isDefaultACPPlaceholder(cfgs, id) {
					attachEffortVariants(id, cfgs, p.acp.ProfileEffortVariants(id))
					p.setCachedModels("acp-"+id, cfgs)
				}
			}
		} else if !found {
			p.clearCachedModels("acp-" + id)
		}
	}

	return p.AcpStatus(id)
}

// loadACPPrefs reads <DataRoot>/auth/acp.json if present and applies saved explicit paths onto p.acp.
// loadACPPrefs 启动时读取 auth/acp.json 并将自定义可执行路径应用到 ACP 宿主。
func (p *Provider) loadACPPrefs() {
	raw, err := os.ReadFile(p.local.AuthACPFile())
	if err != nil {
		return
	}
	var doc acpPrefsFile
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Profiles) == 0 {
		return
	}
	for id, pref := range doc.Profiles {
		p.acpPrefs[id] = pref
		if p.acp != nil && pref.Mode == "custom" {
			p.acp.SetProfilePath(id, pref.CustomPath)
		}
	}
}

// saveACPPrefsLocked writes p.acpPrefs atomically to <DataRoot>/auth/acp.json.
// saveACPPrefsLocked 将当前 ACP 偏好原子写入 <DataRoot>/auth/acp.json。
func (p *Provider) saveACPPrefsLocked() error {
	path := p.local.AuthACPFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(acpPrefsFile{Profiles: p.acpPrefs}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// acpDisplayName returns canonical product titles for built-in ACP CLI presets.
// acpDisplayName 返回内置 ACP CLI 预设的标准展示名称。
func acpDisplayName(id string) string {
	switch id {
	case "antigravity":
		return "Antigravity CLI (ACP)"
	case "devin":
		return "Devin CLI (ACP)"
	case "factory":
		return "Factory CLI (ACP)"
	default:
		return id
	}
}
