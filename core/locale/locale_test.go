/*
    WITTYCODE APPLICATION

	Consolidated unit tests for package core/locale

    File    : core/locale/locale_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 09:30
	Note	: Verifies Surface index enum (0=CLI, 1=Desktop), catalog parity gate, router dispatch, fallback, and Error rendering.
*/

package locale

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
	"testing/fstest"
)

// region Surface Enum & Embedded Catalog Parity ----------------------------

// TestSurfaceIndexContract verifies that SurfaceCLI is 0, SurfaceDesktop is 1, and out-of-range values fail validation.
// TestSurfaceIndexContract 验证 SurfaceCLI=0、SurfaceDesktop=1 枚举约定及越界值校验。
func TestSurfaceIndexContract(t *testing.T) {
	if SurfaceCLI != 0 {
		t.Fatalf("SurfaceCLI = %d, want 0", SurfaceCLI)
	}
	if SurfaceDesktop != 1 {
		t.Fatalf("SurfaceDesktop = %d, want 1", SurfaceDesktop)
	}

	cases := []struct {
		name    string
		surface Surface
		wantDir string
		wantErr bool
	}{
		{name: "cli", surface: SurfaceCLI, wantDir: "cli"},
		{name: "desktop", surface: SurfaceDesktop, wantDir: "desktop"},
		{name: "out_of_range", surface: Surface(99), wantDir: "", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := SurfaceValidate(tc.surface)
			if tc.wantErr {
				if !errors.Is(err, ErrUnknownSurface) {
					t.Fatalf("SurfaceValidate(%d) = %v, want ErrUnknownSurface", tc.surface, err)
				}
				if tc.surface.String() != "unknown" {
					t.Fatalf("Surface(%d).String() = %q, want unknown", tc.surface, tc.surface.String())
				}
				return
			}
			if err != nil {
				t.Fatalf("SurfaceValidate(%d) unexpected err: %v", tc.surface, err)
			}
			dir, err := SurfaceDir(tc.surface)
			if err != nil || dir != tc.wantDir {
				t.Fatalf("SurfaceDir(%d) = (%q, %v), want (%q, nil)", tc.surface, dir, err, tc.wantDir)
			}
			if tc.surface.String() != tc.wantDir {
				t.Fatalf("Surface(%d).String() = %q, want %q", tc.surface, tc.surface.String(), tc.wantDir)
			}
		})
	}
}

// TestEmbeddedCatalogsParity ensures every shipped surface catalog loads cleanly and matches en-US.md keys and placeholders.
// TestEmbeddedCatalogsParity 确保所有内置输出端词表均可加载，且与 en-US.md 的键集合和占位符集合完全一致。
func TestEmbeddedCatalogsParity(t *testing.T) {
	router, err := NewRouter(BaseLanguage)
	if err != nil {
		t.Fatalf("NewRouter failed: %v", err)
	}
	if router.Language() != BaseLanguage {
		t.Fatalf("default router language = %q, want %q", router.Language(), BaseLanguage)
	}

	for _, surface := range []Surface{SurfaceCLI, SurfaceDesktop} {
		langs := router.Languages(surface)
		if len(langs) < 2 {
			t.Fatalf("surface %s languages = %v, want at least en-US and zh-CN", surface, langs)
		}
		base := router.Catalog(surface, BaseLanguage)
		if len(base) == 0 {
			t.Fatalf("surface %s base catalog is empty", surface)
		}
		for _, lang := range langs {
			cat := router.Catalog(surface, lang)
			if len(cat) != len(base) {
				t.Fatalf("surface %s lang %s key count = %d, want %d", surface, lang, len(cat), len(base))
			}
			for key, baseVal := range base {
				val, ok := cat[key]
				if !ok {
					t.Fatalf("surface %s lang %s missing key %q", surface, lang, key)
				}
				if !maps.Equal(CatalogArguments(val), CatalogArguments(baseVal)) {
					t.Fatalf("surface %s lang %s key %q args mismatch", surface, lang, key)
				}
			}
		}
	}
}

//endregion -----------------------------------------------------------------
// region Router Dispatch, Fallback & Error Rendering -----------------------

// TestRouterDispatchAndFallback verifies Surface routing, placeholder substitution, language fallback, and Locale handles.
// TestRouterDispatchAndFallback 验证按端索引路由、占位符替换、语言回退规则及 Locale 绑定句柄。
func TestRouterDispatchAndFallback(t *testing.T) {
	router := MustNewRouter("zh-CN")

	// SurfaceDesktop (1) lookups in zh-CN and en-US.
	if got := router.Text(SurfaceDesktop, "provider.antigravity.invalid_config"); got != "Antigravity 配置参数格式无效。" {
		t.Fatalf("desktop zh-CN text = %q", got)
	}
	if got := router.TextIn(SurfaceDesktop, "en-US", "provider.antigravity.invalid_config"); got != "Invalid Antigravity configuration parameters." {
		t.Fatalf("desktop en-US text = %q", got)
	}
	if got := router.Text(SurfaceDesktop, "provider.test.connected", NewIntArg("ms", 42)); got != "连接成功 · 42 ms" {
		t.Fatalf("desktop interpolated zh-CN = %q", got)
	}
	if got := router.TextIn(SurfaceDesktop, "en", "provider.test.connected", NewIntArg("ms", 42)); got != "Connected · 42 ms" {
		t.Fatalf("desktop family fallback en = %q", got)
	}
	if got := router.TextIn(SurfaceDesktop, "zh-TW", "bridge.too_many_calls"); got != "后台请求过多。" {
		t.Fatalf("desktop family fallback zh-TW = %q", got)
	}
	if got := router.TextIn(SurfaceDesktop, "fr-FR", "bridge.too_many_calls"); got != "Too many background requests." {
		t.Fatalf("desktop unknown lang fallback = %q", got)
	}

	// SurfaceCLI (0) isolated from SurfaceDesktop (1).
	cliLoc, err := router.Surface(SurfaceCLI)
	if err != nil {
		t.Fatalf("router.Surface(SurfaceCLI) err: %v", err)
	}
	if cliLoc.Index != SurfaceCLI {
		t.Fatalf("cliLoc.Index = %d, want %d", cliLoc.Index, SurfaceCLI)
	}
	if got := cliLoc.Text("cli.args.unsupported_module", NewArg("target", "foo.bar")); got != "不支持的 -m 目标：foo.bar" {
		t.Fatalf("cli zh-CN text = %q", got)
	}
	// Key belonging to desktop does not leak into CLI surface; falls back to key itself.
	if got := cliLoc.Text("bridge.too_many_calls"); got != "bridge.too_many_calls" {
		t.Fatalf("cross-surface lookup = %q, want raw key", got)
	}
	// Missing argument leaves placeholder visible for easy debugging.
	if got := cliLoc.TextIn("en-US", "cli.args.unsupported_module"); got != "Unsupported -m target: {target}" {
		t.Fatalf("missing arg text = %q", got)
	}

	// Dynamic language switching via SetLanguage.
	if resolved := router.SetLanguage("en"); resolved != "en-US" {
		t.Fatalf("SetLanguage(en) = %q, want en-US", resolved)
	}
	if got := router.Text(SurfaceDesktop, "provider.config.missing_id"); got != "Missing Provider ID." {
		t.Fatalf("after SetLanguage(en) text = %q", got)
	}

	// CatalogJSON exports valid JSON for frontend hydration.
	rawJSON, err := router.CatalogJSON(SurfaceDesktop, "zh-CN")
	if err != nil {
		t.Fatalf("CatalogJSON err: %v", err)
	}
	var decoded map[string]string
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatalf("unmarshal CatalogJSON: %v", err)
	}
	if decoded["antigravity.card.title"] != "Antigravity CLI（ACP）" {
		t.Fatalf("CatalogJSON title = %q", decoded["antigravity.card.title"])
	}
}

// TestStructuredErrorAndWrapping verifies stable English Error() diagnostics alongside active-language FormatError().
// TestStructuredErrorAndWrapping 验证 Error() 始终输出稳定英文诊断文本，同时 FormatError() 按当前界面语言渲染。
func TestStructuredErrorAndWrapping(t *testing.T) {
	router := MustNewRouter("zh-CN")
	rootCause := errors.New("cipher init failed")

	// Router-created error carries en-US diagnostic in Error() and renders zh-CN via FormatError().
	wrapped := router.WrapError(SurfaceDesktop, rootCause, "provider.save.seal_key_failed", NewArg("detail", rootCause.Error()))
	if !errors.Is(wrapped, rootCause) {
		t.Fatalf("errors.Is(wrapped, rootCause) = false, want true")
	}
	if got := wrapped.Error(); got != "Failed to encrypt API Key: cipher init failed" {
		t.Fatalf("wrapped.Error() = %q, want stable en-US diagnostic", got)
	}
	if got := router.FormatError(wrapped); got != "加密 API Key 失败：cipher init failed" {
		t.Fatalf("FormatError(wrapped) in zh-CN = %q", got)
	}
	if got := router.FormatErrorIn("en-US", wrapped); got != "Failed to encrypt API Key: cipher init failed" {
		t.Fatalf("FormatErrorIn(en-US, wrapped) = %q", got)
	}

	// Standalone NewError without router reference still localizes through Router.FormatError().
	standalone := NewError(SurfaceDesktop, "provider.env.not_set", NewArg("name", "GEMINI_API_KEY"))
	if got := standalone.Error(); got != "provider.env.not_set" {
		t.Fatalf("standalone.Error() = %q, want raw key", got)
	}
	if got := router.FormatError(standalone); got != "环境变量 GEMINI_API_KEY 没有设置。" {
		t.Fatalf("FormatError(standalone) = %q", got)
	}

	// Non-locale errors pass through unchanged.
	plain := errors.New("raw error")
	if got := router.FormatError(plain); got != "raw error" {
		t.Fatalf("FormatError(plain) = %q, want raw error", got)
	}
}

//endregion -----------------------------------------------------------------
// region Parser & Custom FS Validation Gate --------------------------------

// TestReadCatalogValidation verifies strict Markdown catalog syntax checks and JSON escape support.
// TestReadCatalogValidation 验证 Markdown 词表严格语法拦截与合法 JSON 转义解析。
func TestReadCatalogValidation(t *testing.T) {
	badCases := []struct {
		name string
		body string
	}{
		{name: "duplicate_key", body: "a.b: \"one\"\na.b: \"two\""},
		{name: "uppercase_key", body: "A.b: \"upper\""},
		{name: "unquoted_value", body: "a.b: unquoted"},
		{name: "empty_string", body: "a.b: \"   \""},
		{name: "stray_brace", body: "a.b: \"broken {brace\""},
		{name: "invalid_arg_name", body: "a.b: \"{Bad} argument\""},
		{name: "non_string_json", body: "a.b: 7"},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadCatalog("# header\n\n" + tc.body + "\n")
			if !errors.Is(err, ErrInvalidCatalog) {
				t.Fatalf("ReadCatalog(%s) err = %v, want ErrInvalidCatalog", tc.name, err)
			}
		})
	}

	parsed, err := ReadCatalog("# comment\n\nx.y: \"line\\nnext \\\"q\\\" {name}\"\n")
	if err != nil {
		t.Fatalf("ReadCatalog valid escapes err: %v", err)
	}
	want := "line\nnext \"q\" {name}"
	if parsed["x.y"] != want {
		t.Fatalf("parsed[x.y] = %q, want %q", parsed["x.y"], want)
	}
}

// TestRouterFromFSParityAndExtensibility verifies mismatch rejection and zero-code language additions.
// TestRouterFromFSParityAndExtensibility 验证词表错配拦截，以及新增语言仅需增加 .md 文件零代码改动。
func TestRouterFromFSParityAndExtensibility(t *testing.T) {
	// 1. Missing base catalog is rejected.
	missingBase := fstest.MapFS{
		"cli/zh-CN.md":     {Data: []byte("a.b: \"你好\"")},
		"desktop/en-US.md": {Data: []byte("x.y: \"Hi\"")},
	}
	if _, err := NewRouterFromFS(missingBase, "en-US"); !errors.Is(err, ErrMissingBaseCatalog) {
		t.Fatalf("missing base err = %v, want ErrMissingBaseCatalog", err)
	}

	// 2. Key mismatch is rejected.
	keyMismatch := fstest.MapFS{
		"cli/en-US.md":     {Data: []byte("a.b: \"Hi {name}\"\nc.d: \"Bye\"")},
		"cli/zh-CN.md":     {Data: []byte("a.b: \"你好 {name}\"")},
		"desktop/en-US.md": {Data: []byte("x.y: \"Hi\"")},
	}
	if _, err := NewRouterFromFS(keyMismatch, "zh-CN"); !errors.Is(err, ErrCatalogMismatch) {
		t.Fatalf("key mismatch err = %v, want ErrCatalogMismatch", err)
	}

	// 3. Placeholder mismatch is rejected.
	argMismatch := fstest.MapFS{
		"cli/en-US.md":     {Data: []byte("a.b: \"Hi {name}\"")},
		"cli/zh-CN.md":     {Data: []byte("a.b: \"你好 {user}\"")},
		"desktop/en-US.md": {Data: []byte("x.y: \"Hi\"")},
	}
	if _, err := NewRouterFromFS(argMismatch, "zh-CN"); !errors.Is(err, ErrCatalogMismatch) {
		t.Fatalf("arg mismatch err = %v, want ErrCatalogMismatch", err)
	}

	// 4. Adding a new language file (ja-JP.md) works with zero code changes and allows reordered args.
	extensible := fstest.MapFS{
		"cli/en-US.md":     {Data: []byte("greet: \"{a} then {b}\"")},
		"cli/ja-JP.md":     {Data: []byte("greet: \"{b} の前に {a}\"")},
		"desktop/en-US.md": {Data: []byte("ok: \"OK\"")},
		"desktop/ja-JP.md": {Data: []byte("ok: \"完了\"")},
	}
	r, err := NewRouterFromFS(extensible, "ja-JP")
	if err != nil {
		t.Fatalf("extensible fs err: %v", err)
	}
	if got := r.Text(SurfaceCLI, "greet", NewArg("a", "1"), NewArg("b", "2")); got != "2 の前に 1" {
		t.Fatalf("reordered ja-JP = %q", got)
	}
	if got := r.Text(SurfaceDesktop, "ok"); !strings.Contains(got, "完了") {
		t.Fatalf("desktop ja-JP = %q", got)
	}
}

// TestMountSurfaceFS verifies replacing a surface slot dynamically from an external frontend catalog FS.
// TestMountSurfaceFS 验证通过外部前端文件系统（如 desktop/ui/locale）动态挂载并覆盖指定输出端词表及错配拦截。
func TestMountSurfaceFS(t *testing.T) {
	r := MustNewRouter("zh-CN")

	badFS := fstest.MapFS{
		"ui/locale/en-US.md": {Data: []byte("app.name: \"WittyWorkGo\"\nchat.send: \"Send\"")},
		"ui/locale/zh-CN.md": {Data: []byte("app.name: \"WittyWorkGo\"")},
	}
	if err := r.MountSurfaceFS(SurfaceDesktop, badFS, "ui/locale"); !errors.Is(err, ErrCatalogMismatch) {
		t.Fatalf("MountSurfaceFS mismatch err = %v, want ErrCatalogMismatch", err)
	}

	goodFS := fstest.MapFS{
		"ui/locale/en-US.md": {Data: []byte("app.name: \"WittyWorkGo\"\nchat.send: \"Send {n}\"")},
		"ui/locale/zh-CN.md": {Data: []byte("app.name: \"WittyWorkGo\"\nchat.send: \"发送 {n}\"")},
	}
	if err := r.MountSurfaceFS(SurfaceDesktop, goodFS, "ui/locale"); err != nil {
		t.Fatalf("MountSurfaceFS valid err: %v", err)
	}
	if got := r.Text(SurfaceDesktop, "chat.send", NewIntArg("n", 3)); got != "发送 3" {
		t.Fatalf("mounted zh-CN lookup = %q, want 发送 3", got)
	}
	// Legacy temp fallback key must no longer be present once external desktop surface is mounted.
	if got := r.Text(SurfaceDesktop, "antigravity.card.title"); got != "antigravity.card.title" {
		t.Fatalf("expected legacy seed replaced after MountSurfaceFS, got %q", got)
	}
}

//endregion -----------------------------------------------------------------
