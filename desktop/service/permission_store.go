/*
    WITTYCODE APPLICATION

	Desktop Session permission approval gateway, Ask/Auto/Full policy adapter, and SecretBox-sealed auth/permissions.json persistence

    File    : desktop/service/permission_store.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:40
	Note	: Delegates command tokenization, rule-key extraction, and Ask/Auto/Full boundary rules to Layer 1 core/safety.
*/

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/safety"
)

// region Sealed Storage Types ------------------------------------------------

// permissionRulesAAD binds SecretBox AEAD encryption of auth/permissions.json exclusively to permission rules.
// permissionRulesAAD 将 auth/permissions.json 的 SecretBox AEAD 密文严格绑定到工具权限放行用途。
const permissionRulesAAD = "wittycode:auth:permissions:v1"

// persistedPermissionRulesDoc is the plaintext payload encrypted inside <DataRoot>/auth/permissions.json.
// persistedPermissionRulesDoc 是经 SecretBox 加密后保存在 <DataRoot>/auth/permissions.json 中的跨项目放行规则载荷。
type persistedPermissionRulesDoc struct {
	AllowedToolRules []string `json:"allowedToolRules,omitempty"`
}

// sealedPermissionRulesFile is the on-disk Never-Sync envelope for <DataRoot>/auth/permissions.json.
// sealedPermissionRulesFile 是磁盘 <DataRoot>/auth/permissions.json（严禁同步）的 AEAD 密文信封结构。
type sealedPermissionRulesFile struct {
	Version     int    `json:"version"`
	SealedRules string `json:"sealedRules"`
}

//endregion -----------------------------------------------------------------
// region Interaction Gateway ------------------------------------------------

// ResolveInteraction wakes a blocked provider.InteractFunc waiting on callId with the user's choice or answer.
// ResolveInteraction 用前端提交的审批或回答结果唤醒对应 callId 的阻塞交互通道，并按 scope 持久化当前会话或跨项目放行规则。
func (s *Session) ResolveInteraction(req ResolveInteractionReq) error {
	key := interactionKey(req.SessionID, req.CallID)
	s.mu.Lock()
	ch, ok := s.pending[key]
	meta := s.pendingMeta[key]
	if ok {
		delete(s.pending, key)
		delete(s.pendingMeta, key)
	}
	s.mu.Unlock()
	if !ok {
		return formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.interaction_not_found", locale.NewArg("id", req.CallID)))
	}

	action := provider.InteractionAction(strings.TrimSpace(req.Action))
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if (action == provider.ActionApprove || action == provider.ActionApproveAlways) && meta.Kind == provider.InteractionPermission {
		if ruleKey := extractPermissionRuleKey(meta); ruleKey != "" {
			switch scope {
			case "session":
				if sid, err := core.SessionIDParse(strings.TrimSpace(req.SessionID)); err == nil {
					s.recordSessionAllowRule(sid, ruleKey)
				}
			case "all_projects":
				s.recordGlobalAllowRule(ruleKey)
			}
		}
	}

	decision := provider.InteractionDecision{
		Action:   action,
		OptionID: strings.TrimSpace(req.OptionID),
		Answers:  req.Answers,
	}
	select {
	case ch <- decision:
	default:
	}
	return nil
}

// awaitInteraction evaluates session permission policy (Full/Auto/Ask) and allow rules before emitting EventInteract and blocking for user confirmation.
// awaitInteraction 先校验极端高危拦截、会话/跨项目放行规则与当前权限策略（Full/Auto/Ask），仅在需要审批时推送 EventInteract 等待用户确认。
func (s *Session) awaitInteraction(
	ctx context.Context,
	sid core.SessionID,
	title string,
	workDir string,
	ir provider.InteractionRequest,
) (provider.InteractionDecision, error) {
	if ir.Kind == provider.InteractionPermission && s.shouldAutoApprovePermission(sid, workDir, ir) {
		return provider.InteractionDecision{Action: provider.ActionApprove}, nil
	}

	callID := strings.TrimSpace(ir.CallID)
	if callID == "" {
		callID = fmt.Sprintf("ask-%d", time.Now().UnixNano())
	}
	key := interactionKey(string(sid), callID)
	ch := make(chan provider.InteractionDecision, 1)

	s.mu.Lock()
	s.pending[key] = ch
	s.pendingMeta[key] = ir
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pending, key)
		delete(s.pendingMeta, key)
		s.mu.Unlock()
	}()

	opts := make([]InteractionOptionDTO, 0, len(ir.Options))
	for _, o := range ir.Options {
		opts = append(opts, InteractionOptionDTO{ID: o.ID, Label: o.Label, Description: o.Description})
	}
	s.setRunState(ctx, sid, "asking", title, ir.Title)
	emitEvent(s.events, EventInteract, InteractionEventDTO{
		SessionID: string(sid),
		CallID:    callID,
		Kind:      string(ir.Kind),
		Title:     ir.Title,
		Detail:    ir.Detail,
		Options:   opts,
	})

	select {
	case dec := <-ch:
		s.setRunState(ctx, sid, "working", title, "Resumed")
		return dec, nil
	case <-ctx.Done():
		return provider.InteractionDecision{Action: provider.ActionCancel}, ctx.Err()
	}
}

//endregion -----------------------------------------------------------------
// region Policy Evaluation & Allow Rules ------------------------------------

// extractPermissionRuleKey adapts provider.InteractionRequest onto Layer 1 core/safety.ExtractCommandRuleKey.
// extractPermissionRuleKey 将交互权限请求桥接至 Layer 1 core/safety.ExtractCommandRuleKey 提取规范规则键。
func extractPermissionRuleKey(ir provider.InteractionRequest) string {
	return safety.ExtractCommandRuleKey(ir.Detail, ir.Title)
}

// normalizePermissionPolicy canonicalizes desktop permission modes into "ask", "auto", or "full" via core/safety.
// normalizePermissionPolicy 通过 core/safety 将桌面端权限档位统一规整为 "ask"、"auto" 或 "full"。
func normalizePermissionPolicy(raw string) string {
	return safety.NormalizePermissionPolicy(raw)
}

// recordSessionAllowRule remembers a command permission rule for the lifetime of sid.
// recordSessionAllowRule 在当前会话生命周期内记录已批准的命令放行规则。
func (s *Session) recordSessionAllowRule(sid core.SessionID, ruleKey string) {
	if ruleKey == "" {
		return
	}
	s.mu.Lock()
	if s.sessionAllowRules == nil {
		s.sessionAllowRules = make(map[core.SessionID]map[string]bool)
	}
	if s.sessionAllowRules[sid] == nil {
		s.sessionAllowRules[sid] = make(map[string]bool)
	}
	s.sessionAllowRules[sid][ruleKey] = true
	s.mu.Unlock()
}

// recordGlobalAllowRule records a cross-project command permission rule in memory and seals it into <DataRoot>/auth/permissions.json.
// Serializes disk writes with permWriteMu and refuses to overwrite disk rules if existing sealed rules could not be loaded cleanly.
// recordGlobalAllowRule 记录跨所有项目生效的命令放行规则，串行化 SecretBox AEAD 加密原子落盘，并在既有密文读取异常时拒绝覆写以防丢规则。
func (s *Session) recordGlobalAllowRule(ruleKey string) {
	if ruleKey == "" {
		return
	}
	s.permWriteMu.Lock()
	defer s.permWriteMu.Unlock()

	s.mu.Lock()
	loadedOK := s.loadGlobalAllowRulesLocked()
	if s.globalAllowRules == nil {
		s.globalAllowRules = make(map[string]bool)
	}
	s.globalAllowRules[ruleKey] = true
	rules := make([]string, 0, len(s.globalAllowRules))
	for k := range s.globalAllowRules {
		rules = append(rules, k)
	}
	local := s.local
	box := s.ensureSecretBoxLocked()
	s.mu.Unlock()

	sort.Strings(rules)
	if local != nil && box != nil && loadedOK {
		if err := saveSealedPermissionRules(local.AuthPermissionsFile(), box, rules); err == nil {
			// Ensure legacy plaintext settings.json["permissions"] key is removed only after sealed persistence succeeds.
			_ = core.SaveSettingsSection(local.SettingsFile(), "permissions", nil)
		}
	}
}

// isPermissionAutoApproved reports whether ir matches an existing current-session or cross-project allow rule.
// isPermissionAutoApproved 检查权限请求是否命中当前会话或跨项目持久化放行规则。
func (s *Session) isPermissionAutoApproved(sid core.SessionID, ir provider.InteractionRequest) bool {
	ruleKey := extractPermissionRuleKey(ir)
	if ruleKey == "" {
		return false
	}
	s.mu.Lock()
	if s.sessionAllowRules[sid][ruleKey] {
		s.mu.Unlock()
		return true
	}
	if s.globalRulesLoaded {
		ok := s.globalAllowRules[ruleKey]
		s.mu.Unlock()
		return ok
	}
	s.mu.Unlock()

	// Serialize first-time global rules load (including legacy plaintext settings.json migration)
	// under permWriteMu -> mu, matching recordGlobalAllowRule's lock order to prevent write races and deadlocks.
	s.permWriteMu.Lock()
	defer s.permWriteMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessionAllowRules[sid][ruleKey] {
		return true
	}
	s.loadGlobalAllowRulesLocked()
	return s.globalAllowRules[ruleKey]
}

// effectivePermissionPolicy returns the active execution permission policy ("ask" | "auto" | "full") for sid.
// effectivePermissionPolicy 返回会话当前生效的执行权限策略（优先会话显式档位，其次 session.json 持久化档位，缺省回落全局默认设置）。
func (s *Session) effectivePermissionPolicy(sid core.SessionID) string {
	s.mu.Lock()
	perm := s.sessionPermissions[sid]
	s.mu.Unlock()
	if perm != "" {
		return perm
	}
	if s.local != nil {
		if dir, err := s.local.SessionDir(sid); err == nil {
			if hdr, hErr := capsule.ReadHeaderFromDir(dir, sid); hErr == nil && strings.TrimSpace(hdr.PermissionMode) != "" {
				return normalizePermissionPolicy(hdr.PermissionMode)
			}
		}
	}
	if def := s.loadConfiguredDefaultPermission(); def != "" {
		return normalizePermissionPolicy(def)
	}
	return safety.PolicyAuto
}

// loadConfiguredDefaultPermission reads prefs.defaultPermission from settings.json.
// loadConfiguredDefaultPermission 从 settings.json 读取全局默认执行权限策略。
func (s *Session) loadConfiguredDefaultPermission() string {
	if s.local == nil {
		return ""
	}
	var sec struct {
		Prefs struct {
			DefaultPermission string `json:"defaultPermission"`
		} `json:"prefs"`
	}
	if ok, err := core.LoadSettingsSection(s.local.SettingsFile(), DesktopSettingsSectionKey, &sec); err == nil && ok {
		return strings.TrimSpace(sec.Prefs.DefaultPermission)
	}
	return ""
}

// shouldAutoApprovePermission evaluates whether a tool permission request can be auto-approved via Layer 1 core/safety.
// shouldAutoApprovePermission 结合当前会话权限策略与显式放行规则，委托 Layer 1 core/safety 判断是否允许免批放行。
func (s *Session) shouldAutoApprovePermission(sid core.SessionID, workDir string, ir provider.InteractionRequest) bool {
	policy := s.effectivePermissionPolicy(sid)
	explicit := false
	if policy == safety.PolicyAsk {
		explicit = s.isPermissionAutoApproved(sid, ir)
	}
	return safety.EvaluateShellPermission(policy, ir.Detail, ir.Title, workDir, explicit)
}

//endregion -----------------------------------------------------------------
// region SecretBox Persistence ----------------------------------------------

// ensureSecretBoxLocked returns the injected SecretBox or lazily initializes one aligned with desktop credential root resolution.
// ensureSecretBoxLocked 返回已注入的 SecretBox，或在无头测试场景下按 desktop 凭据根目录优先级（auth/ 或旧版根 master.key）惰性初始化。
func (s *Session) ensureSecretBoxLocked() *provider.SecretBox {
	if s.secretBox != nil {
		return s.secretBox
	}
	if s.local == nil {
		return nil
	}
	credDir := s.local.AuthDir()
	authMaster := filepath.Join(credDir, "master.key")
	legacyMaster := filepath.Join(s.local.Root(), "master.key")
	if _, err := os.Stat(authMaster); errors.Is(err, os.ErrNotExist) {
		if _, legErr := os.Stat(legacyMaster); legErr == nil {
			credDir = s.local.Root()
		}
	}
	if box, err := provider.NewSecretBox(credDir); err == nil {
		s.secretBox = box
		s.ownsSecretBox = true
	}
	return s.secretBox
}

// closeOwnedSecretBox zeroes and releases a lazily initialized fallback SecretBox owned exclusively by this Session service.
// closeOwnedSecretBox 在服务关闭时清零并释放本服务惰性自建的兜底 SecretBox 密钥内存。
func (s *Session) closeOwnedSecretBox() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ownsSecretBox && s.secretBox != nil {
		s.secretBox.Close()
		s.secretBox = nil
		s.ownsSecretBox = false
	}
}

// loadGlobalAllowRulesLocked lazily hydrates cross-project tool permission rules from SecretBox-sealed <DataRoot>/auth/permissions.json,
// automatically migrating and purging any legacy plaintext settings.json["permissions"] entry.
// Returns true when existing disk state was loaded cleanly (including missing file); transient decrypt/IO errors return false without wiping state.
// loadGlobalAllowRulesLocked 惰性从 SecretBox 加密的 <DataRoot>/auth/permissions.json 加载跨项目放行规则并迁移旧版明文；遇到瞬态读取失败返回 false 而不清空既有规则。
func (s *Session) loadGlobalAllowRulesLocked() bool {
	if s.globalRulesLoaded {
		return true
	}
	if s.local == nil {
		s.globalRulesLoaded = true
		return true
	}
	box := s.ensureSecretBoxLocked()
	if s.globalAllowRules == nil {
		s.globalAllowRules = make(map[string]bool)
	}
	sealedLoadedOK := false
	if box != nil {
		if rules, err := loadSealedPermissionRules(s.local.AuthPermissionsFile(), box); err == nil {
			sealedLoadedOK = true
			for _, r := range rules {
				if clean := strings.TrimSpace(r); clean != "" {
					s.globalAllowRules[clean] = true
				}
			}
		}
	}
	// One-time migration: fold any legacy plaintext settings.json["permissions"] into sealed auth/permissions.json and purge it only after sealed write succeeds.
	var legacy persistedPermissionRulesDoc
	if ok, err := core.LoadSettingsSection(s.local.SettingsFile(), "permissions", &legacy); err == nil && ok {
		for _, r := range legacy.AllowedToolRules {
			if clean := strings.TrimSpace(r); clean != "" {
				s.globalAllowRules[clean] = true
			}
		}
		if len(legacy.AllowedToolRules) == 0 {
			_ = core.SaveSettingsSection(s.local.SettingsFile(), "permissions", nil)
		} else if box != nil && sealedLoadedOK {
			merged := make([]string, 0, len(s.globalAllowRules))
			for k := range s.globalAllowRules {
				merged = append(merged, k)
			}
			sort.Strings(merged)
			if saveErr := saveSealedPermissionRules(s.local.AuthPermissionsFile(), box, merged); saveErr == nil {
				_ = core.SaveSettingsSection(s.local.SettingsFile(), "permissions", nil)
			}
		}
	}
	if sealedLoadedOK {
		s.globalRulesLoaded = true
	}
	return sealedLoadedOK
}

// saveSealedPermissionRules encrypts allowed tool rules with SecretBox AEAD and writes them atomically to auth/permissions.json (0600).
// saveSealedPermissionRules 使用 SecretBox AEAD 加密跨项目放行规则列表并以 0600 权限原子落盘至 auth/permissions.json。
func saveSealedPermissionRules(path string, box *provider.SecretBox, rules []string) error {
	if box == nil {
		return errors.New("secret box unavailable")
	}
	plain, err := json.Marshal(persistedPermissionRulesDoc{AllowedToolRules: rules})
	if err != nil {
		return err
	}
	sealed, err := box.SealString(string(plain), permissionRulesAAD)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(sealedPermissionRulesFile{
		Version:     1,
		SealedRules: sealed,
	}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".permissions-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// loadSealedPermissionRules reads and authenticates SecretBox-sealed permission rules from auth/permissions.json.
// loadSealedPermissionRules 从 auth/permissions.json 读取并解密校验 SecretBox 封存的放行规则列表。
func loadSealedPermissionRules(path string, box *provider.SecretBox) ([]string, error) {
	if box == nil {
		return nil, errors.New("secret box unavailable")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var env sealedPermissionRulesFile
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if strings.TrimSpace(env.SealedRules) == "" {
		return nil, nil
	}
	plain, err := box.UnsealString(env.SealedRules, permissionRulesAAD)
	if err != nil {
		return nil, err
	}
	var doc persistedPermissionRulesDoc
	if err := json.Unmarshal([]byte(plain), &doc); err != nil {
		return nil, err
	}
	return doc.AllowedToolRules, nil
}

//endregion -----------------------------------------------------------------
