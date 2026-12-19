/*
    WITTYCODE APPLICATION

	Stateless standard ACP (Agent Client Protocol) host and presets for external CLI agents

    File    : core/provider/acp/acp.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 16:05
	Note	: Strictly stateless translator (zero session store, zero approval policy); delegates interactions to core/session.
*/

package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"wittycode/core/provider"
)

// region Constants ---------------------------------------------------------

// Standard ACP protocol version and client identity defaults.
// 标准 ACP 协议版本号与默认客户端元信息常量。
const (
	DefaultProtocolVersion = 1
	DefaultClientName      = "wittycode"
	DefaultClientVersion   = "0.1.0"
	DefaultInitTimeout     = 30 * time.Second
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// Profile defines one external ACP CLI agent executable and launch arguments.
// Profile 描述单个外部 ACP CLI 代理的标识、可执行文件名与启动参数。
type Profile struct {
	ID              string
	Name            string
	Binary          string
	ExplicitPath    string
	Args            []string
	Env             []string
	ProtocolVersion int
}

// Config configures an ACP Host managing one or more external CLI agent profiles.
// Config 配置 ACP 宿主支持的代理档案列表、客户端元信息与握手超时。
type Config struct {
	Profiles          []Profile
	ClientName        string
	ClientVersion     string
	InitTimeout       time.Duration
	RemoteSessionFile string
}

// stderrRingBuffer captures up to 64 KiB of trailing ACP subprocess stderr bytes safely across goroutines without unbounded memory growth.
// stderrRingBuffer 以 64 KiB 环形上限并发安全地捕获 ACP 子进程末尾 stderr 输出，用于异常退出排障同时防止内存无限膨胀。
type stderrRingBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

// newStderrRingBuffer creates a bounded stderr capture buffer capped at maxBytes.
// newStderrRingBuffer 创建上限为 maxBytes 字节的受限 stderr 环形捕获缓冲。
func newStderrRingBuffer(maxBytes int) *stderrRingBuffer {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024
	}
	return &stderrRingBuffer{max: maxBytes}
}

// Write appends p while discarding oldest bytes beyond max so subprocess stderr never blocks or OOMs.
// Write 追加写入子进程 stderr 字节并丢弃超出上限的旧内容，确保持久不阻塞且不爆内存。
func (b *stderrRingBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(p) >= b.max {
		b.buf = append(b.buf[:0], p[len(p)-b.max:]...)
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append(b.buf[:0], b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

// Tail returns a compact sanitized trailing excerpt of captured stderr text (capped at maxChars).
// Tail 返回截断并去除首尾空白的 stderr 末尾诊断片段。
func (b *stderrRingBuffer) Tail(maxChars int) string {
	b.mu.Lock()
	raw := string(b.buf)
	b.mu.Unlock()
	trimmed := strings.TrimSpace(raw)
	if maxChars > 0 && len(trimmed) > maxChars {
		trimmed = trimmed[len(trimmed)-maxChars:]
	}
	return strings.TrimSpace(trimmed)
}

// acpRemoteSessionState maps one local WittyWorkGo SessionID to its active remote ACP session UUID and synced message count.
// acpRemoteSessionState 绑定本地会话 ID 与远端 ACP 会话 UUID、所属代理档案、工作目录及已同步消息条数。
type acpRemoteSessionState struct {
	ProfileID     string `json:"profileId"`
	RemoteID      string `json:"remoteId"`
	CWD           string `json:"cwd"`
	KnownMsgCount int    `json:"knownMsgCount"`
}

// Host implements provider.AgentBackend by launching stateless standard ACP subprocesses.
// Host 实现 provider.AgentBackend，按需拉起外部标准 ACP 子进程并将事件翻译为统一 ModelData。
type Host struct {
	clientName        string
	clientVersion     string
	initTimeout       time.Duration
	remoteSessionFile string

	mu             sync.RWMutex
	persistMu      sync.Mutex
	profiles       map[string]Profile
	order          []string
	cachedModels   map[string][]provider.ModelInfo
	effortVariants map[string]map[string]map[provider.Effort]string
	devinInProcess map[string]bool
	remoteSessions map[string]acpRemoteSessionState
}

//endregion -----------------------------------------------------------------
// region Constructors & Presets --------------------------------------------

// PresetAntigravity returns the standard ACP profile for the Antigravity CLI ("agy acp").
// PresetAntigravity 返回 Antigravity CLI（agy acp）的标准 ACP 预设档案。
func PresetAntigravity() Profile {
	return Profile{
		ID:              "antigravity",
		Name:            "Antigravity ACP",
		Binary:          "agy",
		Args:            []string{"acp"},
		ProtocolVersion: DefaultProtocolVersion,
	}
}

// PresetDevin returns the standard ACP profile for Cognition's Devin CLI ("devin acp").
// PresetDevin 返回 Devin CLI（devin acp）的标准 ACP 预设档案。
func PresetDevin() Profile {
	return Profile{
		ID:              "devin",
		Name:            "Devin ACP",
		Binary:          "devin",
		Args:            []string{"acp"},
		ProtocolVersion: DefaultProtocolVersion,
	}
}

// PresetFactory returns the standard ACP profile for Factory Droid ("droid exec --output-format acp").
// PresetFactory 返回 Factory Droid（droid exec --output-format acp）的标准 ACP 预设档案。
func PresetFactory() Profile {
	return Profile{
		ID:              "factory",
		Name:            "Factory Droid ACP",
		Binary:          "droid",
		Args:            []string{"exec", "--output-format", "acp"},
		ProtocolVersion: DefaultProtocolVersion,
	}
}

// CustomProfile constructs a user-defined standard ACP CLI agent profile.
// CustomProfile 构造用户自定义的任意标准 ACP CLI 代理档案。
func CustomProfile(id, name, binary string, args []string) Profile {
	return Profile{
		ID:              strings.ToLower(strings.TrimSpace(id)),
		Name:            strings.TrimSpace(name),
		Binary:          strings.TrimSpace(binary),
		Args:            append([]string(nil), args...),
		ProtocolVersion: DefaultProtocolVersion,
	}
}

// DefaultProfiles returns the built-in ACP presets (Antigravity, Devin, Factory).
// DefaultProfiles 返回内置的三大标准 ACP 预设（Antigravity、Devin、Factory）。
func DefaultProfiles() []Profile {
	return []Profile{
		PresetAntigravity(),
		PresetDevin(),
		PresetFactory(),
	}
}

// New creates a stateless ACP Host initialized with cfg.Profiles (or DefaultProfiles when omitted).
// New 创建无状态 ACP 宿主实例；未指定档案时默认加载 Antigravity、Devin 与 Factory 预设。
func New(cfg Config) *Host {
	clientName := strings.TrimSpace(cfg.ClientName)
	if clientName == "" {
		clientName = DefaultClientName
	}
	clientVersion := strings.TrimSpace(cfg.ClientVersion)
	if clientVersion == "" {
		clientVersion = DefaultClientVersion
	}
	initTimeout := cfg.InitTimeout
	if initTimeout <= 0 {
		initTimeout = DefaultInitTimeout
	}

	profiles := cfg.Profiles
	if len(profiles) == 0 {
		profiles = DefaultProfiles()
	}

	h := &Host{
		clientName:        clientName,
		clientVersion:     clientVersion,
		initTimeout:       initTimeout,
		remoteSessionFile: strings.TrimSpace(cfg.RemoteSessionFile),
		profiles:          make(map[string]Profile, len(profiles)),
		cachedModels:      make(map[string][]provider.ModelInfo),
		effortVariants:    make(map[string]map[string]map[provider.Effort]string),
		devinInProcess:    make(map[string]bool),
		remoteSessions:    make(map[string]acpRemoteSessionState),
	}
	for _, p := range profiles {
		h.RegisterProfile(p)
	}
	h.loadRemoteSessionsFromDisk()
	return h
}

// lookupRemoteSession returns a reusable remote ACP session UUID only when profileID, cwd, and prior message count match exactly.
// lookupRemoteSession 仅当远端 ACP 档案、工作目录与前置消息条数完全一致时才返回可复用的远端会话 UUID，跨模型切换或插轮自动失效。
func (h *Host) lookupRemoteSession(localSID, profileID, cwd string, priorMsgCount int) (string, bool) {
	sid := strings.TrimSpace(localSID)
	if sid == "" {
		return "", false
	}
	h.mu.RLock()
	st, ok := h.remoteSessions[sid]
	h.mu.RUnlock()
	if !ok || st.RemoteID == "" {
		return "", false
	}
	if !strings.EqualFold(st.ProfileID, profileID) || !strings.EqualFold(st.CWD, cwd) {
		return "", false
	}
	if st.KnownMsgCount != priorMsgCount {
		return "", false
	}
	return st.RemoteID, true
}

// saveRemoteSession binds localSID to the active remote ACP session UUID and updated synced message count, persisting to RemoteSessionFile when configured.
// saveRemoteSession 将本地会话 ID 绑定到远端 ACP 会话 UUID 及最新同步消息数，并原子落盘以支持重启后续接同一远端会话。
func (h *Host) saveRemoteSession(localSID, profileID, cwd, remoteID string, knownMsgCount int) {
	sid := strings.TrimSpace(localSID)
	rid := strings.TrimSpace(remoteID)
	if sid == "" || rid == "" {
		return
	}
	h.persistMu.Lock()
	defer h.persistMu.Unlock()
	h.mu.Lock()
	if h.remoteSessions == nil {
		h.remoteSessions = make(map[string]acpRemoteSessionState)
	}
	h.remoteSessions[sid] = acpRemoteSessionState{
		ProfileID:     profileID,
		RemoteID:      rid,
		CWD:           cwd,
		KnownMsgCount: knownMsgCount,
	}
	snap := h.snapshotRemoteSessionsLocked()
	path := h.remoteSessionFile
	h.mu.Unlock()
	persistRemoteSessionsAtomic(path, snap)
}

// clearRemoteSession drops any cached remote ACP session binding for localSID after a failed or cancelled turn.
// clearRemoteSession 在回合失败或取消后清理本地会话的远端 ACP 绑定，确保重试从干净上下文重建。
func (h *Host) clearRemoteSession(localSID string) {
	sid := strings.TrimSpace(localSID)
	if sid == "" {
		return
	}
	h.persistMu.Lock()
	defer h.persistMu.Unlock()
	h.mu.Lock()
	_, existed := h.remoteSessions[sid]
	delete(h.remoteSessions, sid)
	var snap map[string]acpRemoteSessionState
	path := h.remoteSessionFile
	if existed && path != "" {
		snap = h.snapshotRemoteSessionsLocked()
	}
	h.mu.Unlock()
	if existed && path != "" {
		persistRemoteSessionsAtomic(path, snap)
	}
}

// snapshotRemoteSessionsLocked returns a shallow copy of h.remoteSessions while holding h.mu.
// snapshotRemoteSessionsLocked 在持锁状态下生成远端 ACP 会话绑定表的副本供锁外原子写盘。
func (h *Host) snapshotRemoteSessionsLocked() map[string]acpRemoteSessionState {
	out := make(map[string]acpRemoteSessionState, len(h.remoteSessions))
	for k, v := range h.remoteSessions {
		out[k] = v
	}
	return out
}

// loadRemoteSessionsFromDisk restores persisted local->remote ACP session bindings from h.remoteSessionFile if present.
// loadRemoteSessionsFromDisk 启动时从本机缓存文件恢复本地会话到远端 ACP 会话 UUID 的绑定映射。
func (h *Host) loadRemoteSessionsFromDisk() {
	if h.remoteSessionFile == "" {
		return
	}
	raw, err := os.ReadFile(h.remoteSessionFile)
	if err != nil || len(raw) == 0 {
		return
	}
	var doc map[string]acpRemoteSessionState
	if json.Unmarshal(raw, &doc) != nil || len(doc) == 0 {
		return
	}
	h.mu.Lock()
	for k, v := range doc {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v.RemoteID) != "" {
			h.remoteSessions[strings.TrimSpace(k)] = v
		}
	}
	h.mu.Unlock()
}

// persistRemoteSessionsAtomic atomically writes the local-only ACP session binding map to path.
// persistRemoteSessionsAtomic 采用 CreateTemp -> Sync -> Close -> Rename 原子写入远端 ACP 会话绑定缓存。
func persistRemoteSessionsAtomic(path string, snap map[string]acpRemoteSessionState) {
	if strings.TrimSpace(path) == "" {
		return
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "acp_sessions.*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	_ = tmp.Sync()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(path)
		if err2 := os.Rename(tmpPath, path); err2 != nil {
			_ = os.Remove(tmpPath)
		}
	}
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// RegisterProfile adds or replaces an ACP agent profile in the host registry.
// RegisterProfile 向宿主注册表新增或更新一个 ACP 代理档案。
func (h *Host) RegisterProfile(p Profile) {
	id := strings.ToLower(strings.TrimSpace(p.ID))
	if id == "" {
		return
	}
	p.ID = id
	if p.Name == "" {
		p.Name = id
	}
	if p.ProtocolVersion <= 0 {
		p.ProtocolVersion = DefaultProtocolVersion
	}

	h.mu.Lock()
	if _, exists := h.profiles[id]; !exists {
		h.order = append(h.order, id)
	}
	h.profiles[id] = p
	delete(h.cachedModels, id)
	delete(h.effortVariants, id)
	h.mu.Unlock()
}

// SetProfilePath updates the explicit executable path for a registered profile and clears its cached models only when the path actually changes.
// SetProfilePath 更新已注册 ACP 档案的显式可执行文件路径；仅当路径实际变化时才清空模型缓存。
func (h *Host) SetProfilePath(id, explicitPath string) bool {
	norm := strings.ToLower(strings.TrimSpace(id))
	cleanPath := strings.TrimSpace(explicitPath)
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.profiles[norm]
	if !ok {
		return false
	}
	if p.ExplicitPath == cleanPath {
		return true
	}
	p.ExplicitPath = cleanPath
	h.profiles[norm] = p
	delete(h.cachedModels, norm)
	delete(h.effortVariants, norm)
	return true
}

// ProfileStatus checks whether the CLI executable for profileID is currently discoverable.
// ProfileStatus 检测指定 ACP 档案的 CLI 可执行文件是否就绪，并返回解析路径与用户显式配置路径。
func (h *Host) ProfileStatus(profileID string) (found bool, binaryPath string, explicitPath string, err error) {
	p, ok := h.lookupProfile(profileID)
	if !ok {
		return false, "", "", &provider.Error{
			Kind:     provider.ErrNotFound,
			Provider: "acp",
			Message:  fmt.Sprintf("unknown acp profile %q", profileID),
		}
	}
	bin, findErr := FindBinary(p)
	if findErr != nil {
		return false, "", p.ExplicitPath, findErr
	}
	return true, bin, p.ExplicitPath, nil
}

// CachedProfileModels returns cached discovered models for profileID, or its default profile entry when the CLI exists.
// CachedProfileModels 非阻塞地返回指定 ACP 档案已缓存的可用模型列表（未探测过但 CLI 存在时返回默认代理条目）。
func (h *Host) CachedProfileModels(profileID string) []provider.ModelInfo {
	p, ok := h.lookupProfile(profileID)
	if !ok {
		return nil
	}
	if _, err := FindBinary(p); err != nil {
		return nil
	}
	h.mu.RLock()
	cached := h.cachedModels[p.ID]
	h.mu.RUnlock()
	if len(cached) > 0 {
		out := make([]provider.ModelInfo, len(cached))
		copy(out, cached)
		return out
	}
	return []provider.ModelInfo{defaultProfileModelInfo(p)}
}

// DiscoveredProfileModels returns real discovered (or disk-seeded) models for profileID without falling back to the bare default placeholder.
// DiscoveredProfileModels 仅返回已真实探测到或由磁盘缓存预热的模型列表，绝不返回仅有单个默认占位项的假列表。
func (h *Host) DiscoveredProfileModels(profileID string) []provider.ModelInfo {
	p, ok := h.lookupProfile(profileID)
	if !ok {
		return nil
	}
	h.mu.RLock()
	cached := h.cachedModels[p.ID]
	h.mu.RUnlock()
	if isBareProfilePlaceholder(p.ID, cached) {
		return nil
	}
	out := make([]provider.ModelInfo, len(cached))
	copy(out, cached)
	return out
}

// SeedCachedModels warms h.cachedModels from a persistent disk cache on startup when live probing has not populated profileID yet,
// folding any effort-suffixed ACP model entries (such as AGY's "(Low)/(Medium)/(High)/(XHigh)" models) into canonical base models.
// SeedCachedModels 在启动阶段用本地磁盘缓存预热 ACP 模型列表并折叠思考等级拆分项，返回归并后的规范模型列表。
func (h *Host) SeedCachedModels(profileID string, models []provider.ModelInfo) []provider.ModelInfo {
	p, ok := h.lookupProfile(profileID)
	if !ok || isBareProfilePlaceholder(p.ID, models) {
		return nil
	}
	folded, variants := FoldModelInfos(p.ID, models)
	h.mu.Lock()
	if isBareProfilePlaceholder(p.ID, h.cachedModels[p.ID]) {
		cp := make([]provider.ModelInfo, len(folded))
		copy(cp, folded)
		h.cachedModels[p.ID] = cp
	}
	if len(variants) > 0 && len(h.effortVariants[p.ID]) == 0 {
		h.effortVariants[p.ID] = variants
	}
	h.mu.Unlock()
	return folded
}

// setEffortVariants stores the baseNativeID -> effort -> wireModelID mapping for profileID.
// setEffortVariants 缓存指定 ACP 档案的基础模型 ID 与各思考等级对应底层模型 ID 的映射表。
func (h *Host) setEffortVariants(profileID string, variants map[string]map[provider.Effort]string) {
	if len(variants) == 0 {
		return
	}
	norm := strings.ToLower(strings.TrimSpace(profileID))
	h.mu.Lock()
	if h.effortVariants == nil {
		h.effortVariants = make(map[string]map[string]map[provider.Effort]string)
	}
	h.effortVariants[norm] = variants
	h.mu.Unlock()
}

// resolveWireModel maps a canonical folded ACP modelOverride + requested effort back to the exact raw ACP modelId expected on the wire.
// resolveWireModel 将归并后的逻辑模型名与思考等级反向解析为外部 ACP 代理实际识别的底层 modelId（并兼容非变体模型与旧后缀 ID）。
func (h *Host) resolveWireModel(
	profileID string,
	modelOverride string,
	requested provider.Effort,
	liveVariants map[string]map[provider.Effort]string,
) string {
	trimmed := strings.TrimSpace(modelOverride)
	if trimmed == "" {
		return ""
	}
	variants := liveVariants
	if len(variants) == 0 {
		h.mu.RLock()
		variants = h.effortVariants[strings.ToLower(strings.TrimSpace(profileID))]
		h.mu.RUnlock()
	}
	if len(variants) == 0 {
		return trimmed
	}

	reqEff := provider.NormalizeEffort(string(requested))
	lookupKey := strings.ToLower(trimmed)
	if effMap, ok := variants[lookupKey]; ok && len(effMap) > 0 {
		return pickVariantForEffort(effMap, reqEff)
	}
	// If caller passed a legacy suffixed raw ID (e.g. from an older saved session), respect an explicit effort switch cleanly.
	if baseNative, _, eff, _ := parseACPEffortVariant(trimmed, ""); eff != provider.EffortDefault && baseNative != "" {
		if effMap, ok := variants[strings.ToLower(baseNative)]; ok && len(effMap) > 0 && reqEff != provider.EffortDefault {
			return pickVariantForEffort(effMap, reqEff)
		}
	}
	return trimmed
}

// isBareProfilePlaceholder reports whether models is empty or contains only the synthetic fallback entry "acp:<id>".
// isBareProfilePlaceholder 判断模型切片是否为空或仅包含单个合成占位条目 "acp:<id>"。
func isBareProfilePlaceholder(profileID string, models []provider.ModelInfo) bool {
	if len(models) == 0 {
		return true
	}
	return len(models) == 1 && strings.EqualFold(strings.TrimSpace(models[0].ID), "acp:"+profileID)
}

// ProbeModels discovers selectable models advertised by profileID via ACP initialize + session/new,
// preserving any existing real cached catalog if the live subprocess probe times out or fails.
// ProbeModels 通过 ACP initialize + session/new 探测外部代理宣称的模型列表；若探测超时或失败，保留已有真实缓存绝不退化覆盖。
func (h *Host) ProbeModels(ctx context.Context, profileID string, refresh bool) ([]provider.ModelInfo, error) {
	p, ok := h.lookupProfile(profileID)
	if !ok {
		return nil, &provider.Error{
			Kind:     provider.ErrNotFound,
			Provider: "acp",
			Message:  fmt.Sprintf("unknown acp profile %q", profileID),
		}
	}
	binPath, err := FindBinary(p)
	if err != nil {
		h.mu.Lock()
		delete(h.cachedModels, p.ID)
		h.mu.Unlock()
		return nil, err
	}

	if !refresh {
		h.mu.RLock()
		cached := h.cachedModels[p.ID]
		h.mu.RUnlock()
		if !isBareProfilePlaceholder(p.ID, cached) {
			out := make([]provider.ModelInfo, len(cached))
			copy(out, cached)
			return out, nil
		}
	}

	probeTimeout := 20 * time.Second
	if p.ID == "devin" {
		probeTimeout = 35 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	discovered, probeErr := h.probeBinaryModels(probeCtx, p, binPath)
	h.mu.Lock()
	existing := h.cachedModels[p.ID]
	if probeErr == nil && !isBareProfilePlaceholder(p.ID, discovered) {
		h.cachedModels[p.ID] = discovered
	} else if !isBareProfilePlaceholder(p.ID, existing) {
		// Preserve previously discovered / disk-seeded models instead of overwriting with bare placeholder.
		discovered = existing
	} else {
		discovered = []provider.ModelInfo{defaultProfileModelInfo(p)}
		h.cachedModels[p.ID] = discovered
	}
	h.mu.Unlock()

	out := make([]provider.ModelInfo, len(discovered))
	copy(out, discovered)
	return out, nil
}

// Models returns selectable ACP profiles whose CLI binary is discoverable on this machine.
// Models 列举本机可定位到 CLI 可执行文件的 ACP 外部代理条目。
func (h *Host) Models(_ context.Context) ([]provider.ModelInfo, error) {
	h.mu.RLock()
	ordered := make([]Profile, 0, len(h.order))
	for _, id := range h.order {
		ordered = append(ordered, h.profiles[id])
	}
	h.mu.RUnlock()

	out := make([]provider.ModelInfo, 0, len(ordered))
	for _, p := range ordered {
		out = append(out, h.CachedProfileModels(p.ID)...)
	}
	return out, nil
}

// RunAgent spawns the matching ACP CLI subprocess, runs one stateless ACP turn, and translates all updates into ModelData.
// RunAgent 启动对应 ACP 子进程、执行单次无状态 ACP 回合，并将全部通知翻译为统一 ModelData 流。
func (h *Host) RunAgent(
	ctx context.Context,
	req provider.Request,
	emit provider.EmitFunc,
	onInteract provider.InteractFunc,
) error {
	if emit == nil {
		return &provider.Error{Kind: provider.ErrInvalidRequest, Provider: "acp", Message: "emit callback is required"}
	}

	profileID, modelOverride := parseACPModelID(req.ModelID)
	profile, ok := h.lookupProfile(profileID)
	if !ok {
		return &provider.Error{
			Kind:     provider.ErrNotFound,
			Provider: "acp",
			Message:  fmt.Sprintf("unknown acp profile %q", profileID),
		}
	}

	binPath, err := FindBinary(profile)
	if err != nil {
		return &provider.Error{
			Kind:     provider.ErrNotFound,
			Provider: "acp:" + profile.ID,
			Message:  err.Error(),
			Cause:    err,
		}
	}

	launchArgs := h.resolveLaunchArgs(ctx, profile, binPath)
	cmd := buildACPCommand(binPath, launchArgs)
	if strings.TrimSpace(req.WorkingDir) != "" {
		cmd.Dir = req.WorkingDir
	}
	if len(profile.Env) > 0 {
		cmd.Env = append(os.Environ(), profile.Env...)
	}
	configureSubprocess(cmd)

	stderrBuf := newStderrRingBuffer(64 * 1024)
	cmd.Stderr = stderrBuf

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("acp stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("acp stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return &provider.Error{
			Kind:     provider.ErrProvider,
			Provider: "acp:" + profile.ID,
			Message:  fmt.Sprintf("start acp binary %q: %v", binPath, err),
			Cause:    err,
		}
	}

	guard := attachChildGuard(cmd.Process.Pid)
	defer func() {
		_ = stdin.Close()
		_ = stdout.Close()
		releaseChildGuard(cmd, guard)
	}()

	turnErr := runACPTurn(ctx, h, profile, modelOverride, stdout, stdin, req, emit, onInteract)
	if turnErr != nil {
		if tail := stderrBuf.Tail(600); tail != "" && !strings.Contains(turnErr.Error(), tail) {
			return fmt.Errorf("%w (stderr: %s)", turnErr, tail)
		}
	}
	return turnErr
}

// probeBinaryModels starts a short-lived ACP subprocess to inspect available models returned by session/new.
// probeBinaryModels 拉起短生命周期 ACP 子进程执行握手与 session/new，提取代理返回的可用模型目录。
func (h *Host) probeBinaryModels(ctx context.Context, profile Profile, binPath string) ([]provider.ModelInfo, error) {
	var cliMeta map[string]devinCLIMeta
	var metaWG sync.WaitGroup
	if profile.ID == "devin" {
		metaWG.Add(1)
		go func() {
			defer metaWG.Done()
			cliMeta = fetchDevinCLIMetadata(ctx, profile, binPath)
		}()
	}

	launchArgs := h.resolveLaunchArgs(ctx, profile, binPath)
	cmd := buildACPCommand(binPath, launchArgs)
	if len(profile.Env) > 0 {
		cmd.Env = append(os.Environ(), profile.Env...)
	}
	configureSubprocess(cmd)
	stderrBuf := newStderrRingBuffer(64 * 1024)
	cmd.Stderr = stderrBuf

	stdin, err := cmd.StdinPipe()
	if err != nil {
		metaWG.Wait()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		metaWG.Wait()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		metaWG.Wait()
		return nil, err
	}
	guard := attachChildGuard(cmd.Process.Pid)
	defer func() {
		_ = stdin.Close()
		_ = stdout.Close()
		releaseChildGuard(cmd, guard)
	}()

	models, err := probeACPModels(ctx, h, profile, stdout, stdin, func() map[string]devinCLIMeta {
		metaWG.Wait()
		return cliMeta
	})
	metaWG.Wait()
	if err != nil {
		if tail := stderrBuf.Tail(600); tail != "" && !strings.Contains(err.Error(), tail) {
			return nil, fmt.Errorf("%w (stderr: %s)", err, tail)
		}
	}
	return models, err
}

// devinVersionPattern extracts major.minor.patch numeric tuples from "devin --version" output.
// devinVersionPattern 从 devin --version 输出中提取三段数字版本号以判断是否支持 --process-model in-process。
var devinVersionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// resolveLaunchArgs prepends "--process-model in-process" for Devin CLI >= 3000.13.4 so ACP sessions own their subprocess cleanly.
// resolveLaunchArgs 为 3000.13.4 及以上版本的 Devin CLI 自动附加 --process-model in-process，避免复用过期后台守护进程。
func (h *Host) resolveLaunchArgs(ctx context.Context, profile Profile, binPath string) []string {
	args := append([]string(nil), profile.Args...)
	if profile.ID != "devin" || len(args) == 0 || args[0] != "acp" {
		return args
	}
	for _, a := range args {
		if a == "--process-model" || strings.HasPrefix(a, "--process-model=") {
			return args
		}
	}
	h.mu.RLock()
	useInProc, cached := h.devinInProcess[binPath]
	h.mu.RUnlock()
	if !cached {
		useInProc = probeDevinSupportsInProcess(ctx, profile, binPath)
		h.mu.Lock()
		if h.devinInProcess == nil {
			h.devinInProcess = make(map[string]bool)
		}
		h.devinInProcess[binPath] = useInProc
		h.mu.Unlock()
	}
	if useInProc {
		return append([]string{"--process-model", "in-process"}, args...)
	}
	return args
}

// probeDevinSupportsInProcess checks "devin --version" and reports whether the binary supports "--process-model in-process" (>= 3000.13.4).
// probeDevinSupportsInProcess 调用 devin --version 判断当前二进制版本是否达到 3000.13.4 以上。
func probeDevinSupportsInProcess(ctx context.Context, profile Profile, binPath string) bool {
	vCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := buildACPCommand(binPath, []string{"--version"})
	if len(profile.Env) > 0 {
		cmd.Env = append(os.Environ(), profile.Env...)
	}
	configureSubprocess(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return false
	}
	guard := attachChildGuard(cmd.Process.Pid)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		releaseChildGuard(cmd, guard)
		if err != nil {
			return false
		}
		return devinVersionAtLeast(out.String(), 3000, 13, 4)
	case <-vCtx.Done():
		releaseChildGuard(cmd, guard)
		return false
	}
}

// devinVersionAtLeast compares a "devin --version" string against a minimum (major, minor, patch) tuple.
// devinVersionAtLeast 将 devin --version 输出文本与指定的三段最低版本号进行比较。
func devinVersionAtLeast(raw string, minMaj, minMin, minPatch int) bool {
	m := devinVersionPattern.FindStringSubmatch(raw)
	if len(m) != 4 {
		return false
	}
	maj, err1 := strconv.Atoi(m[1])
	min, err2 := strconv.Atoi(m[2])
	pat, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	if maj != minMaj {
		return maj > minMaj
	}
	if min != minMin {
		return min > minMin
	}
	return pat >= minPatch
}

// devinCLIMeta holds context window, max output, and family metadata parsed from "devin models list --format json".
// devinCLIMeta 保存从 devin models list --format json 解析出的上下文窗口、最大输出与家族名称元数据。
type devinCLIMeta struct {
	ContextWindow int
	MaxOutput     int
	FamilyLabel   string
	Free          bool
}

// fetchDevinCLIMetadata invokes "devin models list --format json" (best effort) to enrich Devin ACP models with context windows.
// fetchDevinCLIMetadata 尝试执行 devin models list --format json，为 Devin ACP 模型补全真实上下文窗口与最大输出。
func fetchDevinCLIMetadata(ctx context.Context, profile Profile, binPath string) map[string]devinCLIMeta {
	cCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := buildACPCommand(binPath, []string{"models", "list", "--format", "json"})
	if len(profile.Env) > 0 {
		cmd.Env = append(os.Environ(), profile.Env...)
	}
	configureSubprocess(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return nil
	}
	guard := attachChildGuard(cmd.Process.Pid)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		releaseChildGuard(cmd, guard)
		if err != nil {
			return nil
		}
		return parseDevinModelsJSON(out.Bytes())
	case <-cCtx.Done():
		releaseChildGuard(cmd, guard)
		return nil
	}
}

// parseDevinModelsJSON decodes the JSON output of "devin models list --format json" keyed by model_uid and family slug.
// parseDevinModelsJSON 解析 devin models list --format json 返回的家族与变体清单，生成按 model_uid 与家族 slug 索引的元数据表。
func parseDevinModelsJSON(raw []byte) map[string]devinCLIMeta {
	var doc struct {
		Families []struct {
			FamilyLabel string `json:"family_label"`
			Slug        string `json:"slug"`
			Variants    []struct {
				ModelUID         string `json:"model_uid"`
				Label            string `json:"label"`
				MaxContextTokens int    `json:"max_context_tokens"`
				MaxOutputTokens  int    `json:"max_output_tokens"`
				CostTier         string `json:"cost_tier"`
			} `json:"variants"`
		} `json:"families"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Families) == 0 {
		return nil
	}
	info := make(map[string]devinCLIMeta, len(doc.Families)*2)
	for _, fam := range doc.Families {
		slug := strings.TrimSpace(fam.Slug)
		famLabel := strings.TrimSpace(fam.FamilyLabel)
		trustedFamLabel := ""
		if famLabel != "" {
			distinctLabel := false
			distinctVariant := false
			for _, v := range fam.Variants {
				uid := strings.TrimSpace(v.ModelUID)
				if uid == "" {
					continue
				}
				if !strings.EqualFold(strings.TrimSpace(v.Label), famLabel) {
					distinctLabel = true
				}
				if slug != "" && uid != slug {
					distinctVariant = true
				}
			}
			if distinctLabel || distinctVariant {
				trustedFamLabel = famLabel
			}
		}
		minWin := 0
		minOut := 0
		allFree := true
		hasVariant := false
		for _, v := range fam.Variants {
			uid := strings.TrimSpace(v.ModelUID)
			if uid == "" {
				continue
			}
			hasVariant = true
			isFree := strings.EqualFold(strings.TrimSpace(v.CostTier), "Free")
			info[uid] = devinCLIMeta{
				ContextWindow: v.MaxContextTokens,
				MaxOutput:     v.MaxOutputTokens,
				FamilyLabel:   trustedFamLabel,
				Free:          isFree,
			}
			if v.MaxContextTokens > 0 && (minWin == 0 || v.MaxContextTokens < minWin) {
				minWin = v.MaxContextTokens
			}
			if v.MaxOutputTokens > 0 && (minOut == 0 || v.MaxOutputTokens < minOut) {
				minOut = v.MaxOutputTokens
			}
			if !isFree {
				allFree = false
			}
		}
		if slug != "" && hasVariant {
			if _, exists := info[slug]; !exists && (minWin > 0 || minOut > 0) {
				info[slug] = devinCLIMeta{
					ContextWindow: minWin,
					MaxOutput:     minOut,
					FamilyLabel:   trustedFamLabel,
					Free:          allFree,
				}
			}
		}
	}
	return info
}

// defaultProfileModelInfo builds the fallback ModelInfo entry representing one ACP profile when no sub-models are listed.
// defaultProfileModelInfo 构造单个 ACP 档案在未上报细分模型时的默认 ModelInfo 代理条目。
func defaultProfileModelInfo(p Profile) provider.ModelInfo {
	return provider.ModelInfo{
		ID:           "acp:" + p.ID,
		NativeID:     p.ID,
		DisplayName:  p.Name,
		ProviderID:   "acp:" + p.ID,
		ProviderName: p.Name,
		Kind:         provider.BackendACP,
		Caps: provider.Capabilities{
			Images: true,
			Tools:  true,
		},
	}
}

// lookupProfile retrieves one registered ACP profile by normalized ID.
// lookupProfile 按小写化 ID 从宿主注册表中查询对应的 ACP 档案。
func (h *Host) lookupProfile(id string) (Profile, bool) {
	h.mu.RLock()
	p, ok := h.profiles[strings.ToLower(strings.TrimSpace(id))]
	h.mu.RUnlock()
	return p, ok
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// parseACPModelID splits "acp:<profileID>" or "acp:<profileID>:<modelOverride>" into profile and optional model.
// parseACPModelID 将 "acp:<档案名>" 或 "acp:<档案名>:<指定模型>" 拆解为档案 ID 与可选模型覆盖名。
func parseACPModelID(modelID string) (string, string) {
	trimmed := strings.TrimSpace(modelID)
	trimmed = strings.TrimPrefix(trimmed, "acp:")
	profileID, override, _ := strings.Cut(trimmed, ":")
	return strings.ToLower(strings.TrimSpace(profileID)), strings.TrimSpace(override)
}

//endregion -----------------------------------------------------------------
