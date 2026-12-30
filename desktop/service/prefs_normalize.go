/*
    WITTYCODE APPLICATION

	Desktop interface, window geometry, Fusion roster, and runtime preference defaults and clamping normalization

    File    : desktop/service/prefs_normalize.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:45
	Note	: Keeps default builders and strict bounds clamping cleanly separated from SettingsService I/O handlers.
*/

package service

import (
	"strings"
	"unicode/utf8"
	"wittycode/core/lattice"

	"wittycode/core"
)

// region Defaults & Normalization ------------------------------------------

// DefaultWindowBounds returns default centered 1440x900 desktop window bounds.
// DefaultWindowBounds 返回首次启动默认的 1440x900 居中窗口尺寸配置。
func DefaultWindowBounds() WindowBoundsDTO {
	return WindowBoundsDTO{
		HasPosition: false,
		Width:       DefaultWindowWidth,
		Height:      DefaultWindowHeight,
		Maximized:   false,
	}
}

// normalizeWindowBounds clamps window width/height to safe minimums and rejects corrupted minimized coordinates.
// normalizeWindowBounds 规范化窗口宽高下限并过滤 Windows 最小化产生的异常坐标（如 -32000）。
func normalizeWindowBounds(b WindowBoundsDTO) WindowBoundsDTO {
	if b.Width <= 0 {
		b.Width = DefaultWindowWidth
	} else if b.Width < MinWindowWidth {
		b.Width = MinWindowWidth
	}
	if b.Height <= 0 {
		b.Height = DefaultWindowHeight
	} else if b.Height < MinWindowHeight {
		b.Height = MinWindowHeight
	}
	if b.X < -16000 || b.Y < -16000 || b.X > 32000 || b.Y > 32000 {
		b.HasPosition = false
		b.X = 0
		b.Y = 0
	}
	return b
}

// boolOrDefault dereferences an optional *bool pointer, returning fallback when nil.
// boolOrDefault 解引用可选布尔指针，空指针时返回指定默认值。
func boolOrDefault(ptr *bool, fallback bool) bool {
	if ptr == nil {
		return fallback
	}
	return *ptr
}

// DefaultDesktopInterface returns canonical Phase 3 desktop appearance defaults.
// DefaultDesktopInterface 返回 Phase 3 桌面端外观默认配置（en-US、跟随系统、92% 面板不透明度）。
func DefaultDesktopInterface() DesktopInterfaceDTO {
	coreDef := core.DefaultSettings().Interface
	appDef := defaultDesktopAppearanceOnly()
	return DesktopInterfaceDTO{
		Language:          coreDef.Language,
		Theme:             coreDef.Theme,
		PanelDensity:      appDef.PanelDensity,
		BackgroundImage:   appDef.BackgroundImage,
		BackgroundOpacity: appDef.BackgroundOpacity,
		BackgroundBlur:    appDef.BackgroundBlur,
		FontFamily:        coreDef.FontFamily,
		MonoFontFamily:    coreDef.MonoFontFamily,
		FontSize:          coreDef.FontSize,
		Zoom:              coreDef.Zoom,
		WorkspaceMode:     appDef.WorkspaceMode,
		AccentMode:        appDef.AccentMode,
		ReducedMotion:     appDef.ReducedMotion,
		LeftWidth:         appDef.LeftWidth,
		RightWidth:        appDef.RightWidth,
		RightOpen:         boolOrDefault(appDef.RightOpen, true),
	}
}

// DefaultDesktopPrefs returns baseline runtime preferences including canonical Fusion groups and identities.
// DefaultDesktopPrefs 返回默认桌面运行偏好，含 4 个标准内置 Fusion 分组与专家身份契约。
func DefaultDesktopPrefs() DesktopPrefsDTO {
	return DesktopPrefsDTO{
		DefaultAgentName:     "Iris",
		DefaultAgentAvatar:   "",
		DefaultModel:         "",
		DefaultEffort:        "medium",
		DefaultPermission:    "auto",
		StartupBehavior:      "blank-new",
		LastActiveSessionID:  "",
		FollowUpMode:         "queue",
		MaxImageSide:         2048,
		MaxAttachmentMB:      DefaultMaxAttachmentMB,
		CompactAuto:          true,
		CompactAt:            85,
		MaskAuto:             true,
		MaskKeep:             1,
		MaxStepsEnabled:      false,
		MaxSteps:             80,
		MaxOpenSessions:      8,
		ReconnectIntervalSec: 5,
		ReconnectLimit:       3, Lattice: lattice.DefaultPolicy(),
		SoundEnabled:             true,
		SoundQuestion:            "./sound/question.wav",
		SoundComplete:            "./sound/complete.wav",
		SoundError:               "./sound/error.wav",
		FusionMain:               FusionModelSlotDTO{Model: "", Effort: "high"},
		FusionWorkers:            []FusionModelSlotDTO{},
		FusionLights:             []FusionModelSlotDTO{},
		FusionGroups:             defaultFusionGroups(),
		FusionRoleBindings:       defaultFusionRoles(),
		FusionPreference:         65,
		FusionMaxSeconds:         600,
		FusionMaxSecondsAdaptive: true,
		FusionMinSteps:           4,
		FusionMinStepsAdaptive:   true,
		FusionMaxSteps:           40,
		FusionMaxStepsAdaptive:   true,
		AnswerLanguage:           "auto",
		ThinkingLanguage:         "auto",
		GlobalAgentsMd:           defaultGlobalAgentsTemplate(),
		AAFEnabled:               true,
		AAFMode:                  "auto",
		StorageMaxGiB:            8,
		StorageAlertAt:           80,
		StorageFullPolicy:        "stop",
		StorageShares:            StorageSharesDTO{History: 60, Dump: 15, Cache: 15, Index: 10},
		CleanTempCache:           true,
		CleanRebuildableIndex:    true,
		HiddenModels:             []string{},
		ModelEfforts:             map[string]string{},
		DisabledModelEfforts:     map[string][]string{},
		Connections:              defaultOfficialConnectors(),
		Coding:                   defaultCodingPrefs(),
		Shortcuts:                []ShortcutBindingDTO{},
	}
}

// defaultCodingPrefs returns default Pro editor completion, highlight theme, and custom language settings.
// defaultCodingPrefs 返回 Pro 编辑器代码补全、高亮主题与自定义语言默认配置。
func defaultCodingPrefs() *CodingPrefsDTO {
	return &CodingPrefsDTO{
		AutocompleteEnabled:      true,
		AutocompleteOnTyping:     true,
		AutocompleteBufferWords:  true,
		AutocompleteAutoBrackets: true,
		TabSize:                  2,
		HighlightStyle:           "witty-auto",
		CustomLanguages:          []CustomCodeLanguageDTO{},
	}
}

// defaultDesktopAppearanceOnly returns defaults for desktop-exclusive visual parameters.
// defaultDesktopAppearanceOnly 返回桌面专属视觉参数默认值。
func defaultDesktopAppearanceOnly() desktopAppearanceOnly {
	open := true
	return desktopAppearanceOnly{
		PanelDensity:      DefaultPanelDensity,
		BackgroundOpacity: DefaultBackgroundOpacity,
		BackgroundBlur:    DefaultBackgroundBlur,
		WorkspaceMode:     "standard",
		AccentMode:        "fixed",
		ReducedMotion:     false,
		LeftWidth:         DefaultLeftWidth,
		RightWidth:        DefaultRightWidth,
		RightOpen:         &open,
	}
}

// normalizeDesktopAppearanceOnly clamps desktop-only appearance parameters into safe visual ranges.
// normalizeDesktopAppearanceOnly 对桌面专属视觉参数进行安全范围裁剪与合法枚举归一。
func normalizeDesktopAppearanceOnly(a desktopAppearanceOnly) desktopAppearanceOnly {
	if a.PanelDensity == 0 {
		a.PanelDensity = DefaultPanelDensity
	} else if a.PanelDensity < MinPanelDensity {
		a.PanelDensity = MinPanelDensity
	} else if a.PanelDensity > MaxPanelDensity {
		a.PanelDensity = MaxPanelDensity
	}

	if a.BackgroundOpacity < MinBackgroundOpacity {
		a.BackgroundOpacity = MinBackgroundOpacity
	} else if a.BackgroundOpacity > MaxBackgroundOpacity {
		a.BackgroundOpacity = MaxBackgroundOpacity
	}

	if a.BackgroundBlur < MinBackgroundBlur {
		a.BackgroundBlur = MinBackgroundBlur
	} else if a.BackgroundBlur > MaxBackgroundBlur {
		a.BackgroundBlur = MaxBackgroundBlur
	}

	if a.WorkspaceMode != "pro" {
		a.WorkspaceMode = "standard"
	}
	if a.AccentMode != "aaf" {
		a.AccentMode = "fixed"
	}

	if a.LeftWidth == 0 {
		a.LeftWidth = DefaultLeftWidth
	} else if a.LeftWidth < MinLeftWidth {
		a.LeftWidth = MinLeftWidth
	} else if a.LeftWidth > MaxLeftWidth {
		a.LeftWidth = MaxLeftWidth
	}

	if a.RightWidth == 0 {
		a.RightWidth = DefaultRightWidth
	} else if a.RightWidth < MinRightWidth {
		a.RightWidth = MinRightWidth
	} else if a.RightWidth > MaxRightWidth {
		a.RightWidth = MaxRightWidth
	}
	a.BackgroundImage = strings.TrimSpace(a.BackgroundImage)
	return a
}

// normalizeDesktopInterface normalizes both shared core fields and desktop-only fields.
// normalizeDesktopInterface 同时规范化内核共享字段与桌面专属视觉字段。
func normalizeDesktopInterface(in DesktopInterfaceDTO) DesktopInterfaceDTO {
	coreNorm := core.SettingsNormalize(core.Settings{
		Interface: core.InterfaceSettings{
			Language:       in.Language,
			Theme:          in.Theme,
			FontFamily:     in.FontFamily,
			MonoFontFamily: in.MonoFontFamily,
			FontSize:       in.FontSize,
			Zoom:           in.Zoom,
		},
	}).Interface
	rightOpen := in.RightOpen
	appNorm := normalizeDesktopAppearanceOnly(desktopAppearanceOnly{
		PanelDensity:      in.PanelDensity,
		BackgroundImage:   in.BackgroundImage,
		BackgroundOpacity: in.BackgroundOpacity,
		BackgroundBlur:    in.BackgroundBlur,
		WorkspaceMode:     in.WorkspaceMode,
		AccentMode:        in.AccentMode,
		ReducedMotion:     in.ReducedMotion,
		LeftWidth:         in.LeftWidth,
		RightWidth:        in.RightWidth,
		RightOpen:         &rightOpen,
	})
	return DesktopInterfaceDTO{
		Language:          coreNorm.Language,
		Theme:             coreNorm.Theme,
		PanelDensity:      appNorm.PanelDensity,
		BackgroundImage:   appNorm.BackgroundImage,
		BackgroundOpacity: appNorm.BackgroundOpacity,
		BackgroundBlur:    appNorm.BackgroundBlur,
		FontFamily:        coreNorm.FontFamily,
		MonoFontFamily:    coreNorm.MonoFontFamily,
		FontSize:          coreNorm.FontSize,
		Zoom:              coreNorm.Zoom,
		WorkspaceMode:     appNorm.WorkspaceMode,
		AccentMode:        appNorm.AccentMode,
		ReducedMotion:     appNorm.ReducedMotion,
		LeftWidth:         appNorm.LeftWidth,
		RightWidth:        appNorm.RightWidth,
		RightOpen:         boolOrDefault(appNorm.RightOpen, true),
	}
}

// normalizeDesktopPrefs fills missing slices and clamps numeric preferences safely.
// normalizeDesktopPrefs 补齐缺省切片并对数值配置项进行安全裁剪。
func normalizeDesktopPrefs(p DesktopPrefsDTO) DesktopPrefsDTO {
	def := DefaultDesktopPrefs()
	switch strings.ToLower(strings.TrimSpace(p.DefaultPermission)) {
	case "ask", "always-ask", "read-only":
		p.DefaultPermission = "ask"
	case "full", "full-access":
		p.DefaultPermission = "full"
	default:
		p.DefaultPermission = "auto"
	}
	switch p.MaxImageSide {
	case -1, 1024, 1280, 1568, 2048:
	default:
		p.MaxImageSide = def.MaxImageSide
	}
	if p.MaxAttachmentMB <= 0 {
		p.MaxAttachmentMB = DefaultMaxAttachmentMB
	} else if p.MaxAttachmentMB < MinMaxAttachmentMB {
		p.MaxAttachmentMB = MinMaxAttachmentMB
	} else if p.MaxAttachmentMB > MaxMaxAttachmentMB {
		p.MaxAttachmentMB = MaxMaxAttachmentMB
	}
	if p.CompactAt < 50 || p.CompactAt > 95 {
		p.CompactAt = def.CompactAt
	}
	if p.MaskKeep < 0 || p.MaskKeep > 5 {
		p.MaskKeep = def.MaskKeep
	}
	if p.MaxOpenSessions < 1 || p.MaxOpenSessions > 16 {
		p.MaxOpenSessions = def.MaxOpenSessions
	}
	if p.StorageMaxGiB < 1 {
		p.StorageMaxGiB = def.StorageMaxGiB
	}
	if p.AAFMode != "custom" {
		p.AAFMode = "auto"
	}
	if p.StartupBehavior != "restore-last" {
		p.StartupBehavior = "blank-new"
	}
	p.LastActiveSessionID = strings.TrimSpace(p.LastActiveSessionID)
	if p.FollowUpMode != "steer" {
		p.FollowUpMode = "queue"
	}
	if strings.TrimSpace(p.DefaultEffort) == "" {
		p.DefaultEffort = def.DefaultEffort
	}
	if strings.TrimSpace(p.DefaultPermission) == "" {
		p.DefaultPermission = def.DefaultPermission
	}
	if p.MaxSteps < 1 {
		p.MaxSteps = def.MaxSteps
	}
	if p.ReconnectIntervalSec < 1 {
		p.ReconnectIntervalSec = def.ReconnectIntervalSec
	}
	if lattice.MemoryPolicyValidate(p.Lattice) != nil {
		p.Lattice = def.Lattice
	}
	if p.ReconnectLimit < 0 || p.ReconnectLimit > 10 {
		p.ReconnectLimit = def.ReconnectLimit
	}
	if p.StorageAlertAt < 50 || p.StorageAlertAt > 99 {
		p.StorageAlertAt = def.StorageAlertAt
	}
	if p.FusionWorkers == nil {
		p.FusionWorkers = []FusionModelSlotDTO{}
	}
	if p.FusionLights == nil {
		p.FusionLights = []FusionModelSlotDTO{}
	}
	if len(p.FusionGroups) == 0 {
		p.FusionGroups = defaultFusionGroups()
	}
	if len(p.FusionRoleBindings) == 0 {
		p.FusionRoleBindings = defaultFusionRoles()
	}
	if p.HiddenModels == nil {
		p.HiddenModels = []string{}
	}
	if strings.TrimSpace(p.DefaultAgentName) == "" {
		p.DefaultAgentName = "Iris"
	}
	// Built-in default avatar stays empty in user settings; only custom user-imported or explicit URLs persist.
	av := strings.TrimSpace(p.DefaultAgentAvatar)
	if av != "" &&
		!strings.HasPrefix(av, "/avatar/") &&
		!strings.HasPrefix(av, "/aaf-pack/") &&
		!strings.HasPrefix(av, "data:") &&
		!strings.HasPrefix(av, "blob:") &&
		!strings.HasPrefix(av, "http://") &&
		!strings.HasPrefix(av, "https://") {
		av = ""
	}
	p.DefaultAgentAvatar = av
	if p.Connections == nil {
		p.Connections = defaultOfficialConnectors()
	}
	if p.Shortcuts == nil {
		p.Shortcuts = []ShortcutBindingDTO{}
	}
	if p.ModelEfforts == nil {
		p.ModelEfforts = map[string]string{}
	}
	if p.DisabledModelEfforts == nil {
		p.DisabledModelEfforts = map[string][]string{}
	}
	if p.Coding == nil {
		p.Coding = defaultCodingPrefs()
	} else {
		if p.Coding.TabSize != 4 {
			p.Coding.TabSize = 2
		}
		switch strings.TrimSpace(p.Coding.HighlightStyle) {
		case "witty-auto", "github", "one-dark", "tokyo-night", "dracula", "nord", "catppuccin", "monokai", "solarized":
		default:
			p.Coding.HighlightStyle = "witty-auto"
		}
		if p.Coding.CustomLanguages == nil {
			p.Coding.CustomLanguages = []CustomCodeLanguageDTO{}
		}
		for i := range p.Coding.CustomLanguages {
			if p.Coding.CustomLanguages[i].Extensions == nil {
				p.Coding.CustomLanguages[i].Extensions = []string{}
			}
			if p.Coding.CustomLanguages[i].Keywords == nil {
				p.Coding.CustomLanguages[i].Keywords = []string{}
			}
			if p.Coding.CustomLanguages[i].Types == nil {
				p.Coding.CustomLanguages[i].Types = []string{}
			}
			if p.Coding.CustomLanguages[i].Snippets == nil {
				p.Coding.CustomLanguages[i].Snippets = []string{}
			}
		}
	}
	// H3: Strip externally discovered MCP command/args/URL summaries before persisting to settings.json;
	// keep only lightweight {id, kind, name, enabled} toggles so external credentials never land in settings.json.
	if len(p.Connections) > 0 {
		cleanConns := make([]LocalExtensionDTO, 0, len(p.Connections))
		for _, c := range p.Connections {
			if c.Kind == "mcp" {
				// P3-7: Custom MCPs live strictly in encrypted auth/mcp.json; keep only read-only sanitized local discoveries here.
				if !strings.HasPrefix(c.ID, "local-mcp-") {
					continue
				}
				c.Command = ""
				c.Description = ""
			}
			cleanConns = append(cleanConns, c)
		}
		p.Connections = cleanConns
	}

	p.PersonaMd = clampUTF8Bytes(p.PersonaMd, 4096)
	p.GlobalAgentsMd = clampUTF8Bytes(p.GlobalAgentsMd, 32768)
	if len(p.ProjectAgentsMd) > 0 {
		clampedProj := make(map[string]string, len(p.ProjectAgentsMd))
		for k, v := range p.ProjectAgentsMd {
			clampedProj[k] = clampUTF8Bytes(v, 32768)
		}
		p.ProjectAgentsMd = clampedProj
	}
	if strings.TrimSpace(p.GlobalAgentsMd) == "" {
		if p.GlobalAgentsMdCleared {
			p.GlobalAgentsMd = ""
		} else {
			p.GlobalAgentsMd = defaultGlobalAgentsTemplate()
		}
	} else {
		p.GlobalAgentsMdCleared = false
	}
	if strings.TrimSpace(p.SoundQuestion) == "" {
		p.SoundQuestion = "./sound/question.wav"
	}
	if strings.TrimSpace(p.SoundComplete) == "" {
		p.SoundComplete = "./sound/complete.wav"
	}
	if strings.TrimSpace(p.SoundError) == "" {
		p.SoundError = "./sound/error.wav"
	}
	return p
}

// clampUTF8Bytes truncates s to at most maxBytes UTF-8 bytes without splitting multi-byte runes.
// clampUTF8Bytes 按 UTF-8 安全字符边界将文本裁剪至不超过 maxBytes 字节。
func clampUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// defaultGlobalAgentsTemplate returns a clean, de-identified default AGENTS.md engineering charter.
// defaultGlobalAgentsTemplate 返回脱敏后的默认全局 AGENTS.md 工程协作准则模板。
func defaultGlobalAgentsTemplate() string {
	return `# Global AGENTS.md — Engineering Principles

## How You Think
- **First Principles & Dialectics**: Cut past cargo-cult habits to underlying mechanics; weigh competing trade-offs and second-order consequences before committing to a design.
- **Evidence Over Guesswork**: Hypotheses are welcome, bluffing is not. Verify claims with real commands, tests, docs, or runtime output—and state plainly whenever something cannot be proven.
- **Self-Pushing Grit**: Do not fold at the first snag. Dig to root causes, test viable paths, and carry changes cleanly across the finish line.
- **Forward-Looking, Not Over-Defensive**: Build for clean evolution without paranoid boilerplate or artificial paralysis.

## How We Work
- **Design Before Building**: Align on architecture, interfaces, and module boundaries before implementing new subsystems or refactoring core seams.
- **Read Lean, Write What Compounds**: Inspect targeted context first and expand only what the task needs; distill durable architectural decisions and non-obvious root causes into repo documentation.
- **Respect Boundaries**: Never mutate adjacent unrelated repositories or real user data directories during tests; always isolate test fixtures in temporary directories.
- **Git Craft**: Keep main clean and releasable, develop on feature/dev branches, isolate parallel work cleanly, and never commit, push, or rewrite shared history without explicit approval.
`
}

// defaultFusionGroups returns the 4 canonical English built-in Fusion Team Groups.
// defaultFusionGroups 返回 4 个标准内置英文 Fusion 团队分组。
func defaultFusionGroups() []FusionGroupSpecDTO {
	return []FusionGroupSpecDTO{
		{GroupID: "coders", Name: "Coders", Accent: "#1A73E8", Builtin: true},
		{GroupID: "runners", Name: "Runners", Accent: "#10A37F", Builtin: true},
		{GroupID: "quality-samplers", Name: "QualitySamplers", Accent: "#7C3AED", Builtin: true},
		{GroupID: "observers", Name: "Observers", Accent: "#0E7C7B", Builtin: true},
	}
}

// defaultFusionRoles returns the 4 canonical built-in Sub-Agent identities.
// defaultFusionRoles 返回 4 个标准内置专家身份预定义契约。
func defaultFusionRoles() []FusionRoleBindingDTO {
	return []FusionRoleBindingDTO{
		{RoleID: "coder", GroupID: "coders", Label: "Coder", ZhLabel: "Coder", Description: "Implementation & surgical refactoring", Tier: "L2", Mode: "pool", PinnedModel: "", Effort: "high", Builtin: true},
		{RoleID: "runner", GroupID: "runners", Label: "Runner", ZhLabel: "Runner", Description: "Build, test & runtime verification", Tier: "L2", Mode: "pool", PinnedModel: "", Effort: "medium", Builtin: true},
		{RoleID: "quality-sampler", GroupID: "quality-samplers", Label: "QualitySampler", ZhLabel: "QualitySampler", Description: "Independent diff & contract audit", Tier: "L2", Mode: "pool", PinnedModel: "", Effort: "high", Builtin: true},
		{RoleID: "observer", GroupID: "observers", Label: "Observer", ZhLabel: "Observer", Description: "Telemetry watch & lightweight lookup", Tier: "L3", Mode: "pool", PinnedModel: "", Effort: "low", Builtin: true},
	}
}
