/*
    WITTYCODE APPLICATION

	Desktop Session permission approval gateway, Ask/Auto/Full policy adapter, private-zone guard, and SecretBox-sealed auth/permissions.json persistence

    File    : desktop/service/permission_store.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/23 - 10:55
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

// region Sealed Storage Types & Sentinel Errors -----------------------------

// permissionRulesAAD binds SecretBox AEAD encryption of auth/permissions.json exclusively to permission rules and Full unlock state.
// permissionRulesAAD 将 auth/permissions.json 的 SecretBox AEAD 密文严格绑定到工具权限放行与 Full 解锁状态用途。
const permissionRulesAAD = "wittycode:auth:permissions:v1"

// ErrCodeFullAccessLocked is the machine-readable error code returned when switching to Full permission mode before first-use unlock.
// ErrCodeFullAccessLocked 是未完成首次解锁前切换至 Full 档时返回的稳定错误码。
const ErrCodeFullAccessLocked = "ERR_FULL_ACCESS_LOCKED"

// ErrFullAccessLocked indicates that the user has not yet explicitly acknowledged and unlocked Full permission mode on this machine.
// ErrFullAccessLocked 表示当前设备尚未经用户显式确认解锁完全放行（Full）权限档位。
var ErrFullAccessLocked = errors.New("full access mode is not unlocked")

// fullAccessLockedError returns a wrapped ErrFullAccessLocked carrying both ErrCodeFullAccessLocked and localized text.
// fullAccessLockedError 构造同时支持 errors.Is 匹配、机器错误码识别与多语言提示的 Full 未解锁错误。
func fullAccessLockedError(router *locale.Router) error {
	msg := formatBoundaryError(router, locale.NewError(locale.SurfaceDesktop, "desktop.err.full_access_locked")).Error()
	return fmt.Errorf("%w (%s): %s", ErrFullAccessLocked, ErrCodeFullAccessLocked, msg)
}

// persistedPermissionRulesDoc is the plaintext payload encrypted inside <DataRoot>/auth/permissions.json.
// persistedPermissionRulesDoc 是经 SecretBox 加密后保存在 <DataRoot>/auth/permissions.json 中的跨项目放行规则与 Full 解锁载荷。
type persistedPermissionRulesDoc struct {
	AllowedToolRules   []string `json:"allowedToolRules,omitempty"`
	FullAccessUnlocked bool     `json:"fullAccessUnlocked,omitempty"`
}

// sealedPermissionRulesFile is the on-disk Never-Sync envelope for <DataRoot>/auth/permissions.json.
// sealedPermissionRulesFile 是磁盘 <DataRoot>/auth/permissions.json（严禁同步）的 AEAD 密文信封结构。
type sealedPermissionRulesFile struct {
	Version     int    `json:"version"`
	SealedRules string `json:"sealedRules"`
}

// pendingInteractionMeta records a blocked interaction request together with the turn's resolved working directory.
// pendingInteractionMeta 记录阻塞中的交互请求及所属回合的工作目录，用于审批落盘时复核敏感路径禁止记忆。
type pendingInteractionMeta struct {
	req     provider.InteractionRequest
	workDir string
}

//endregion -----------------------------------------------------------------
// region Full Access Unlock API ---------------------------------------------

// IsFullAccessUnlocked reports whether Full permission mode has been explicitly unlocked in sealed auth/permissions.json.
// Returns false without overwriting disk files when auth/permissions.json is missing, corrupt, or unreadable.
// IsFullAccessUnlocked 返回本机加密权限文件 auth/permissions.json 中是否已解锁 Full 档（文件损坏或解密失败时按未解锁处理且绝不覆写原文件）。
func (s *Session) IsFullAccessUnlocked() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	if s.globalRulesLoaded {
		unlocked := s.fullAccessUnlocked
		s.mu.Unlock()
		return unlocked
	}
	s.mu.Unlock()

	s.permWriteMu.Lock()
	defer s.permWriteMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadGlobalAllowRulesLocked()
	return s.fullAccessUnlocked
}

// UnlockFullAccess records explicit one-time user confirmation for Full permission mode into SecretBox-sealed auth/permissions.json.
// Preserves all existing allowed tool rules and only flips in-memory state after atomic disk persistence succeeds.
// UnlockFullAccess 将用户对 Full 档风险的首次确认原子加密落盘至 auth/permissions.json，保留全部既有放行规则，写盘成功后才生效。
func (s *Session) UnlockFullAccess() error {
	if s == nil || s.local == nil {
		return errors.New("session service unavailable")
	}
	s.permWriteMu.Lock()
	defer s.permWriteMu.Unlock()

	s.mu.Lock()
	loadedOK := s.loadGlobalAllowRulesLocked()
	box := s.ensureSecretBoxLocked()
	if !loadedOK || box == nil {
		s.mu.Unlock()
		return errors.New("cannot load existing permission store to unlock full access")
	}
	rules := make([]string, 0, len(s.globalAllowRules))
	for k := range s.globalAllowRules {
		rules = append(rules, k)
	}
	s.mu.Unlock()

	sort.Strings(rules)
	doc := persistedPermissionRulesDoc{
		AllowedToolRules:   rules,
		FullAccessUnlocked: true,
	}
	if err := saveSealedPermissionDoc(s.local.AuthPermissionsFile(), box, doc); err != nil {
		return err
	}

	s.mu.Lock()
	s.fullAccessUnlocked = true
	s.globalRulesLoaded = true
	s.mu.Unlock()
	return nil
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
	if (action == provider.ActionApprove || action == provider.ActionApproveAlways) && meta.req.Kind == provider.InteractionPermission {
		privHit, sensHit := classifySensitivePath(s.local, meta.workDir, meta.req.Command, meta.req.Paths)
		if !privHit && !sensHit {
			if ruleKey := extractPermissionRuleKey(meta.req); ruleKey != "" {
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
// awaitInteraction 先校验极端高危拦截、私有区/敏感路径检查、会话/跨项目放行规则与当前权限策略（Full/Auto/Ask），仅在需要审批时推送 EventInteract 等待用户确认。
func (s *Session) awaitInteraction(
	ctx context.Context,
	sid core.SessionID,
	title string,
	workDir string,
	ir provider.InteractionRequest,
) (provider.InteractionDecision, error) {
	policy := s.effectivePermissionPolicy(sid)
	alwaysOnly := false
	if ir.Kind == provider.InteractionPermission {
		optID, canAutoSelect, isAlwaysOnly := selectAutoApproveOption(ir.Options, policy)
		alwaysOnly = isAlwaysOnly
		if canAutoSelect && s.shouldAutoApprovePermission(sid, workDir, ir) {
			action := provider.ActionApprove
			if isAlwaysOnly && policy == safety.PolicyFull {
				action = provider.ActionApproveAlways
			}
			return provider.InteractionDecision{Action: action, OptionID: optID}, nil
		}
	}

	callID := strings.TrimSpace(ir.CallID)
	if callID == "" {
		callID = fmt.Sprintf("ask-%d", time.Now().UnixNano())
	}
	key := interactionKey(string(sid), callID)
	ch := make(chan provider.InteractionDecision, 1)

	s.mu.Lock()
	s.pending[key] = ch
	s.pendingMeta[key] = pendingInteractionMeta{req: ir, workDir: workDir}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pending, key)
		delete(s.pendingMeta, key)
		s.mu.Unlock()
	}()

	opts := make([]InteractionOptionDTO, 0, len(ir.Options))
	for _, o := range ir.Options {
		opts = append(opts, InteractionOptionDTO{
			ID:          o.ID,
			Label:       o.Label,
			Description: o.Description,
			Kind:        o.Kind,
		})
	}
	privHit := false
	disableRemember := false
	if ir.Kind == provider.InteractionPermission {
		var sensHit bool
		privHit, sensHit = classifySensitivePath(s.local, workDir, ir.Command, ir.Paths)
		if privHit || sensHit || extractPermissionRuleKey(ir) == "" {
			disableRemember = true
		}
	}
	s.setRunState(ctx, sid, "asking", title, ir.Title)
	emitEvent(s.events, EventInteract, InteractionEventDTO{
		SessionID:          string(sid),
		CallID:             callID,
		Kind:               string(ir.Kind),
		Title:              ir.Title,
		Detail:             ir.Detail,
		Command:            ir.Command,
		Paths:              append([]string(nil), ir.Paths...),
		RawInput:           ir.RawInput,
		Options:            opts,
		PrivateZoneWarning: privHit,
		DisableRemember:    disableRemember,
		AlwaysOnlyWarning:  alwaysOnly,
	})

	select {
	case dec := <-ch:
		s.setRunState(ctx, sid, "working", title, "Resumed")
		return dec, nil
	case <-ctx.Done():
		return provider.InteractionDecision{Action: provider.ActionCancel}, ctx.Err()
	}
}

// selectAutoApproveOption chooses an explicit allow_once OptionID when auto-approving a permission request.
// When only allow_always options exist, Ask/Auto must prompt the user (alwaysOnly=true, canAuto=false), while Full permits selecting allow_always.
// selectAutoApproveOption 为自动放行选择显式的一次性允许 OptionID；若代理仅提供 allow_always，Ask/Auto 强制改为弹窗询问，Full 档直接选用。
func selectAutoApproveOption(opts []provider.InteractionOption, policy string) (optionID string, canAuto bool, alwaysOnly bool) {
	if len(opts) == 0 {
		return "", true, false
	}
	isReject := func(o provider.InteractionOption) bool {
		k := strings.ToLower(strings.TrimSpace(o.Kind))
		if k == "" {
			k = strings.ToLower(strings.TrimSpace(o.Description))
		}
		if strings.HasPrefix(k, "reject") {
			return true
		}
		sig := strings.ToLower(strings.TrimSpace(k + " " + o.ID + " " + o.Label))
		return strings.Contains(sig, "reject") || strings.Contains(sig, "deny") ||
			strings.Contains(sig, "cancel") || strings.Contains(sig, "refuse") ||
			strings.Contains(sig, "拒绝") || strings.Contains(sig, "取消")
	}
	classifyAllow := func(o provider.InteractionOption) string {
		k := strings.ToLower(strings.TrimSpace(o.Kind))
		if k == "" {
			k = strings.ToLower(strings.TrimSpace(o.Description))
		}
		if k == "allow_once" {
			return "once"
		}
		if k == "allow_always" {
			return "always"
		}
		sig := strings.ToLower(strings.TrimSpace(o.ID + " " + o.Label))
		if strings.Contains(sig, "once") {
			return "once"
		}
		if strings.Contains(sig, "always") {
			return "always"
		}
		return "neutral"
	}

	var onceID, neutralID, alwaysID string
	for _, o := range opts {
		if isReject(o) {
			continue
		}
		switch classifyAllow(o) {
		case "once":
			if onceID == "" {
				onceID = o.ID
			}
		case "neutral":
			if neutralID == "" {
				neutralID = o.ID
			}
		case "always":
			if alwaysID == "" {
				alwaysID = o.ID
			}
		}
	}
	if onceID != "" {
		return onceID, true, false
	}
	if neutralID != "" {
		return neutralID, true, false
	}
	if alwaysID != "" {
		if policy == safety.PolicyFull {
			return alwaysID, true, true
		}
		return "", false, true
	}
	return "", false, false
}

//endregion -----------------------------------------------------------------
// region Policy Evaluation & Allow Rules ------------------------------------

// extractPermissionRuleKey adapts provider.InteractionRequest onto Layer 1 core/safety.ExtractCommandRuleKey.
// Uses ONLY the structured real Command (never the display Title); empty Command returns "" so unverified prompts can never be remembered.
// extractPermissionRuleKey 仅基于真实提取到的 Command 生成规范放行规则键（绝不使用代理显示标题 Title），无命令时返回空串禁止记住。
func extractPermissionRuleKey(ir provider.InteractionRequest) string {
	cmd := strings.TrimSpace(ir.Command)
	if cmd == "" {
		return ""
	}
	return safety.ExtractCommandRuleKey(ir.Detail, cmd)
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
// Serializes disk writes with permWriteMu, preserves FullAccessUnlocked, and refuses to overwrite disk rules on load error.
// recordGlobalAllowRule 记录跨所有项目生效的命令放行规则，在 permWriteMu 下完整读写载荷保留 Full 解锁标记，读取异常时绝不覆写磁盘。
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
	unlocked := s.fullAccessUnlocked
	local := s.local
	box := s.ensureSecretBoxLocked()
	s.mu.Unlock()

	sort.Strings(rules)
	if local != nil && box != nil && loadedOK {
		doc := persistedPermissionRulesDoc{
			AllowedToolRules:   rules,
			FullAccessUnlocked: unlocked,
		}
		if err := saveSealedPermissionDoc(local.AuthPermissionsFile(), box, doc); err == nil {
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

// rawPermissionPolicy returns the configured permission policy ("ask" | "auto" | "full") before applying Full unlock gating.
// rawPermissionPolicy 读取会话或全局配置中的原始权限档位（未应用 Full 未解锁降级）。
func (s *Session) rawPermissionPolicy(sid core.SessionID) string {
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

// effectivePermissionPolicy returns the active execution permission policy ("ask" | "auto" | "full") for sid.
// Legacy "full" sessions and default settings execute as "auto" until Full access is explicitly unlocked on this machine.
// effectivePermissionPolicy 返回会话当前生效的执行权限策略；若配置为 full 但本机尚未解锁，则降级按 auto 执行直至用户解锁。
func (s *Session) effectivePermissionPolicy(sid core.SessionID) string {
	raw := s.rawPermissionPolicy(sid)
	if raw == safety.PolicyFull && !s.IsFullAccessUnlocked() {
		return safety.PolicyAuto
	}
	return raw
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

// permissionPathCandidates keeps the native spelling and also checks Windows separators on Unix.
// permissionPathCandidates 保留本机路径写法，并在 Unix 上同时检查 Windows 分隔符，避免遗漏任一解释。
func permissionPathCandidates(raw string) []string {
	tok := expandCandidateEnvPath(raw)
	if tok == "" {
		return nil
	}
	if filepath.Separator == '/' && strings.Contains(tok, `\`) {
		return []string{tok, strings.ReplaceAll(tok, `\`, "/")}
	}
	return []string{tok}
}

// allPathsInsideWorkspace verifies that every path in paths resolves strictly inside workDir (checking EvalSymlinks when present).
// allPathsInsideWorkspace 校验路径列表中的每一项在展开环境变量并规范化后均严格落于工作目录 workDir 之内。
func allPathsInsideWorkspace(paths []string, workDir string) bool {
	cleanRoot := filepath.Clean(strings.TrimSpace(workDir))
	if cleanRoot == "" || cleanRoot == "." {
		return false
	}
	evalRoot := cleanRoot
	if r, err := filepath.EvalSymlinks(cleanRoot); err == nil {
		evalRoot = filepath.Clean(r)
	}
	for _, raw := range paths {
		for _, tok := range permissionPathCandidates(raw) {
			cand := tok
			if !filepath.IsAbs(cand) {
				cand = filepath.Join(cleanRoot, cand)
			}
			clean := filepath.Clean(cand)
			if !pathWithinRoot(clean, cleanRoot) && !pathWithinRoot(clean, evalRoot) {
				return false
			}
			if realPath, err := filepath.EvalSymlinks(clean); err == nil {
				realClean := filepath.Clean(realPath)
				if !pathWithinRoot(realClean, cleanRoot) && !pathWithinRoot(realClean, evalRoot) {
					return false
				}
			}
		}
	}
	return true
}

// shouldAutoApprovePermission evaluates whether a tool permission request can be auto-approved via Layer 1 core/safety.
// Catastrophic commands (in Command OR Title) always prompt; unlocked Full skips private-zone/sensitive checks;
// Ask and Auto check private-zone/sensitive paths first, then evaluate structured Command/Paths strictly by ACP kind.
// shouldAutoApprovePermission 综合极端高危硬拦截、Full 解锁态、应用私有区/敏感路径检查以及按 ACP 类型分流的结构化真实命令/路径规则判断是否免批。
func (s *Session) shouldAutoApprovePermission(sid core.SessionID, workDir string, ir provider.InteractionRequest) bool {
	policy := s.effectivePermissionPolicy(sid)
	cmdText := strings.TrimSpace(ir.Command)
	if safety.IsCatastrophicCommand(cmdText) || safety.IsCatastrophicCommand(ir.Title) {
		return false
	}
	if policy == safety.PolicyFull {
		return true
	}
	if privHit, sensHit := classifySensitivePath(s.local, workDir, cmdText, ir.Paths); privHit || sensHit {
		return false
	}

	kind := strings.ToLower(strings.TrimSpace(ir.Detail))
	if policy == safety.PolicyAsk {
		if cmdText == "" {
			return false
		}
		if len(ir.Paths) > 0 && !allPathsInsideWorkspace(ir.Paths, workDir) {
			return false
		}
		explicit := s.isPermissionAutoApproved(sid, ir)
		return safety.EvaluateShellPermission(policy, kind, cmdText, workDir, explicit)
	}

	if policy == safety.PolicyAuto {
		switch kind {
		case "execute":
			if cmdText == "" {
				return false
			}
			if len(ir.Paths) > 0 && !allPathsInsideWorkspace(ir.Paths, workDir) {
				return false
			}
			return safety.EvaluateShellPermission(policy, kind, cmdText, workDir, false)
		case "delete":
			return false
		case "edit", "move", "read":
			if len(ir.Paths) == 0 {
				return false
			}
			return allPathsInsideWorkspace(ir.Paths, workDir)
		case "search", "think", "fetch":
			if len(ir.Paths) > 0 {
				return allPathsInsideWorkspace(ir.Paths, workDir)
			}
			return true
		default:
			// "other", "switch_mode", empty, or unknown kinds always prompt.
			return false
		}
	}
	return false
}

// splitSensitiveCandidateTokens splits a shell command into path candidate tokens across whitespace, quotes, and shell delimiters.
// splitSensitiveCandidateTokens 按空白、引号与常见 shell 分隔符（= ; | & < > ( ) ,）提取命令行中的候选路径片段供敏感路径检查使用。
func splitSensitiveCandidateTokens(command string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range command {
		switch r {
		case ' ', '\t', '\r', '\n', '"', '\'', '=', ';', '|', '&', '<', '>', '(', ')', ',':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// expandCandidateEnvPath expands ~, $HOME, %APPDATA%, %USERPROFILE%, $env:APPDATA, and $env:USERPROFILE case-insensitively.
// expandCandidateEnvPath 不区分大小写地展开常见家目录与 Windows 环境变量前缀，用于路径归一化与私有区命中检测。
func expandCandidateEnvPath(tok string) string {
	s := strings.TrimSpace(tok)
	if s == "" {
		return ""
	}
	homeDir := func() string {
		if v := strings.TrimSpace(os.Getenv("HOME")); v != "" {
			return v
		}
		if v, err := os.UserHomeDir(); err == nil {
			return strings.TrimSpace(v)
		}
		return ""
	}
	userProfile := func() string {
		if v := strings.TrimSpace(os.Getenv("USERPROFILE")); v != "" {
			return v
		}
		return homeDir()
	}
	appData := func() string {
		return strings.TrimSpace(os.Getenv("APPDATA"))
	}

	if s == "~" || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `~\`) {
		if h := homeDir(); h != "" {
			if s == "~" {
				s = h
			} else {
				s = h + s[1:]
			}
		}
	}

	replacePrefixCI := func(in, token, val string) string {
		if val == "" {
			return in
		}
		lowIn := strings.ToLower(in)
		lowTok := strings.ToLower(token)
		idx := strings.Index(lowIn, lowTok)
		if idx < 0 {
			return in
		}
		// Ensure boundary after variable name (end of string, slash, backslash, or closing %).
		end := idx + len(token)
		if !strings.HasSuffix(lowTok, "%") && end < len(in) {
			next := in[end]
			if next != '/' && next != '\\' {
				return in
			}
		}
		return in[:idx] + val + in[end:]
	}

	s = replacePrefixCI(s, "%APPDATA%", appData())
	s = replacePrefixCI(s, "$env:APPDATA", appData())
	s = replacePrefixCI(s, "%USERPROFILE%", userProfile())
	s = replacePrefixCI(s, "$env:USERPROFILE", userProfile())
	s = replacePrefixCI(s, "$HOME", homeDir())
	return s
}

// isAppPrivateZonePath reports whether resolved is DataRoot itself or anything inside DataRoot other than workspace/ and cache/.
// isAppPrivateZonePath 判断解析后的路径是否落入应用私有区（DataRoot 本身及其下除 workspace/ 与 cache/ 以外的全部内容）。
func isAppPrivateZonePath(local *core.DataLocal, resolved string) bool {
	if local == nil || strings.TrimSpace(resolved) == "" {
		return false
	}
	within := func(dir string) bool {
		if strings.TrimSpace(dir) == "" {
			return false
		}
		if realDir, err := filepath.EvalSymlinks(dir); err == nil {
			if pathWithinRoot(resolved, filepath.Clean(realDir)) {
				return true
			}
		}
		return pathWithinRoot(resolved, filepath.Clean(dir))
	}
	if !within(local.Root()) {
		return false
	}
	if within(local.WorkspaceRootDir()) || within(local.CacheDir()) {
		return false
	}
	return true
}

// classifySensitivePath checks command tokens and explicit paths for app private-zone hits and general sensitive local paths.
// classifySensitivePath 分别检测命令片段与显式路径是否命中应用私有区（DataRoot 私有区）或通用敏感文件（如 .env、私钥、.ssh/）。
func classifySensitivePath(local *core.DataLocal, workDir, command string, paths []string) (privateZone bool, sensitive bool) {
	checkOne := func(tok string) {
		if strings.HasPrefix(tok, "-") && !strings.ContainsAny(tok, `/\`) {
			return
		}
		cand := tok
		if !filepath.IsAbs(cand) && strings.TrimSpace(workDir) != "" {
			cand = filepath.Join(workDir, cand)
		}
		clean := filepath.Clean(cand)
		if isAppPrivateZonePath(local, clean) {
			privateZone = true
		}
		if isSensitiveLocalPath(local, clean) {
			sensitive = true
		}
		if realPath, err := filepath.EvalSymlinks(clean); err == nil {
			realClean := filepath.Clean(realPath)
			if isAppPrivateZonePath(local, realClean) {
				privateZone = true
			}
			if isSensitiveLocalPath(local, realClean) {
				sensitive = true
			}
		}
	}
	checkPaths := func(rawPaths []string) {
		for _, raw := range rawPaths {
			for _, tok := range permissionPathCandidates(raw) {
				checkOne(tok)
			}
		}
	}
	checkPaths(paths)
	checkPaths(splitSensitiveCandidateTokens(command))
	return privateZone, sensitive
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

// loadGlobalAllowRulesLocked lazily hydrates cross-project tool permission rules and Full unlock state from SecretBox-sealed <DataRoot>/auth/permissions.json,
// automatically migrating and purging any legacy plaintext settings.json["permissions"] entry.
// Returns true when existing disk state was loaded cleanly (including missing file); corrupt/decrypt/IO errors return false without wiping state.
// loadGlobalAllowRulesLocked 惰性从 SecretBox 加密的 <DataRoot>/auth/permissions.json 加载跨项目放行规则与 Full 解锁标记并迁移旧版明文；损坏或解密失败返回 false 且绝不覆写原文件。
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
		if doc, err := loadSealedPermissionDoc(s.local.AuthPermissionsFile(), box); err == nil {
			sealedLoadedOK = true
			s.fullAccessUnlocked = doc.FullAccessUnlocked
			for _, r := range doc.AllowedToolRules {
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
			doc := persistedPermissionRulesDoc{
				AllowedToolRules:   merged,
				FullAccessUnlocked: s.fullAccessUnlocked,
			}
			if saveErr := saveSealedPermissionDoc(s.local.AuthPermissionsFile(), box, doc); saveErr == nil {
				_ = core.SaveSettingsSection(s.local.SettingsFile(), "permissions", nil)
			}
		}
	}
	if sealedLoadedOK {
		s.globalRulesLoaded = true
	}
	return sealedLoadedOK
}

// saveSealedPermissionDoc encrypts permission rules and Full unlock state with SecretBox AEAD and writes atomically to auth/permissions.json (0600).
// saveSealedPermissionDoc 使用 SecretBox AEAD 加密跨项目放行规则与 Full 解锁标记，并以 0600 权限原子落盘至 auth/permissions.json。
func saveSealedPermissionDoc(path string, box *provider.SecretBox, doc persistedPermissionRulesDoc) error {
	if box == nil {
		return errors.New("secret box unavailable")
	}
	plain, err := json.Marshal(doc)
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

// loadSealedPermissionDoc reads and authenticates SecretBox-sealed permission rules and Full unlock state from auth/permissions.json.
// loadSealedPermissionDoc 从 auth/permissions.json 读取并解密校验 SecretBox 封存的放行规则与 Full 解锁状态文档。
func loadSealedPermissionDoc(path string, box *provider.SecretBox) (persistedPermissionRulesDoc, error) {
	if box == nil {
		return persistedPermissionRulesDoc{}, errors.New("secret box unavailable")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return persistedPermissionRulesDoc{}, nil
		}
		return persistedPermissionRulesDoc{}, err
	}
	var env sealedPermissionRulesFile
	if err := json.Unmarshal(raw, &env); err != nil {
		return persistedPermissionRulesDoc{}, err
	}
	if strings.TrimSpace(env.SealedRules) == "" {
		return persistedPermissionRulesDoc{}, nil
	}
	plain, err := box.UnsealString(env.SealedRules, permissionRulesAAD)
	if err != nil {
		return persistedPermissionRulesDoc{}, err
	}
	var doc persistedPermissionRulesDoc
	if err := json.Unmarshal([]byte(plain), &doc); err != nil {
		return persistedPermissionRulesDoc{}, err
	}
	return doc, nil
}

//endregion -----------------------------------------------------------------
