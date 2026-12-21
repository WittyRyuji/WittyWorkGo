/*
    WITTYCODE APPLICATION

	Lightweight multi-surface localization router and Markdown catalog loader

    File    : core/locale/router.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/21 - 22:45
	Note	: Embeds CLI catalogs (cli/*.md), supports external surface mounting (desktop/ui/locale/*.md via MountSurfaceFS), and dispatches lookups by Surface index.
*/

package locale

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// region Embedded Catalogs & Patterns --------------------------------------

// embeddedCatalogs embeds the built-in CLI Markdown catalogs; Desktop catalogs live in desktop/ui/locale/*.md and mount via MountSurfaceFS.
// embeddedCatalogs 在编译期仅内嵌 CLI 端 Markdown 词表；桌面端词表归属前端 desktop/ui/locale/*.md 并通过 MountSurfaceFS 挂载。
//
//go:embed cli/*.md
var embeddedCatalogs embed.FS

var (
	// entryPattern validates a single catalog line of the form `dot.separated_key: "JSON string"`.
	// entryPattern 校验单行词表条目格式 `dot.separated_key: "JSON 字符串"`。
	entryPattern = regexp.MustCompile(`^([a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)*): (.+)$`)

	// argPattern matches named placeholders of the form `{arg_name}` inside catalog templates.
	// argPattern 匹配词表模板中形如 `{arg_name}` 的命名占位符。
	argPattern = regexp.MustCompile(`\{([a-z][a-z0-9_]*)}`)
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// surfaceCatalogs stores validated language catalogs for one Surface slot inside Router.
// surfaceCatalogs 保存 Router 中单个输出端槽位已校验的各语言词表。
type surfaceCatalogs struct {
	tables    map[string]map[string]string
	languages []string
}

// Router dispatches localized text, error rendering, and catalog exports by Surface index.
// Router 按输出端索引枚举（0=CLI、1=Desktop 等）分发词表查询、错误渲染与前端词表导出。
type Router struct {
	mu       sync.RWMutex
	language string
	surfaces [surfaceCount]surfaceCatalogs
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// NewRouter loads embedded CLI catalogs (plus minimal frozen Phase 1 temp seed until MountSurfaceFS mounts desktop/ui/locale) and sets the active language.
// NewRouter 加载内嵌 CLI 词表（以及供冻结 package temp 兜底的最小桩，桌面端通过 MountSurfaceFS 挂载前端词表覆盖）并初始化激活语言。
func NewRouter(defaultLang string) (*Router, error) {
	cliCat, err := loadSurfaceCatalogs(embeddedCatalogs, "cli")
	if err != nil {
		return nil, fmt.Errorf("surface cli: %w", err)
	}
	deskCat, err := loadLegacyTempDesktopCatalogs()
	if err != nil {
		return nil, fmt.Errorf("surface desktop seed: %w", err)
	}
	r := &Router{language: BaseLanguage}
	r.surfaces[SurfaceCLI] = cliCat
	r.surfaces[SurfaceDesktop] = deskCat
	r.SetLanguage(defaultLang)
	return r, nil
}

// NewRouterFromFS loads and validates surface catalogs from an arbitrary fs.FS for isolated testing or extensions.
// NewRouterFromFS 从指定 fs.FS 加载并校验各输出端词表，便于单测隔离或外部扩展。
func NewRouterFromFS(fsys fs.FS, defaultLang string) (*Router, error) {
	if fsys == nil {
		return nil, fmt.Errorf("%w: catalog filesystem is nil", ErrInvalidCatalog)
	}

	r := &Router{language: BaseLanguage}
	for idx := range surfaceCount {
		surface := Surface(idx)
		dir, err := SurfaceDir(surface)
		if err != nil {
			return nil, err
		}
		sc, err := loadSurfaceCatalogs(fsys, dir)
		if err != nil {
			return nil, fmt.Errorf("surface %s: %w", dir, err)
		}
		r.surfaces[surface] = sc
	}

	r.SetLanguage(defaultLang)
	return r, nil
}

// MustNewRouter builds a Router from embedded catalogs and panics only if compiled catalogs are corrupt.
// MustNewRouter 从内嵌词表构建 Router，仅在编译期词表本身损坏时触发 panic。
func MustNewRouter(defaultLang string) *Router {
	r, err := NewRouter(defaultLang)
	if err != nil {
		panic(err)
	}
	return r
}

//endregion -----------------------------------------------------------------
// region Catalog Parsing & Validation --------------------------------------

// ReadCatalog parses one Markdown catalog where blank lines and '#' comments are ignored and entries are `key: "JSON"`.
// ReadCatalog 解析单个 Markdown 词表（忽略空行与 `#` 注释，每条必须为 `key: "JSON 字符串"` 且占位符合法）。
func ReadCatalog(text string) (map[string]string, error) {
	result := make(map[string]string)
	lines := strings.Split(text, "\n")

	for idx, rawLine := range lines {
		lineNum := idx + 1
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		match := entryPattern.FindStringSubmatch(line)
		if match == nil {
			return nil, fmt.Errorf("%w: invalid entry on line %d", ErrInvalidCatalog, lineNum)
		}
		key := match[1]
		if _, dup := result[key]; dup {
			return nil, fmt.Errorf("%w: duplicate key %q on line %d", ErrInvalidCatalog, key, lineNum)
		}

		var value string
		if err := json.Unmarshal([]byte(match[2]), &value); err != nil {
			return nil, fmt.Errorf("%w: invalid JSON string on line %d: %v", ErrInvalidCatalog, lineNum, err)
		}
		if strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("%w: empty value for %q on line %d", ErrInvalidCatalog, key, lineNum)
		}
		stripped := argPattern.ReplaceAllString(value, "")
		if strings.ContainsAny(stripped, "{}") {
			return nil, fmt.Errorf("%w: stray or invalid placeholder brace for %q on line %d", ErrInvalidCatalog, key, lineNum)
		}

		result[key] = value
	}

	return result, nil
}

// CatalogArguments extracts the set of named placeholder identifiers from one template string.
// CatalogArguments 提取单个词表模板中全部 `{name}` 命名占位符集合。
func CatalogArguments(template string) map[string]struct{} {
	matches := argPattern.FindAllStringSubmatch(template, -1)
	args := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		args[m[1]] = struct{}{}
	}
	return args
}

// loadSurfaceCatalogs reads every <lang>.md inside dir and verifies exact key and placeholder parity with en-US.md.
// loadSurfaceCatalogs 读取指定端目录下的所有 <lang>.md，并强制校验与 en-US.md 的键集合和占位符集合完全一致。
func loadSurfaceCatalogs(fsys fs.FS, dir string) (surfaceCatalogs, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return surfaceCatalogs{}, fmt.Errorf("%w: read dir %s: %v", ErrInvalidCatalog, dir, err)
	}

	tables := make(map[string]map[string]string)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		lang := strings.TrimSuffix(entry.Name(), ".md")
		if err := LanguageValidate(lang); err != nil {
			return surfaceCatalogs{}, err
		}

		raw, err := fs.ReadFile(fsys, path.Join(dir, entry.Name()))
		if err != nil {
			return surfaceCatalogs{}, fmt.Errorf("%w: read %s: %v", ErrInvalidCatalog, entry.Name(), err)
		}
		parsed, err := ReadCatalog(string(raw))
		if err != nil {
			return surfaceCatalogs{}, fmt.Errorf("%s: %w", entry.Name(), err)
		}
		tables[lang] = parsed
	}

	base, ok := tables[BaseLanguage]
	if !ok {
		return surfaceCatalogs{}, fmt.Errorf("%w: %s/%s.md", ErrMissingBaseCatalog, dir, BaseLanguage)
	}

	languages := make([]string, 0, len(tables))
	for lang, table := range tables {
		languages = append(languages, lang)
		if err := validateCatalogParity(lang, base, table); err != nil {
			return surfaceCatalogs{}, err
		}
	}
	slices.Sort(languages)

	return surfaceCatalogs{
		tables:    tables,
		languages: languages,
	}, nil
}

// validateCatalogParity verifies that table defines the exact same keys and placeholder argument names as base.
// validateCatalogParity 校验目标语言词表与基准词表的键集合、每个键的占位符参数集合是否完全一致。
func validateCatalogParity(lang string, base, table map[string]string) error {
	if len(table) != len(base) {
		return fmt.Errorf("%w: %s key count (%d) differs from %s (%d)", ErrCatalogMismatch, lang, len(table), BaseLanguage, len(base))
	}
	for key, baseVal := range base {
		val, exists := table[key]
		if !exists {
			return fmt.Errorf("%w: %s missing key %q", ErrCatalogMismatch, lang, key)
		}
		baseArgs := CatalogArguments(baseVal)
		valArgs := CatalogArguments(val)
		if !maps.Equal(baseArgs, valArgs) {
			return fmt.Errorf("%w: %s arguments for %q differ from %s", ErrCatalogMismatch, lang, key, BaseLanguage)
		}
	}
	return nil
}

//endregion -----------------------------------------------------------------
// region Routing & Lookup Methods ------------------------------------------

// MountSurfaceFS loads, validates, and atomically mounts all <lang>.md catalogs from dir inside fsys onto surface.
// MountSurfaceFS 从指定文件系统 fsys 的 dir 目录加载并校验全部 <lang>.md 词表，原子挂载覆盖指定输出端槽位（如桌面端挂载 desktop/ui/locale）。
func (r *Router) MountSurfaceFS(surface Surface, fsys fs.FS, dir string) error {
	if err := SurfaceValidate(surface); err != nil {
		return err
	}
	if fsys == nil {
		return fmt.Errorf("%w: catalog filesystem is nil", ErrInvalidCatalog)
	}
	sc, err := loadSurfaceCatalogs(fsys, dir)
	if err != nil {
		return fmt.Errorf("surface %s: %w", surface, err)
	}
	r.mu.Lock()
	r.surfaces[surface] = sc
	r.language = r.resolveAcrossSurfacesLocked(r.language)
	r.mu.Unlock()
	return nil
}

// Language returns the Router's active language tag.
// Language 返回 Router 当前生效的语言标签。
func (r *Router) Language() string {
	r.mu.RLock()
	lang := r.language
	r.mu.RUnlock()
	return lang
}

// SetLanguage updates the Router's active language via exact, family, or base fallback resolution.
// SetLanguage 按精确匹配、语系匹配与基表兜底规则更新 Router 当前激活语言并返回最终生效标签。
func (r *Router) SetLanguage(wanted string) string {
	r.mu.Lock()
	resolved := r.resolveAcrossSurfacesLocked(wanted)
	r.language = resolved
	r.mu.Unlock()
	return resolved
}

// ResolveLanguage resolves wanted against the languages available on surface (exact -> family -> BaseLanguage).
// ResolveLanguage 在指定输出端支持的语言列表中解析目标语言（精确匹配 -> 语系匹配 -> 基准 en-US）。
func (r *Router) ResolveLanguage(surface Surface, wanted string) string {
	if err := SurfaceValidate(surface); err != nil {
		return BaseLanguage
	}
	r.mu.RLock()
	langs := r.surfaces[surface].languages
	r.mu.RUnlock()
	return resolveFromList(langs, wanted)
}

// Languages returns a sorted copy of available language tags for surface.
// Languages 返回指定输出端可用语言标签的有序拷贝。
func (r *Router) Languages(surface Surface) []string {
	if err := SurfaceValidate(surface); err != nil {
		return nil
	}
	r.mu.RLock()
	langs := r.surfaces[surface].languages
	out := make([]string, len(langs))
	copy(out, langs)
	r.mu.RUnlock()
	return out
}

// Surface returns a bound Locale handle for the given Surface index.
// Surface 返回绑定到指定输出端索引枚举的 Locale 句柄。
func (r *Router) Surface(surface Surface) (*Locale, error) {
	return NewLocale(r, surface)
}

// Text resolves key on surface using the Router's current active language.
// Text 使用 Router 当前激活语言按输出端索引路由并渲染词表文案。
func (r *Router) Text(surface Surface, key string, args ...Arg) string {
	return r.TextIn(surface, r.Language(), key, args...)
}

// TextIn resolves key on surface using an explicit language tag, falling back to BaseLanguage and then key.
// TextIn 使用显式语言标签按输出端索引路由并渲染词表文案，缺键时依次回退至基准语言与键名本身。
func (r *Router) TextIn(surface Surface, lang, key string, args ...Arg) string {
	if err := SurfaceValidate(surface); err != nil {
		return key
	}
	r.mu.RLock()
	sc := r.surfaces[surface]
	resolved := resolveFromList(sc.languages, lang)

	template, ok := sc.tables[resolved][key]
	if !ok {
		template, ok = sc.tables[BaseLanguage][key]
	}
	r.mu.RUnlock()
	if !ok {
		return key
	}
	return formatTemplate(template, args)
}

// Error creates a structured localizable Error on surface with a deterministic en-US diagnostic fallback.
// Error 在指定输出端构造结构化本地化错误，并预填稳定的 en-US 诊断文本供日志使用。
func (r *Router) Error(surface Surface, key string, args ...Arg) *Error {
	return &Error{
		Surface: surface,
		Key:     key,
		Args:    cloneArgs(args),
		diag:    r.TextIn(surface, BaseLanguage, key, args...),
	}
}

// WrapError creates a structured localizable Error wrapping cause on surface with an en-US diagnostic fallback.
// WrapError 在指定输出端构造包装底层原因错误的结构化本地化错误，并预填英文诊断文本。
func (r *Router) WrapError(surface Surface, cause error, key string, args ...Arg) *Error {
	return &Error{
		Surface: surface,
		Key:     key,
		Args:    cloneArgs(args),
		Cause:   cause,
		diag:    r.TextIn(surface, BaseLanguage, key, args...),
	}
}

// FormatError renders err in the Router's active language when err unwraps to *locale.Error.
// FormatError 在 err 属于 *locale.Error 时按 Router 当前语言渲染文案，否则返回 err.Error()。
func (r *Router) FormatError(err error) string {
	return r.FormatErrorIn(r.Language(), err)
}

// FormatErrorIn renders err in an explicit language when err unwraps to *locale.Error.
// FormatErrorIn 在 err 属于 *locale.Error 时按指定语言渲染文案，否则返回 err.Error()。
func (r *Router) FormatErrorIn(lang string, err error) string {
	if err == nil {
		return ""
	}
	var locErr *Error
	if errors.As(err, &locErr) {
		return r.TextIn(locErr.Surface, lang, locErr.Key, locErr.Args...)
	}
	return err.Error()
}

// Catalog returns a shallow copy of the resolved key-value map for surface in lang.
// Catalog 返回指定输出端在目标语言下的完整词表拷贝，用于前端注入或 Wails 桥接透传。
func (r *Router) Catalog(surface Surface, lang string) map[string]string {
	if err := SurfaceValidate(surface); err != nil {
		return map[string]string{}
	}
	r.mu.RLock()
	sc := r.surfaces[surface]
	resolved := resolveFromList(sc.languages, lang)
	src := sc.tables[resolved]
	out := make(map[string]string, len(src))
	maps.Copy(out, src)
	r.mu.RUnlock()
	return out
}

// CatalogJSON encodes the resolved catalog for surface and lang as a JSON object for frontend injection.
// CatalogJSON 将指定输出端与语言的词表编码为 JSON 对象字节切片，便于注入前端页面。
func (r *Router) CatalogJSON(surface Surface, lang string) ([]byte, error) {
	return json.Marshal(r.Catalog(surface, lang))
}

// resolveAcrossSurfacesLocked resolves a requested language tag against available catalogs (caller must hold r.mu).
// resolveAcrossSurfacesLocked 在持锁状态下根据已加载词表解析全局默认语言（优先桌面端语言集，再兜底 CLI 语言集）。
func (r *Router) resolveAcrossSurfacesLocked(wanted string) string {
	if strings.TrimSpace(wanted) == "" {
		return BaseLanguage
	}
	if len(r.surfaces[SurfaceDesktop].languages) > 0 {
		resolved := resolveFromList(r.surfaces[SurfaceDesktop].languages, wanted)
		if resolved != BaseLanguage || strings.EqualFold(strings.TrimSpace(wanted), BaseLanguage) || languageFamily(wanted) == "en" {
			return resolved
		}
	}
	return resolveFromList(r.surfaces[SurfaceCLI].languages, wanted)
}

// resolveFromList performs case-insensitive exact matching, then primary language family matching, else BaseLanguage.
// resolveFromList 依次按大小写不敏感精确匹配、主语系前缀匹配、基准语言兜底解析语言标签。
func resolveFromList(available []string, wanted string) string {
	trimmed := strings.TrimSpace(wanted)
	if trimmed == "" {
		return BaseLanguage
	}
	for _, candidate := range available {
		if strings.EqualFold(candidate, trimmed) {
			return candidate
		}
	}
	wantFamily := languageFamily(trimmed)
	for _, candidate := range available {
		if languageFamily(candidate) == wantFamily {
			return candidate
		}
	}
	return BaseLanguage
}

// formatTemplate replaces `{name}` placeholders using args while leaving unmatched placeholders intact.
// formatTemplate 按 args 替换模板中的 `{name}` 命名占位符，未传入的占位符保持原样以便排查。
func formatTemplate(template string, args []Arg) string {
	if len(args) == 0 || !strings.ContainsRune(template, '{') {
		return template
	}
	lookup := make(map[string]string, len(args))
	for _, a := range args {
		lookup[a.Name] = a.Value
	}
	return argPattern.ReplaceAllStringFunc(template, func(token string) string {
		name := token[1 : len(token)-1]
		if val, ok := lookup[name]; ok {
			return val
		}
		return token
	})
}

//endregion -----------------------------------------------------------------
