/*
    WITTYCODE APPLICATION

	Multi-surface localization contract, surface index enum, and structured localizable errors

    File    : core/locale/locale.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 09:30
	Note	: Layer 0 stdlib-only localization contract. Routes catalog lookups by Surface index (0=CLI, 1=Desktop, ...).
*/

package locale

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// region Constants & Sentinel Errors ---------------------------------------

const (
	// BaseLanguage is the canonical schema, startup default, and ultimate fallback language for every surface catalog.
	// BaseLanguage 是所有输出端词表的基准校验语言、软件默认启动语言与最终兜底语言。
	BaseLanguage = "en-US"
)

// Surface identifies a frontend or presentation surface index routed by Router.
// Surface 标识本地化路由器按索引分发的输出端枚举（0=CLI、1=Desktop 及后续扩展端）。
type Surface uint8

const (
	// SurfaceCLI is the command-line presentation surface (index 0).
	// SurfaceCLI 表示命令行端输出（索引 0）。
	SurfaceCLI Surface = 0

	// SurfaceDesktop is the desktop UI and RPC presentation surface (index 1).
	// SurfaceDesktop 表示桌面端界面与 RPC 输出（索引 1）。
	SurfaceDesktop Surface = 1

	// surfaceCount is the total number of registered surfaces sized into Router's O(1) lookup table.
	// surfaceCount 是已注册输出端总数，用于 Router 内部 O(1) 固定数组路由表。
	surfaceCount = 2
)

var (
	// surfaceDirs maps each Surface index to its embedded catalog subdirectory name.
	// surfaceDirs 将每个 Surface 索引映射到其内嵌词表的子目录名。
	surfaceDirs = [surfaceCount]string{
		SurfaceCLI:     "cli",
		SurfaceDesktop: "desktop",
	}

	// languagePattern enforces BCP-47 style locale tags such as "en-US" or "zh-CN".
	// languagePattern 校验形如 "en-US" 或 "zh-CN" 的 BCP-47 风格语言标签。
	languagePattern = regexp.MustCompile(`^[a-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$`)

	// ErrUnknownSurface indicates a Surface index outside the registered range.
	// ErrUnknownSurface 表示传入的输出端索引枚举不在已注册范围内。
	ErrUnknownSurface = errors.New("unknown locale surface")

	// ErrInvalidCatalog indicates a malformed line, duplicate key, or invalid placeholder in a catalog file.
	// ErrInvalidCatalog 表示词表文件存在语法错误、重复键或非法占位符。
	ErrInvalidCatalog = errors.New("invalid locale catalog")

	// ErrMissingBaseCatalog indicates a surface directory is missing its en-US.md base catalog.
	// ErrMissingBaseCatalog 表示某个输出端目录缺少 en-US.md 基准词表。
	ErrMissingBaseCatalog = errors.New("missing base locale catalog")

	// ErrCatalogMismatch indicates a translation catalog differs from en-US.md in keys or placeholders.
	// ErrCatalogMismatch 表示翻译词表与基准 en-US.md 的键集合或占位符集合不一致。
	ErrCatalogMismatch = errors.New("locale catalog mismatch")

	// ErrInvalidLanguage indicates an invalid locale file name or BCP-47 language tag.
	// ErrInvalidLanguage 表示词表文件名或语言标签不符合 BCP-47 规范。
	ErrInvalidLanguage = errors.New("invalid locale language")
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// Arg represents one named placeholder substitution pair for "{name}" template arguments.
// Arg 表示词表模板中 "{name}" 命名占位符的单个强类型键值参数。
type Arg struct {
	Name  string
	Value string
}

// Locale binds a Surface index (0=CLI, 1=Desktop, ...) to a Router for concise lookups on one surface.
// Locale 将单个输出端索引枚举（0=CLI、1=Desktop 等）与 Router 绑定，便于同一输出端高频取词与错误渲染。
type Locale struct {
	Index  Surface
	router *Router
}

// Error is a structured localizable error carrying a Surface index, catalog key, arguments, and optional cause.
// Error 是可本地化的结构化错误，携带端索引枚举、词表占位符键名、命名参数以及可选底层原因错误。
type Error struct {
	Surface Surface
	Key     string
	Args    []Arg
	Cause   error
	diag    string
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// NewArg creates a named string placeholder argument.
// NewArg 构造一个字符串类型的命名占位符参数。
func NewArg(name, value string) Arg {
	return Arg{Name: name, Value: value}
}

// NewIntArg creates a named placeholder argument formatted from a base-10 integer.
// NewIntArg 构造一个由十进制整数格式化而成的命名占位符参数。
func NewIntArg(name string, value int64) Arg {
	return Arg{Name: name, Value: strconv.FormatInt(value, 10)}
}

// NewLocale binds router to a validated Surface index.
// NewLocale 将 router 与经过校验的 Surface 索引绑定并返回 Locale 句柄。
func NewLocale(router *Router, index Surface) (*Locale, error) {
	if err := SurfaceValidate(index); err != nil {
		return nil, err
	}
	if router == nil {
		return nil, errors.New("locale router is nil")
	}
	return &Locale{
		Index:  index,
		router: router,
	}, nil
}

// MustNewLocale binds router to index and panics only if startup wiring passed an invalid surface or nil router.
// MustNewLocale 绑定 router 与端索引，仅在启动期硬编码参数非法时触发 panic。
func MustNewLocale(router *Router, index Surface) *Locale {
	loc, err := NewLocale(router, index)
	if err != nil {
		panic(err)
	}
	return loc
}

// NewError creates a structured localizable error addressed by surface index and catalog key.
// NewError 构造一个由端索引与词表键名标识的结构化本地化错误。
func NewError(surface Surface, key string, args ...Arg) *Error {
	return &Error{
		Surface: surface,
		Key:     key,
		Args:    cloneArgs(args),
	}
}

// WrapError creates a structured localizable error wrapping an underlying cause error.
// WrapError 构造一个包装底层原因错误的结构化本地化错误。
func WrapError(surface Surface, cause error, key string, args ...Arg) *Error {
	return &Error{
		Surface: surface,
		Key:     key,
		Args:    cloneArgs(args),
		Cause:   cause,
	}
}

//endregion -----------------------------------------------------------------
// region Value Helpers (<Type><Action>) ------------------------------------

// SurfaceValidate checks whether s is a registered Surface index.
// SurfaceValidate 校验 s 是否属于已注册的输出端索引枚举。
func SurfaceValidate(s Surface) error {
	if int(s) >= len(surfaceDirs) || surfaceDirs[s] == "" {
		return fmt.Errorf("%w: %d", ErrUnknownSurface, s)
	}
	return nil
}

// SurfaceDir returns the embedded catalog directory name corresponding to s.
// SurfaceDir 返回输出端索引 s 对应的内嵌词表子目录名。
func SurfaceDir(s Surface) (string, error) {
	if err := SurfaceValidate(s); err != nil {
		return "", err
	}
	return surfaceDirs[s], nil
}

// String returns the canonical directory name of the surface ("cli", "desktop") or "unknown".
// String 返回输出端索引对应的规范名称（如 "cli"、"desktop"），非法值返回 "unknown"。
func (s Surface) String() string {
	dir, err := SurfaceDir(s)
	if err != nil {
		return "unknown"
	}
	return dir
}

// LanguageValidate checks whether lang conforms to BCP-47 style catalog file naming.
// LanguageValidate 校验语言标签是否符合 BCP-47 风格词表命名规范。
func LanguageValidate(lang string) error {
	if !languagePattern.MatchString(lang) {
		return fmt.Errorf("%w: %q", ErrInvalidLanguage, lang)
	}
	return nil
}

//endregion -----------------------------------------------------------------
// region Locale & Error Methods --------------------------------------------

// Text resolves key on this Locale's bound Surface using the Router's active language.
// Text 使用 Router 当前激活语言解析本 Locale 绑定端下的词表键。
func (l *Locale) Text(key string, args ...Arg) string {
	return l.router.Text(l.Index, key, args...)
}

// TextIn resolves key on this Locale's bound Surface using an explicit language tag.
// TextIn 使用显式指定的语言标签解析本 Locale 绑定端下的词表键。
func (l *Locale) TextIn(lang, key string, args ...Arg) string {
	return l.router.TextIn(l.Index, lang, key, args...)
}

// Error constructs a structured localizable error on this Locale's bound Surface with an English diagnostic fallback.
// Error 在本 Locale 绑定端构造带英文诊断兜底的结构化本地化错误。
func (l *Locale) Error(key string, args ...Arg) *Error {
	return l.router.Error(l.Index, key, args...)
}

// WrapError constructs a structured localizable error wrapping cause on this Locale's bound Surface.
// WrapError 在本 Locale 绑定端构造包装底层原因错误的结构化本地化错误。
func (l *Locale) WrapError(cause error, key string, args ...Arg) *Error {
	return l.router.WrapError(l.Index, cause, key, args...)
}

// FormatError renders err in the Router's active language when err unwraps to *locale.Error.
// FormatError 在 err 为 *locale.Error 时按 Router 当前激活语言渲染文本，否则回退 err.Error()。
func (l *Locale) FormatError(err error) string {
	return l.router.FormatError(err)
}

// FormatErrorIn renders err in an explicit language tag when err unwraps to *locale.Error.
// FormatErrorIn 在 err 为 *locale.Error 时按指定语言渲染文本，否则回退 err.Error()。
func (l *Locale) FormatErrorIn(lang string, err error) string {
	return l.router.FormatErrorIn(lang, err)
}

// Catalog returns a shallow copy of the resolved key-value catalog for this Surface and language.
// Catalog 返回本输出端在指定语言下解析后的词表浅拷贝，便于透传前端或调试检查。
func (l *Locale) Catalog(lang string) map[string]string {
	return l.router.Catalog(l.Index, lang)
}

// Language returns the Router's current active language tag.
// Language 返回 Router 当前生效的语言标签。
func (l *Locale) Language() string {
	return l.router.Language()
}

// SetLanguage updates the Router's active language using exact, family, or base fallback resolution.
// SetLanguage 按精确匹配、语系匹配与基表兜底规则切换 Router 当前激活语言。
func (l *Locale) SetLanguage(lang string) string {
	return l.router.SetLanguage(lang)
}

// Error returns a stable language-neutral diagnostic string suitable for logs and error wrapping.
// Error 返回稳定的语言无关诊断文本（优先英文基准文案或键名），避免日志被界面语言污染。
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.diag != "" {
		return e.diag
	}
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Key, e.Cause)
	}
	return e.Key
}

// Unwrap exposes the underlying cause error for errors.Is and errors.As traversal.
// Unwrap 暴露底层原因错误，以支持标准库 errors.Is / errors.As 断言。
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// cloneArgs makes a defensive copy of placeholder arguments so callers cannot mutate stored errors.
// cloneArgs 防御性拷贝占位符参数切片，避免调用方后续修改影响已构造的错误对象。
func cloneArgs(args []Arg) []Arg {
	if len(args) == 0 {
		return nil
	}
	out := make([]Arg, len(args))
	copy(out, args)
	return out
}

// languageFamily returns the lowercase primary subtag before the first hyphen (e.g. "zh-CN" -> "zh").
// languageFamily 提取语言标签中首个连字符前的小写主语系码（例如 "zh-CN" -> "zh"）。
func languageFamily(tag string) string {
	trimmed := strings.TrimSpace(tag)
	if idx := strings.IndexByte(trimmed, '-'); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	return strings.ToLower(trimmed)
}

//endregion -----------------------------------------------------------------
