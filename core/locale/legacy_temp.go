/*
    WITTYCODE APPLICATION

	Frozen Phase 1 fallback catalog seed retained solely for package temp until Phase 7 deletion

    File    : core/locale/legacy_temp.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/21 - 22:45
	Note	: Canonical Wails desktop catalogs live in desktop/ui/locale/*.md and are mounted via Router.MountSurfaceFS. Delete this file alongside package temp in Phase 7.
*/

package locale

// legacyTempDesktopEN provides the frozen Phase 1 English fallback entries expected by package temp before MountSurfaceFS runs.
// legacyTempDesktopEN 提供冻结的 Phase 1 package temp 在未挂载前端词表时所需的最小英文回退桩（Phase 7 随 temp 一并删除）。
const legacyTempDesktopEN = `
meta.language_name: "English (en-US)"
bridge.too_many_calls: "Too many background requests."
settings.interface.title: "Interface"
settings.interface.language.label: "Language"
settings.interface.language.hint: "Display language for menus, labels, and system messages."
settings.interface.theme.label: "Color Scheme"
settings.interface.theme.hint: "Choose Light, Dark, or follow your operating system."
settings.interface.theme.system: "System"
settings.interface.theme.light: "Light"
settings.interface.theme.dark: "Dark"
settings.interface.font_family.label: "Interface Font"
settings.interface.font_family.hint: "Font family used for general UI text and conversation body."
settings.interface.mono_font.label: "Code Font"
settings.interface.mono_font.hint: "Monospace font family used for code blocks and terminal output."
settings.interface.font_size.label: "Font Size"
settings.interface.font_size.hint: "Base text size for messages and interface controls."
settings.interface.zoom.label: "Zoom"
settings.interface.zoom.hint: "Overall interface magnification scale."
settings.interface.font_default: "Default (Inter / System)"
settings.interface.font_system_ui: "System UI"
settings.interface.font_yahei: "Microsoft YaHei UI"
settings.interface.font_serif: "Serif"
settings.interface.mono_default: "Default (JetBrains Mono)"
settings.interface.mono_cascadia: "Cascadia Mono / Consolas"
settings.interface.mono_system: "System Monospace"
settings.interface.reset: "Reset to Defaults"
settings.interface.reset_done: "Interface settings restored to defaults."
settings.interface.saved: "Interface settings saved ({language})."
settings.interface.save_failed: "Failed to save interface settings: {detail}"
settings.interface.invalid_payload: "Invalid interface settings parameters."
settings.interface.preview.label: "Localization Engine (core/locale)"
settings.interface.preview.hint: "Active surface: Desktop (index 1) · Language: {language} · Keys loaded: {count}"
settings.interface.preview.sample: "Live sample: {sample}"
provider.chatgpt.missing_client_id: "Missing clientId."
provider.config.invalid_format: "Invalid configuration format."
provider.config.missing_id: "Missing Provider ID."
provider.antigravity.invalid_config: "Invalid Antigravity configuration parameters."
provider.model.invalid_efforts_query: "Invalid model reasoning effort query parameters."
provider.test.bedrock_save_first: "Save your Bedrock configuration first, then send a message to test (AWS credentials and region will be verified automatically)."
provider.test.connected: "Connected · {ms} ms"
provider.save.missing_base_url: "Please enter a Base URL."
provider.save.missing_models: "Please add at least one model."
provider.save.seal_key_failed: "Failed to encrypt API Key: {detail}"
provider.save.missing_api_key: "Please enter an API Key first."
provider.save.invalid_extra_args: "extraArgs must be a valid JSON object."
provider.save.invalid_reasoning_args: "reasoningArgs must be a valid JSON object."
provider.env.missing_name: "Please enter an environment variable name (e.g., GEMINI_API_KEY)."
provider.env.not_set: "Environment variable {name} is not set."
provider.grok.subscription_name: "Grok Plan"
provider.grok.auth_denied: "Grok sign-in was not authorized."
provider.grok.device_auth_failed: "Unable to complete Grok device authorization (HTTP {status})."
antigravity.card.title: "Antigravity CLI (ACP)"
antigravity.status.checking: "Checking…"
antigravity.status.found: "Detected agy · Connected via standard ACP (agy acp)"
antigravity.status.invalid_path: "Saved path unavailable · Clear to restore auto-detection or fix the path"
antigravity.status.missing: "agy CLI not found · Other models remain unaffected"
antigravity.action.recheck: "Recheck"
antigravity.note.intro_before_cmd: "Uses the local Antigravity CLI via standard ACP ("
antigravity.note.intro_after_cmd: "), with Go "
antigravity.note.intro_after_pkg: " translating stream events statelessly. If not signed in, run "
antigravity.note.intro_after_login: " in a terminal first; WittyWorkGo never reads or copies its tokens."
antigravity.toggle.label: "Enable Antigravity in model menu"
antigravity.toggle.hint: "Disabling only hides it and will not interrupt open sessions."
antigravity.toggle.aria_label: "Enable Antigravity CLI"
antigravity.path.placeholder: "Auto-detect agy (leave blank to auto-find, or paste full executable path)"
antigravity.action.save_path: "Save Path"
antigravity.meta.models: " · {count} models: {names}"
antigravity.meta.list_separator: ", "
antigravity.note.footer: "Antigravity sessions run via the external ACP CLI. If the standalone CLI is not installed yet, install it and click \"Recheck\" or enter its path."
antigravity.notice.found_refreshed: "Antigravity CLI detected and model list refreshed."
antigravity.notice.not_found: "agy CLI not detected. Please confirm installation or specify a path manually."
antigravity.notice.check_failed: "Detection failed: {detail}"
antigravity.notice.disabled: "Antigravity models disabled; open sessions are not interrupted."
antigravity.notice.enabled_refreshing: "Antigravity CLI enabled; refreshing model menu."
antigravity.notice.enabled_missing: "Enabled, but agy CLI has not been detected yet."
antigravity.notice.path_saved_found: "Path saved and Antigravity CLI detected."
antigravity.notice.path_saved_missing: "Path saved, but no executable was found at that location."
antigravity.notice.auto_detect_restored: "Auto-detection restored."
antigravity.notice.save_failed: "Save failed: {detail}"
`

// legacyTempDesktopZH provides the frozen Phase 1 Chinese fallback entries expected by package temp before MountSurfaceFS runs.
// legacyTempDesktopZH 提供冻结的 Phase 1 package temp 在未挂载前端词表时所需的最小中文回退桩（Phase 7 随 temp 一并删除）。
const legacyTempDesktopZH = `
meta.language_name: "简体中文 (zh-CN)"
bridge.too_many_calls: "后台请求过多。"
settings.interface.title: "界面"
settings.interface.language.label: "语言"
settings.interface.language.hint: "控制菜单、界面文案与系统提示的显示语言。"
settings.interface.theme.label: "明暗配色"
settings.interface.theme.hint: "选择浅色、深色或跟随操作系统自动切换。"
settings.interface.theme.system: "跟随系统"
settings.interface.theme.light: "浅色"
settings.interface.theme.dark: "深色"
settings.interface.font_family.label: "界面字体"
settings.interface.font_family.hint: "用于常规界面文本与对话正文的字体族。"
settings.interface.mono_font.label: "代码字体"
settings.interface.mono_font.hint: "用于代码块与终端输出的等宽字体族。"
settings.interface.font_size.label: "字号"
settings.interface.font_size.hint: "调整对话正文与界面控件的基础字号。"
settings.interface.zoom.label: "界面缩放"
settings.interface.zoom.hint: "控制整体界面的放大与缩小比例。"
settings.interface.font_default: "默认（Inter / 系统字体）"
settings.interface.font_system_ui: "系统默认无衬线"
settings.interface.font_yahei: "微软雅黑"
settings.interface.font_serif: "衬线字体"
settings.interface.mono_default: "默认（JetBrains Mono）"
settings.interface.mono_cascadia: "Cascadia Mono / Consolas"
settings.interface.mono_system: "系统等宽字体"
settings.interface.reset: "恢复默认"
settings.interface.reset_done: "已恢复默认界面设置。"
settings.interface.saved: "界面设置已保存（{language}）。"
settings.interface.save_failed: "保存界面设置失败：{detail}"
settings.interface.invalid_payload: "界面设置参数格式无效。"
settings.interface.preview.label: "多语言引擎实时验证（core/locale）"
settings.interface.preview.hint: "当前输出端：Desktop（索引 1）· 激活语言：{language} · 已加载词条：{count} 条"
settings.interface.preview.sample: "实时翻译示例：{sample}"
provider.chatgpt.missing_client_id: "缺少 clientId。"
provider.config.invalid_format: "配置格式不正确。"
provider.config.missing_id: "缺少 Provider ID。"
provider.antigravity.invalid_config: "Antigravity 配置参数格式无效。"
provider.model.invalid_efforts_query: "模型思考档位查询参数无效。"
provider.test.bedrock_save_first: "Bedrock 请先保存后直接发送一条消息测试（会自动验证 AWS 凭据与区域）。"
provider.test.connected: "连接成功 · {ms} ms"
provider.save.missing_base_url: "请填写 Base URL。"
provider.save.missing_models: "至少添加一个模型。"
provider.save.seal_key_failed: "加密 API Key 失败：{detail}"
provider.save.missing_api_key: "请先输入 API Key。"
provider.save.invalid_extra_args: "extraArgs 必须是合法 JSON 对象。"
provider.save.invalid_reasoning_args: "reasoningArgs 必须是合法 JSON 对象。"
provider.env.missing_name: "请填写环境变量名（如 GEMINI_API_KEY）。"
provider.env.not_set: "环境变量 {name} 没有设置。"
provider.grok.subscription_name: "Grok 订阅"
provider.grok.auth_denied: "Grok 登录未授权。"
provider.grok.device_auth_failed: "无法完成 Grok 设备授权（HTTP {status}）。"
antigravity.card.title: "Antigravity CLI（ACP）"
antigravity.status.checking: "正在检测…"
antigravity.status.found: "已检测到 agy · 通过标准 ACP（agy acp）连接"
antigravity.status.invalid_path: "已保存的路径不可用 · 请清空恢复自动检测或修正路径"
antigravity.status.missing: "没有找到 agy 命令行 · 不影响其他模型使用"
antigravity.action.recheck: "重新检测"
antigravity.note.intro_before_cmd: "使用本机 Antigravity CLI，通过标准 ACP（"
antigravity.note.intro_after_cmd: "）连接，由 Go "
antigravity.note.intro_after_pkg: " 无状态翻译流式事件。未登录时可先在终端运行 "
antigravity.note.intro_after_login: " 完成登录；WittyWorkGo 不读取或复制其令牌。"
antigravity.toggle.label: "在模型菜单中启用 Antigravity"
antigravity.toggle.hint: "关掉后只是隐藏，不会影响已打开的会话。"
antigravity.toggle.aria_label: "启用 Antigravity CLI"
antigravity.path.placeholder: "自动检测 agy（留空自动查找，或粘贴 agy 可执行文件完整路径）"
antigravity.action.save_path: "保存路径"
antigravity.meta.models: " · {count} 个模型：{names}"
antigravity.meta.list_separator: "、"
antigravity.note.footer: "Antigravity 会话由外部 ACP CLI 执行。如尚未安装独立 CLI，安装后点击右上角「重新检测」或填写路径即可。"
antigravity.notice.found_refreshed: "已检测到 Antigravity CLI，模型列表已刷新。"
antigravity.notice.not_found: "未检测到 agy 命令行，请确认已安装或手动指定路径。"
antigravity.notice.check_failed: "检测失败：{detail}"
antigravity.notice.disabled: "已停用 Antigravity 模型；已打开的会话不被中断。"
antigravity.notice.enabled_refreshing: "已启用 Antigravity CLI，正在刷新模型菜单。"
antigravity.notice.enabled_missing: "已开启开关，但尚未检测到 agy 命令行。"
antigravity.notice.path_saved_found: "路径已保存，已检测到 Antigravity CLI。"
antigravity.notice.path_saved_missing: "路径已保存，但该位置找不到可执行文件。"
antigravity.notice.auto_detect_restored: "已恢复自动检测。"
antigravity.notice.save_failed: "保存失败：{detail}"
`

// loadLegacyTempDesktopCatalogs parses the minimal Phase 1 fallback tables for frozen package temp.
// loadLegacyTempDesktopCatalogs 解析冻结 package temp 所需的最小回退词表，原生桌面端启动时会通过 MountSurfaceFS 覆盖。
func loadLegacyTempDesktopCatalogs() (surfaceCatalogs, error) {
	en, err := ReadCatalog(legacyTempDesktopEN)
	if err != nil {
		return surfaceCatalogs{}, err
	}
	zh, err := ReadCatalog(legacyTempDesktopZH)
	if err != nil {
		return surfaceCatalogs{}, err
	}
	if err := validateCatalogParity("zh-CN", en, zh); err != nil {
		return surfaceCatalogs{}, err
	}
	return surfaceCatalogs{
		tables: map[string]map[string]string{
			BaseLanguage: en,
			"zh-CN":      zh,
		},
		languages: []string{BaseLanguage, "zh-CN"},
	}, nil
}
