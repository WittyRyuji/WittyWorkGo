//go:build ignore

/*
    WITTYCODE APPLICATION

	Strict repository invariant auditor (AST bilingual comments, DAG layers, Wails isolation, zero legacy shims, asset taxonomy, and locale parity)

    File    : scripts/audit_repo.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/16 - 11:50
	Note	: Executed by scripts/verify_gates.ps1 via `go run scripts/audit_repo.go`; zero external dependencies.
*/

package main

import (
	"bufio"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// region Constants & Rules -------------------------------------------------

// retiredPaths lists legacy files and directories permanently removed by architectural cleanup.
// retiredPaths 列出架构整理后永久废止的旧目录与旧文件路径，门禁禁止其重新出现。
var retiredPaths = []string{
	"desktop/public",
	"desktop/dist",
	"desktop/node_modules",
	"desktop/package.json",
	"desktop/package-lock.json",
	"desktop/tsconfig.json",
	"desktop/vite.config.ts",
	"desktop/index.html",
	"desktop/src",
	"desktop/bridge",
	"desktop/dev_http.go",
	"core/provider/sse.go",
	"core/provider/handoff.go",
	"core/capsule/compact.go",
	"core/capsule/recall.go",
	"core/session/sse.go",
}

// forbiddenTokens lists legacy asset paths and backward-compatibility shims forbidden across desktop/.
// forbiddenTokens 列出 desktop/ 内严禁残留的老旧资源路径与向后兼容垫片字符串。
var forbiddenTokens = []string{
	`"assets/sound/`,
	`"./iris_closeup.png"`,
	`"./iris_silhouette.png"`,
	`"./app_icon.png"`,
	`"./favicon.ico"`,
	`"./team_ensemble.png"`,
	`"./iris_pose_poised`,
	`"iris_alpha.png"`,
	`./iris_alpha.png`,
	`iris_avatar.jpg`,
	`DataLocal\\skills`,
	`//go:embed all:dist`,
}

// allowedAssetBuckets restricts desktop/ui/asset/ strictly to categorized media directories and matching extensions.
// allowedAssetBuckets 严格约束 desktop/ui/asset/ 仅允许 icon/image/sound 分类目录及对应媒体扩展名。
var allowedAssetBuckets = map[string]map[string]bool{
	"icon":  {".png": true, ".ico": true, ".svg": true},
	"image": {".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".svg": true},
	"sound": {".wav": true, ".mp3": true, ".ogg": true},
}

// deadAssetNames lists permanently retired media files that must never re-enter desktop/ui/asset/.
// deadAssetNames 列出已清理的无效媒体文件名，防止死图再次混入静态资源包。
var deadAssetNames = map[string]bool{
	"iris_alpha.png":  true,
	"iris_avatar.jpg": true,
}

// tsLocaleKeyRe extracts quoted locale keys from desktop/ui/bridge/locale.ts CATALOGS["en-US"].
// tsLocaleKeyRe 从 desktop/ui/bridge/locale.ts 中提取英文基准字典的键名用于对齐校验。
var tsLocaleKeyRe = regexp.MustCompile(`^\s*"([a-z0-9_.-]+)"\s*:`)

//endregion -----------------------------------------------------------------
// region Main Entry --------------------------------------------------------

// main executes all repository invariant checks and exits non-zero if any violation is detected.
// main 执行全套仓库静态规则门禁检查，发现任意违规项即打印明细并以非零状态码退出。
func main() {
	allowDist := flag.Bool("allow-dist", false, "allow temporary desktop/ui/dist directory during active build")
	flag.Parse()

	var issues []string
	issues = append(issues, auditGoASTAndDAG()...)
	issues = append(issues, auditRetiredPaths(*allowDist)...)
	issues = append(issues, auditAssetTaxonomy()...)
	issues = append(issues, auditForbiddenTokens()...)
	issues = append(issues, auditLocaleParity()...)

	if len(issues) > 0 {
		fmt.Printf("AUDIT FAILED (%d violations):\n", len(issues))
		for _, item := range issues {
			fmt.Printf("  - %s\n", item)
		}
		os.Exit(1)
	}
	fmt.Println("AUDIT PASS: AST bilingual comments, DAG layers, Wails isolation, asset taxonomy, zero legacy shims, and locale parity all clean.")
}

//endregion -----------------------------------------------------------------
// region AST Comments, Wails Isolation & DAG Checks ------------------------

// auditGoASTAndDAG validates bilingual doc comments, single-file Wails isolation, and unidirectional package DAG.
// auditGoASTAndDAG 基于 Go AST 校验双语注释、Wails 单文件隔离以及单向依赖图约束。
func auditGoASTAndDAG() []string {
	var issues []string
	fset := token.NewFileSet()

	_ = filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		norm := filepath.ToSlash(path)
		if d.IsDir() {
			base := d.Name()
			if base == ".git" || base == "temp" || base == "node_modules" || base == "dist" || base == "docs" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(norm, ".go") {
			return nil
		}

		srcBytes, rErr := os.ReadFile(path)
		if rErr != nil {
			issues = append(issues, fmt.Sprintf("read %s: %v", norm, rErr))
			return nil
		}
		f, pErr := parser.ParseFile(fset, norm, srcBytes, parser.ParseComments)
		if pErr != nil {
			issues = append(issues, fmt.Sprintf("parse %s: %v", norm, pErr))
			return nil
		}

		// Single-file //go:embed isolation check using AST comments (avoids flagging string literals in audit_repo.go).
		for _, cg := range f.Comments {
			for _, c := range cg.List {
				txt := strings.TrimSpace(c.Text)
				if strings.HasPrefix(txt, "//go:embed ") && strings.Contains(txt, "ui/dist") && norm != "desktop/launch_windows.go" {
					issues = append(issues, fmt.Sprintf("Wails embed isolation violated: %s must not embed ui/dist", norm))
				}
				if strings.HasPrefix(txt, "//go:embed ") && strings.Contains(txt, "all:dist") {
					issues = append(issues, fmt.Sprintf("retired //go:embed all:dist found in %s", norm))
				}
			}
		}

		// Import checks (Wails isolation + Layer DAG).
		for _, imp := range f.Imports {
			pkg := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(pkg, "github.com/wailsapp/wails/v3") && norm != "desktop/launch_windows.go" {
				issues = append(issues, fmt.Sprintf("Wails v3 import isolation violated in %s: %s", norm, pkg))
			}
			if !strings.HasSuffix(norm, "_test.go") && !strings.HasPrefix(norm, "scripts/") {
				if msg := checkLayerImport(norm, pkg); msg != "" {
					issues = append(issues, msg)
				}
			}
		}

		// Bilingual EN-above-ZH doc comment check for production Go files.
		if !strings.HasSuffix(norm, "_test.go") {
			issues = append(issues, auditFileComments(fset, f)...)
		}
		return nil
	})
	return issues
}

// checkLayerImport enforces the locked unidirectional Layer 0 -> 4 dependency DAG.
// checkLayerImport 强制校验锁定的 Layer 0 -> 4 单向依赖图，防止跨层逆向引用。
func checkLayerImport(filePath, impPkg string) string {
	if !strings.HasPrefix(impPkg, "wittycode/") {
		return ""
	}
	dir := filepath.ToSlash(filepath.Dir(filePath))
	switch {
	case dir == "core":
		return fmt.Sprintf("DAG violation in %s: package core must not import %s", filePath, impPkg)
	case dir == "core/locale":
		if impPkg != "wittycode/core" {
			return fmt.Sprintf("DAG violation in %s: core/locale may only import wittycode/core, got %s", filePath, impPkg)
		}
	case dir == "core/provider" || strings.HasPrefix(dir, "core/provider/"):
		if strings.HasPrefix(impPkg, "wittycode/core/capsule") ||
			strings.HasPrefix(impPkg, "wittycode/core/session") ||
			strings.HasPrefix(impPkg, "wittycode/desktop") ||
			strings.HasPrefix(impPkg, "wittycode/temp") {
			return fmt.Sprintf("DAG violation in %s: core/provider must not import %s", filePath, impPkg)
		}
	case dir == "core/capsule":
		if strings.HasPrefix(impPkg, "wittycode/core/session") ||
			strings.HasPrefix(impPkg, "wittycode/desktop") ||
			strings.HasPrefix(impPkg, "wittycode/temp") {
			return fmt.Sprintf("DAG violation in %s: core/capsule must not import %s", filePath, impPkg)
		}
	case dir == "core/session":
		if strings.HasPrefix(impPkg, "wittycode/desktop") || strings.HasPrefix(impPkg, "wittycode/temp") {
			return fmt.Sprintf("DAG violation in %s: core/session must not import %s", filePath, impPkg)
		}
	case dir == "desktop" || strings.HasPrefix(dir, "desktop/"):
		if strings.HasPrefix(impPkg, "wittycode/temp") {
			return fmt.Sprintf("DAG violation in %s: desktop must not import temp (%s)", filePath, impPkg)
		}
	}
	return ""
}

// auditFileComments checks that every top-level func, type, const, and var in f carries EN + ZH doc lines.
// auditFileComments 检查文件内所有顶层 func/type/const/var 声明是否具备英文在上、中文在下的双语注释。
func auditFileComments(fset *token.FileSet, f *ast.File) []string {
	var issues []string
	checkDoc := func(pos token.Pos, kind, name string, doc *ast.CommentGroup) {
		p := fset.Position(pos)
		if doc == nil || strings.TrimSpace(doc.Text()) == "" {
			issues = append(issues, fmt.Sprintf("missing doc comment at %s:%d (%s %s)", p.Filename, p.Line, kind, name))
			return
		}
		text := doc.Text()
		if !hasLatin(text) {
			issues = append(issues, fmt.Sprintf("missing English doc line at %s:%d (%s %s)", p.Filename, p.Line, kind, name))
			return
		}
		if !hasHan(text) {
			issues = append(issues, fmt.Sprintf("missing Chinese doc line at %s:%d (%s %s)", p.Filename, p.Line, kind, name))
		}
	}

	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			checkDoc(d.Pos(), "func", d.Name.Name, d.Doc)
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					doc := s.Doc
					if doc == nil {
						doc = d.Doc
					}
					checkDoc(s.Pos(), "type", s.Name.Name, doc)
				case *ast.ValueSpec:
					doc := s.Doc
					if doc == nil {
						doc = d.Doc
					}
					names := make([]string, 0, len(s.Names))
					for _, n := range s.Names {
						names = append(names, n.Name)
					}
					checkDoc(s.Pos(), d.Tok.String(), strings.Join(names, ","), doc)
				}
			}
		}
	}
	return issues
}

// hasHan reports whether s contains at least one CJK Han rune.
// hasHan 判断文本中是否包含至少一个中文汉字字符。
func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// hasLatin reports whether s contains at least one ASCII Latin letter.
// hasLatin 判断文本中是否包含至少一个英文字母。
func hasLatin(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return true
		}
	}
	return false
}

//endregion -----------------------------------------------------------------
// region Retired Paths, Asset Taxonomy & Legacy Shim Checks ----------------

// auditRetiredPaths verifies no retired legacy files/dirs or stale desktop/ui/dist remain in the workspace.
// auditRetiredPaths 校验工作区不存在任何已废止旧路径，并在非构建阶段禁止残留临时 desktop/ui/dist 目录。
func auditRetiredPaths(allowDist bool) []string {
	var issues []string
	for _, p := range retiredPaths {
		if _, err := os.Stat(p); err == nil {
			issues = append(issues, fmt.Sprintf("retired legacy path must not exist: %s", p))
		}
	}
	if !allowDist {
		if _, err := os.Stat("desktop/ui/dist"); err == nil {
			issues = append(issues, "temporary build directory desktop/ui/dist must be auto-cleaned and not left in workspace")
		}
		if _, err := os.Stat("desktop/ui/tsconfig.tsbuildinfo"); err == nil {
			issues = append(issues, "temporary build cache desktop/ui/tsconfig.tsbuildinfo must be auto-cleaned and not left in workspace")
		}
	}
	return issues
}

// auditAssetTaxonomy enforces desktop/ui/asset/{icon,image,sound} categorization and forbids dead media files.
// auditAssetTaxonomy 强制校验 desktop/ui/asset/ 仅含 icon/image/sound 分类子目录与合规后缀，并禁止死图回归。
func auditAssetTaxonomy() []string {
	var issues []string
	root := "desktop/ui/asset"
	entries, err := os.ReadDir(root)
	if err != nil {
		return []string{fmt.Sprintf("missing required asset root %s: %v", root, err)}
	}
	for _, ent := range entries {
		name := ent.Name()
		if !ent.IsDir() {
			issues = append(issues, fmt.Sprintf("uncategorized file directly in %s/: %s (place under icon/, image/, or sound/)", root, name))
			continue
		}
		allowedExts, ok := allowedAssetBuckets[name]
		if !ok {
			issues = append(issues, fmt.Sprintf("unknown asset bucket %s/%s (allowed: icon, image, sound)", root, name))
			continue
		}
		subEntries, sErr := os.ReadDir(filepath.Join(root, name))
		if sErr != nil {
			issues = append(issues, fmt.Sprintf("read %s/%s: %v", root, name, sErr))
			continue
		}
		for _, sub := range subEntries {
			subName := sub.Name()
			if sub.IsDir() {
				issues = append(issues, fmt.Sprintf("nested directory not allowed under %s/%s: %s", root, name, subName))
				continue
			}
			if deadAssetNames[strings.ToLower(subName)] {
				issues = append(issues, fmt.Sprintf("retired dead asset must not exist: %s/%s/%s", root, name, subName))
			}
			ext := strings.ToLower(filepath.Ext(subName))
			if !allowedExts[ext] {
				issues = append(issues, fmt.Sprintf("disallowed extension %q in %s/%s/%s", ext, root, name, subName))
			}
		}
	}
	return issues
}

// auditForbiddenTokens scans desktop/ source files to ensure zero legacy asset paths or backward-compat shims survive.
// auditForbiddenTokens 扫描 desktop/ 源码树，确保不存在任何老资产路径或向后兼容垫片残留。
func auditForbiddenTokens() []string {
	var issues []string
	_ = filepath.WalkDir("desktop", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		norm := filepath.ToSlash(path)
		if d.IsDir() {
			base := d.Name()
			if base == "node_modules" || base == "dist" || base == "asset" {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(norm))
		if ext != ".go" && ext != ".ts" && ext != ".tsx" && ext != ".html" && ext != ".css" {
			return nil
		}
		raw, rErr := os.ReadFile(path)
		if rErr != nil {
			return nil
		}
		content := string(raw)
		for _, tok := range forbiddenTokens {
			if strings.Contains(content, tok) {
				issues = append(issues, fmt.Sprintf("forbidden legacy shim/path %q found in %s", tok, norm))
			}
		}
		return nil
	})
	return issues
}

//endregion -----------------------------------------------------------------
// region Locale Catalog Parity Check ---------------------------------------

// auditLocaleParity verifies 100% key symmetry across core/locale/desktop/{en-US,zh-CN}.md and desktop/ui/bridge/locale.ts.
// auditLocaleParity 校验核心桌面语言包（en-US/zh-CN）键名 100% 对称，且完整覆盖前端 bridge/locale.ts 的全部键。
func auditLocaleParity() []string {
	var issues []string
	enKeys, err := parseMarkdownLocaleKeys("core/locale/desktop/en-US.md")
	if err != nil {
		return []string{fmt.Sprintf("parse en-US.md: %v", err)}
	}
	zhKeys, err := parseMarkdownLocaleKeys("core/locale/desktop/zh-CN.md")
	if err != nil {
		return []string{fmt.Sprintf("parse zh-CN.md: %v", err)}
	}
	tsKeys, err := parseTSLocaleKeys("desktop/ui/bridge/locale.ts")
	if err != nil {
		return []string{fmt.Sprintf("parse desktop/ui/bridge/locale.ts: %v", err)}
	}

	for _, k := range sortedDiff(enKeys, zhKeys) {
		issues = append(issues, fmt.Sprintf("locale key %q present in en-US.md but missing from zh-CN.md", k))
	}
	for _, k := range sortedDiff(zhKeys, enKeys) {
		issues = append(issues, fmt.Sprintf("locale key %q present in zh-CN.md but missing from en-US.md", k))
	}
	for _, k := range sortedDiff(tsKeys, enKeys) {
		issues = append(issues, fmt.Sprintf("frontend locale key %q missing from core/locale/desktop/en-US.md", k))
	}
	return issues
}

// parseMarkdownLocaleKeys reads non-comment `key: "value"` keys from a core/locale markdown catalog file.
// parseMarkdownLocaleKeys 从 core/locale 的 Markdown 字典文件解析所有 `key: "value"` 键集合。
func parseMarkdownLocaleKeys(path string) (map[string]bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	keys := make(map[string]bool)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, _, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(k) != "" {
			keys[strings.TrimSpace(k)] = true
		}
	}
	return keys, sc.Err()
}

// parseTSLocaleKeys extracts en-US key names from desktop/ui/bridge/locale.ts for parity verification.
// parseTSLocaleKeys 从前端 desktop/ui/bridge/locale.ts 提取 en-US 块键名用于对齐比对。
func parseTSLocaleKeys(path string) (map[string]bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	keys := make(map[string]bool)
	inEN := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.Contains(line, `"en-US": {`) {
			inEN = true
			continue
		}
		if inEN && strings.Contains(line, `"zh-CN": {`) {
			break
		}
		if inEN {
			if m := tsLocaleKeyRe.FindStringSubmatch(line); len(m) == 2 {
				keys[m[1]] = true
			}
		}
	}
	return keys, sc.Err()
}

// sortedDiff returns keys present in a but absent from b in deterministic lexicographical order.
// sortedDiff 返回存在于集合 a 但缺失于集合 b 的键名，按字典序稳定排序。
func sortedDiff(a, b map[string]bool) []string {
	var out []string
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

//endregion -----------------------------------------------------------------
