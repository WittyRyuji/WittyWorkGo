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
	"context"
	"fmt"
	"os"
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
	Profiles      []Profile
	ClientName    string
	ClientVersion string
	InitTimeout   time.Duration
}

// Host implements provider.AgentBackend by launching stateless standard ACP subprocesses.
// Host 实现 provider.AgentBackend，按需拉起外部标准 ACP 子进程并将事件翻译为统一 ModelData。
type Host struct {
	clientName    string
	clientVersion string
	initTimeout   time.Duration

	mu           sync.RWMutex
	profiles     map[string]Profile
	order        []string
	cachedModels map[string][]provider.ModelInfo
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
		clientName:    clientName,
		clientVersion: clientVersion,
		initTimeout:   initTimeout,
		profiles:      make(map[string]Profile, len(profiles)),
		cachedModels:  make(map[string][]provider.ModelInfo),
	}
	for _, p := range profiles {
		h.RegisterProfile(p)
	}
	return h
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
	h.mu.Unlock()
}

// SetProfilePath updates the explicit executable path for a registered profile and clears its cached models.
// SetProfilePath 更新已注册 ACP 档案的显式可执行文件路径并清空对应模型缓存（传空串恢复自动检测）。
func (h *Host) SetProfilePath(id, explicitPath string) bool {
	norm := strings.ToLower(strings.TrimSpace(id))
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.profiles[norm]
	if !ok {
		return false
	}
	p.ExplicitPath = strings.TrimSpace(explicitPath)
	h.profiles[norm] = p
	delete(h.cachedModels, norm)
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

// ProbeModels discovers selectable models advertised by profileID via ACP initialize + session/new,
// falling back to the default profile entry when the CLI omits an explicit model catalog.
// ProbeModels 通过 ACP initialize + session/new 探测外部代理宣称的模型列表并缓存；若代理未上报模型列表则回退为默认代理条目。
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
		if len(cached) > 0 {
			out := make([]provider.ModelInfo, len(cached))
			copy(out, cached)
			return out, nil
		}
	}

	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	discovered, probeErr := h.probeBinaryModels(probeCtx, p, binPath)
	if probeErr != nil || len(discovered) == 0 {
		discovered = []provider.ModelInfo{defaultProfileModelInfo(p)}
	}
	h.mu.Lock()
	h.cachedModels[p.ID] = discovered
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

	cmd := buildACPCommand(binPath, profile.Args)
	if strings.TrimSpace(req.WorkingDir) != "" {
		cmd.Dir = req.WorkingDir
	}
	if len(profile.Env) > 0 {
		cmd.Env = append(os.Environ(), profile.Env...)
	}
	configureSubprocess(cmd)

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

	return runACPTurn(ctx, h, profile, modelOverride, stdout, stdin, req, emit, onInteract)
}

// probeBinaryModels starts a short-lived ACP subprocess to inspect available models returned by session/new.
// probeBinaryModels 拉起短生命周期 ACP 子进程执行握手与 session/new，提取代理返回的可用模型目录。
func (h *Host) probeBinaryModels(ctx context.Context, profile Profile, binPath string) ([]provider.ModelInfo, error) {
	cmd := buildACPCommand(binPath, profile.Args)
	if len(profile.Env) > 0 {
		cmd.Env = append(os.Environ(), profile.Env...)
	}
	configureSubprocess(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	guard := attachChildGuard(cmd.Process.Pid)
	defer func() {
		_ = stdin.Close()
		_ = stdout.Close()
		releaseChildGuard(cmd, guard)
	}()

	return probeACPModels(ctx, h, profile, stdout, stdin)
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
