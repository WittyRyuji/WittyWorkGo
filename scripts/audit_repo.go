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
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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
	"core/locale/desktop",
	"core/provider/wire/anthropic.go",
	"core/provider/wire/bedrock.go",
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
	`filepath.Join(s.local.Root(), "bin"`,
	`filepath.Join(local.Root(), "bin"`,
	`filepath.Join(dlDir, "bin"`,
	`filepath.Join(exeDir, "bin"`,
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

// frozenTempManifest locks the exact LF-normalized SHA-256 hashes of every file in temp/ (shallow-clone safe).
// frozenTempManifest 锁定 temp/ 目录下全部 6 个冻结文件的 LF 规范化 SHA-256 哈希，不依赖完整 Git 历史。
var frozenTempManifest = map[string]string{
	"platform_unix.go":    "c08a5a1665d855455b589200cecfba5188b93d1fb47b47443f10296edee27404",
	"platform_windows.go": "9e89dbb2e164d72e6a82fb6b3e7b0ebe674dd5c64f1b2cb289ba69f72f4cfe0b",
	"provider_bridge.go":  "09334e674b43ca7fbe1cf9f273c82956ab91bb0b3f6af5d0d39377e0915bc66c",
	"python.go":           "f6e9d7a1e5054b4e463b560b571f23bfca06032f9c12c0f0c0f4039b728081aa",
	"python_entry.go":     "453d6b2a19f38e31caf01d48cfe1ac19bb885939d0c397dd022f81bc892b0b63",
	"temp_test.go":        "4c42662ffd8c39989bdf1f687fb6e127ac812bc36fde03702e64d44fadc7d8bf",
}

// allowedWailsMethods enforces an explicit exported-method allowlist on every Wails-bound desktop service struct (H6/M13).
// allowedWailsMethods 对注册到 Wails 的 6 个桌面服务结构体实施导出方法白名单审计，防止内部钩子意外暴露给前端 JS。
var allowedWailsMethods = map[string]map[string]bool{
	"Window": {
		"Minimize": true, "ToggleMaximize": true, "Close": true, "StartResize": true,
		"SetTaskbarBadge": true, "PickDirectory": true, "PickFile": true, "RevealPath": true,
		"OpenExternalURL": true, "OpenLocalPath": true, "SyncEmbeddedBrowser": true, "EmbeddedBrowserNav": true,
		"CloseEmbeddedBrowserTab": true, "ProbeEmbedURL": true,
	},
	"Settings": {
		"Bootstrap": true, "LocaleBundle": true, "Interface": true, "UpdateInterface": true,
		"ResetInterface": true, "MemoryStats": true, "RuntimePrefs": true, "UpdateRuntimePrefs": true,
		"ImportWallpaper": true, "ClearWallpaper": true, "ImportAvatar": true,
		"CheckForUpdates": true, "StorageStats": true, "DiscoverLocalExtensions": true,
		"InstallMarketSkill": true, "FetchOnlineSkills": true, "FetchSkillContent": true,
		"UninstallMarketSkill": true, "ListMCPServers": true, "SaveMCPServer": true, "DeleteMCPServer": true,
		"ResetCorruptSettings": true,
	},
	"Provider": {
		"ListProviders": true, "RefreshProviders": true, "ListModels": true,
		"SaveByokProvider": true, "DeleteByokProvider": true, "TestProvider": true,
		"DiscoverModels": true, "StartOAuthSignIn": true, "SignOutOAuth": true,
		"AcpStatus": true, "SetAcpConfig": true, "RefreshModelSpecs": true,
	},
	"Session": {
		"ListCatalog": true, "Create": true, "Open": true, "LoadPageBefore": true,
		"Rename": true, "SetPinned": true, "SetArchived": true, "SetProject": true,
		"Fork": true, "Delete": true, "SelectModel": true, "Send": true, "Steer": true,
		"ChildWindow": true, "Continue": true, "Retry": true, "Compact": true, "Cancel": true, "ResolveInteraction": true,
		"IsFullAccessUnlocked": true, "UnlockFullAccess": true,
	},
	"Workspace": {
		"ListWorkspaces": true, "CreateWorkspace": true, "DeleteWorkspace": true,
		"ListProjects": true, "AddProject": true, "AddProjectToWorkspace": true,
		"RemoveProjectFromWorkspace": true, "RemoveProject": true, "ListFiles": true,
		"ReadFile": true, "ReadFileWithEncoding": true, "ReadBinaryFile": true, "ReadPickedFile": true, "ReadChatLinkFile": true,
		"WriteFile": true, "FormatContent": true, "CreateEntry": true,
	},
	"Bridge": {
		"Status": true, "Probe": true, "SetEnabled": true, "SetConfig": true,
	},
}

// tsWittyKindRe extracts `NAME: 1001,` entries from desktop/ui/bridge/events.ts WITTY_KIND.
// tsWittyKindRe 从前端 desktop/ui/bridge/events.ts 提取 WITTY_KIND 数值常量用于 Go/TS 契约对齐校验。
var tsWittyKindRe = regexp.MustCompile(`^\s*([A-Z0-9_]+)\s*:\s*(\d+)\s*,?`)

// goWittyKindRe extracts `KindName WittyKind = 1001` entries from core/core.go.
// goWittyKindRe 从 core/core.go 提取标准 WittyKind 数值常量。
var goWittyKindRe = regexp.MustCompile(`^\s*Kind([A-Za-z0-9]+)\s+WittyKind\s*=\s*(\d+)`)

// tsLocaleCallRe matches literal `t(<langExpr>, "dot.key"` calls across desktop/ui TypeScript/TSX sources.
// tsLocaleCallRe 匹配前端 desktop/ui TS/TSX 源码中的 `t(<langExpr>, "dot.key"` 字面量取词调用，确保零漏键。
var tsLocaleCallRe = regexp.MustCompile(`\bt\(\s*[^,)]+\s*,\s*"([a-z][a-z0-9_.-]*)"`)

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
	issues = append(issues, auditLocaleNewErrors()...)
	issues = append(issues, auditWittyKindParity()...)
	issues = append(issues, auditFrozenTemp()...)

	if len(issues) > 0 {
		fmt.Printf("AUDIT FAILED (%d violations):\n", len(issues))
		for _, item := range issues {
			fmt.Printf("  - %s\n", item)
		}
		os.Exit(1)
	}
	fmt.Println("AUDIT PASS: AST bilingual comments, DAG allowlist, Wails isolation/surface, WITTY_KIND parity, frozen temp/ manifest, asset taxonomy, and locale parity all clean.")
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

		// Bilingual EN-above-ZH doc comment check + Wails bound method allowlist for production Go files.
		if !strings.HasSuffix(norm, "_test.go") {
			issues = append(issues, auditFileComments(fset, f)...)
			issues = append(issues, auditBoundMethods(norm, f)...)
		}
		return nil
	})
	return issues
}

// checkLayerImport enforces a strict fail-closed layer-based import allowlist and Layer 0 stdlib-only rule (M13 / P1-8).
// checkLayerImport 采用 Fail-Closed 策略强制执行分层依赖白名单与 Layer 0 零三方依赖规则；任何未登记的新 Go 包目录均被拦截。
func checkLayerImport(filePath, impPkg string) string {
	dir := filepath.ToSlash(filepath.Dir(filePath))
	isInternal := strings.HasPrefix(impPkg, "wittycode/")
	isThirdParty := !isInternal && strings.Contains(strings.Split(impPkg, "/")[0], ".")

	// Validate third-party package allowlist per registered layer (fail-closed for unregistered packages).
	switch {
	case dir == "core/router" || dir == "core/filesystem" || dir == "core/drive" || dir == "core/lattice" || dir == "core" || dir == "core/locale" || dir == "core/library" || dir == "core/safety" || dir == "core/skill" || dir == "core/harness" || dir == "core/fusion" || dir == "core/provider" || strings.HasPrefix(dir, "core/provider/") || dir == "desktop/aaf" || dir == "desktop/service" || dir == "desktop/devapi" || dir == "scripts":
		if isThirdParty {
			return fmt.Sprintf("Pure-Go stdlib violation in %s: %s must not import third-party %s", filePath, dir, impPkg)
		}
	case dir == "core/tool" || strings.HasPrefix(dir, "core/tool/"):
		if isThirdParty && impPkg != "golang.org/x/text" && !strings.HasPrefix(impPkg, "golang.org/x/text/") {
			return fmt.Sprintf("Third-party allowlist violation in %s: core/tool may only import golang.org/x/text/..., got %s", filePath, impPkg)
		}
	case dir == "core/capsule" || dir == "core/session" || dir == "core/memory":
		if isThirdParty && impPkg != "modernc.org/sqlite" {
			return fmt.Sprintf("Third-party allowlist violation in %s: %s not permitted in %s", filePath, impPkg, dir)
		}
	case dir == "desktop":
		if isThirdParty && !strings.HasPrefix(impPkg, "github.com/wailsapp/wails/v3") {
			return fmt.Sprintf("Third-party allowlist violation in %s: desktop may only import Wails v3 (in launch_windows.go), got %s", filePath, impPkg)
		}
	case dir == ".":
		if isThirdParty {
			return fmt.Sprintf("Third-party allowlist violation in %s: root package main must not import third-party %s", filePath, impPkg)
		}
	default:
		return fmt.Sprintf("Unregistered Go package directory %q in %s: add explicit Layer 0->4 DAG rule to scripts/audit_repo.go", dir, filePath)
	}

	if !isInternal {
		return ""
	}
	if dir != "." && strings.HasPrefix(impPkg, "wittycode/temp") {
		return fmt.Sprintf("DAG violation in %s: package %s must never import frozen temp (%s)", filePath, dir, impPkg)
	}
	switch {
	case dir == "core":
		return fmt.Sprintf("DAG violation in %s: package core must not import %s", filePath, impPkg)
	case dir == "core/locale":
		if impPkg != "wittycode/core" {
			return fmt.Sprintf("DAG violation in %s: core/locale may only import wittycode/core, got %s", filePath, impPkg)
		}
	case dir == "core/tool" || strings.HasPrefix(dir, "core/tool/"):
		if impPkg != "wittycode/core" && impPkg != "wittycode/core/locale" && impPkg != "wittycode/core/tool" && !strings.HasPrefix(impPkg, "wittycode/core/tool/") {
			return fmt.Sprintf("DAG violation in %s: core/tool may only import core/core+locale/tool, got %s", filePath, impPkg)
		}
	case dir == "core/router":
		switch impPkg {
		case "wittycode/core", "wittycode/core/locale", "wittycode/core/library", "wittycode/core/tool", "wittycode/core/provider", "wittycode/core/safety", "wittycode/core/capsule", "wittycode/core/filesystem", "wittycode/core/drive", "wittycode/core/lattice":
		default:
			return fmt.Sprintf("DAG violation in %s: router cannot import %s", filePath, impPkg)
		}
	case dir == "core/filesystem":
		if impPkg != "wittycode/core" {
			return fmt.Sprintf("DAG violation in %s: filesystem cannot import %s", filePath, impPkg)
		}
	case dir == "core/library" && impPkg == "wittycode/core/filesystem":
	case dir == "core/capsule" && impPkg == "wittycode/core/filesystem":
	case dir == "core/session" && (impPkg == "wittycode/core/filesystem" || impPkg == "wittycode/core/lattice" || impPkg == "wittycode/core/drive"):
	case dir == "core/lattice" || dir == "core/drive" || dir == "core/safety" || dir == "core/library" || dir == "core/skill":
		if impPkg != "wittycode/core" && impPkg != "wittycode/core/locale" {
			return fmt.Sprintf("DAG violation in %s: %s may only import core/core+locale, got %s", filePath, dir, impPkg)
		}
	case dir == "core/provider" || strings.HasPrefix(dir, "core/provider/"):
		if impPkg != "wittycode/core" && impPkg != "wittycode/core/locale" && impPkg != "wittycode/core/provider" && !strings.HasPrefix(impPkg, "wittycode/core/provider/") {
			return fmt.Sprintf("DAG violation in %s: core/provider must not import %s", filePath, impPkg)
		}
	case dir == "core/capsule" || dir == "core/memory":
		if impPkg != "wittycode/core" && impPkg != "wittycode/core/locale" && impPkg != "wittycode/core/provider" && !strings.HasPrefix(impPkg, "wittycode/core/provider/") {
			return fmt.Sprintf("DAG violation in %s: %s must not import %s", filePath, dir, impPkg)
		}
	case dir == "core/session":
		if impPkg != "wittycode/core/library" && impPkg != "wittycode/core" && impPkg != "wittycode/core/locale" && impPkg != "wittycode/core/capsule" && impPkg != "wittycode/core/provider" && !strings.HasPrefix(impPkg, "wittycode/core/provider/") {
			return fmt.Sprintf("DAG violation in %s: core/session must not import %s", filePath, impPkg)
		}
	case dir == "core/harness":
		if !strings.HasPrefix(impPkg, "wittycode/core") || impPkg == "wittycode/core/fusion" || strings.HasPrefix(impPkg, "wittycode/core/fusion/") {
			return fmt.Sprintf("DAG violation in %s: core/harness may only import Layer 0-2 core/* (never fusion), got %s", filePath, impPkg)
		}
	case dir == "core/fusion":
		if !strings.HasPrefix(impPkg, "wittycode/core") {
			return fmt.Sprintf("DAG violation in %s: core/fusion may only import core/*, got %s", filePath, impPkg)
		}
	case dir == "desktop/aaf":
		if impPkg != "wittycode/core/locale" {
			return fmt.Sprintf("DAG violation in %s: desktop/aaf may only import core/locale, got %s", filePath, impPkg)
		}
	case dir == "desktop/service":
		if !strings.HasPrefix(impPkg, "wittycode/core") {
			return fmt.Sprintf("DAG violation in %s: desktop/service may only import core/*, got %s", filePath, impPkg)
		}
	case dir == "desktop/devapi":
		if !strings.HasPrefix(impPkg, "wittycode/core") && impPkg != "wittycode/desktop" && impPkg != "wittycode/desktop/service" && impPkg != "wittycode/desktop/aaf" {
			return fmt.Sprintf("DAG violation in %s: desktop/devapi may only import core/*, desktop, desktop/service, desktop/aaf, got %s", filePath, impPkg)
		}
	case dir == "desktop":
		if !strings.HasPrefix(impPkg, "wittycode/core") && impPkg != "wittycode/desktop" && !strings.HasPrefix(impPkg, "wittycode/desktop/") {
			return fmt.Sprintf("DAG violation in %s: desktop may only import core/* or desktop/*, got %s", filePath, impPkg)
		}
	case dir == ".":
		// Root entrypoint main.go wires subcommands (including frozen temp launcher) and desktop shell.
	case dir == "scripts":
		return fmt.Sprintf("DAG violation in %s: scripts must remain standalone stdlib tools, got %s", filePath, impPkg)
	default:
		return fmt.Sprintf("Unregistered Go package directory %q in %s: cannot import %s without Layer 0->4 DAG registration", dir, filePath, impPkg)
	}
	return ""
}

// auditBoundMethods enforces that Wails-bound desktop service structs only export explicitly allowlisted UI RPC methods.
// auditBoundMethods 校验注册给 Wails 的桌面服务结构体仅导出受白名单允许的 UI RPC 方法，防止内部钩子外泄。
func auditBoundMethods(filePath string, f *ast.File) []string {
	dir := filepath.ToSlash(filepath.Dir(filePath))
	if dir != "desktop/service" && dir != "desktop/aaf" {
		return nil
	}
	var issues []string
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 || !fn.Name.IsExported() {
			continue
		}
		recvType := receiverTypeName(fn.Recv.List[0].Type)
		allow, tracked := allowedWailsMethods[recvType]
		if !tracked {
			continue
		}
		if !allow[fn.Name.Name] {
			issues = append(issues, fmt.Sprintf("Wails bound surface violation in %s: (*%s).%s is exported but not in allowedWailsMethods", filePath, recvType, fn.Name.Name))
		}
	}
	return issues
}

// receiverTypeName extracts the base struct identifier from a method receiver AST expression.
// receiverTypeName 从方法接收者 AST 表达式中提取结构体名称。
func receiverTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return receiverTypeName(t.X)
	case *ast.Ident:
		return t.Name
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

// auditLocaleParity verifies 100% key symmetry across desktop/ui/locale/{en-US,zh-CN}.md, direct ?raw loading in bridge/locale.ts, and zero missing t(lang, "key") calls across TSX.
// auditLocaleParity 校验前端词表真源 desktop/ui/locale/{en-US,zh-CN}.md 100% 键名对称、bridge/locale.ts 直接 ?raw 加载无双写，以及全量 TS/TSX 的 t() 调用零漏键。
func auditLocaleParity() []string {
	var issues []string
	enKeys, err := parseMarkdownLocaleKeys("desktop/ui/locale/en-US.md")
	if err != nil {
		return []string{fmt.Sprintf("parse desktop/ui/locale/en-US.md: %v", err)}
	}
	zhKeys, err := parseMarkdownLocaleKeys("desktop/ui/locale/zh-CN.md")
	if err != nil {
		return []string{fmt.Sprintf("parse desktop/ui/locale/zh-CN.md: %v", err)}
	}

	for _, k := range sortedDiff(enKeys, zhKeys) {
		issues = append(issues, fmt.Sprintf("locale key %q present in desktop/ui/locale/en-US.md but missing from zh-CN.md", k))
	}
	for _, k := range sortedDiff(zhKeys, enKeys) {
		issues = append(issues, fmt.Sprintf("locale key %q present in desktop/ui/locale/zh-CN.md but missing from en-US.md", k))
	}

	rawLoader, rErr := os.ReadFile("desktop/ui/bridge/locale.ts")
	if rErr != nil {
		return append(issues, fmt.Sprintf("read desktop/ui/bridge/locale.ts: %v", rErr))
	}
	loaderSrc := string(rawLoader)
	if !strings.Contains(loaderSrc, `../locale/en-US.md?raw`) || !strings.Contains(loaderSrc, `../locale/zh-CN.md?raw`) {
		issues = append(issues, "desktop/ui/bridge/locale.ts must import ../locale/{en-US,zh-CN}.md?raw directly without hardcoded catalog duplication")
	}

	_ = filepath.WalkDir("desktop/ui", func(path string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if base == "node_modules" || base == "dist" || base == "asset" || base == "locale" {
				return filepath.SkipDir
			}
			return nil
		}
		norm := filepath.ToSlash(path)
		if !strings.HasSuffix(norm, ".ts") && !strings.HasSuffix(norm, ".tsx") {
			return nil
		}
		raw, fErr := os.ReadFile(path)
		if fErr != nil {
			return nil
		}
		for _, m := range tsLocaleCallRe.FindAllStringSubmatch(string(raw), -1) {
			if len(m) == 2 && !enKeys[m[1]] {
				issues = append(issues, fmt.Sprintf("frontend t() key %q in %s missing from desktop/ui/locale/en-US.md", m[1], norm))
			}
		}
		return nil
	})
	return issues
}

// auditLocaleNewErrors walks every production Go file's AST and verifies that every literal locale.NewError(surface, "key", ...) key exists in both en-US.md and zh-CN.md for that surface.
// auditLocaleNewErrors 遍历全仓生产 Go 代码 AST，强校验每一处 locale.NewError(surface, "key", ...) 字面量键均存在于对应输出端（core/locale/cli 或 desktop/ui/locale）的词表中。
func auditLocaleNewErrors() []string {
	surfaceDirs := map[string]string{
		"SurfaceCLI":     "core/locale/cli",
		"SurfaceDesktop": "desktop/ui/locale",
	}
	catalogs := make(map[string]struct {
		en map[string]bool
		zh map[string]bool
	}, len(surfaceDirs))
	for surf, dir := range surfaceDirs {
		enK, err := parseMarkdownLocaleKeys(filepath.Join(dir, "en-US.md"))
		if err != nil {
			return []string{fmt.Sprintf("parse %s/en-US.md: %v", dir, err)}
		}
		zhK, err := parseMarkdownLocaleKeys(filepath.Join(dir, "zh-CN.md"))
		if err != nil {
			return []string{fmt.Sprintf("parse %s/zh-CN.md: %v", dir, err)}
		}
		catalogs[surf] = struct {
			en map[string]bool
			zh map[string]bool
		}{en: enK, zh: zhK}
	}

	var issues []string
	fset := token.NewFileSet()
	_ = filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		norm := filepath.ToSlash(path)
		if d.IsDir() {
			base := d.Name()
			if base == ".git" || base == "temp" || base == "node_modules" || base == "dist" || base == "docs" || base == "scripts" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(norm, ".go") || strings.HasSuffix(norm, "_test.go") {
			return nil
		}
		f, pErr := parser.ParseFile(fset, norm, nil, 0)
		if pErr != nil {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "NewError" {
				return true
			}
			pkgIdent, ok := sel.X.(*ast.Ident)
			if !ok || pkgIdent.Name != "locale" {
				return true
			}
			surfName := ""
			switch arg0 := call.Args[0].(type) {
			case *ast.SelectorExpr:
				surfName = arg0.Sel.Name
			case *ast.Ident:
				surfName = arg0.Name
			}
			cat, knownSurf := catalogs[surfName]
			if !knownSurf {
				return true
			}
			keyLit, ok := call.Args[1].(*ast.BasicLit)
			if !ok || keyLit.Kind != token.STRING {
				return true
			}
			key, uErr := strconv.Unquote(keyLit.Value)
			if uErr != nil || key == "" {
				return true
			}
			pos := fset.Position(call.Pos())
			if !cat.en[key] {
				issues = append(issues, fmt.Sprintf("missing locale key %q in %s/en-US.md referenced at %s:%d", key, surfaceDirs[surfName], pos.Filename, pos.Line))
			}
			if !cat.zh[key] {
				issues = append(issues, fmt.Sprintf("missing locale key %q in %s/zh-CN.md referenced at %s:%d", key, surfaceDirs[surfName], pos.Filename, pos.Line))
			}
			return true
		})
		return nil
	})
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

// auditWittyKindParity verifies every WITTY_KIND numeric constant in desktop/ui/bridge/events.ts matches core/core.go.
// auditWittyKindParity 校验前端 events.ts 中的全部 WITTY_KIND 事件编号与 core/core.go 后端定义完全一致。
func auditWittyKindParity() []string {
	goKinds := make(map[string]int)
	goRaw, err := os.ReadFile("core/core.go")
	if err != nil {
		return []string{fmt.Sprintf("read core/core.go: %v", err)}
	}
	sc := bufio.NewScanner(strings.NewReader(string(goRaw)))
	for sc.Scan() {
		if m := goWittyKindRe.FindStringSubmatch(sc.Text()); len(m) == 3 {
			if n, convErr := strconv.Atoi(m[2]); convErr == nil {
				goKinds[camelToUpperSnake(m[1])] = n
			}
		}
	}

	tsRaw, err := os.ReadFile("desktop/ui/bridge/events.ts")
	if err != nil {
		return []string{fmt.Sprintf("read desktop/ui/bridge/events.ts: %v", err)}
	}
	var issues []string
	inBlock := false
	checked := 0
	seen := make(map[string]bool)
	scTS := bufio.NewScanner(strings.NewReader(string(tsRaw)))
	for scTS.Scan() {
		line := scTS.Text()
		if strings.Contains(line, "export const WITTY_KIND = {") {
			inBlock = true
			continue
		}
		if inBlock && strings.Contains(line, "} as const") {
			break
		}
		if inBlock {
			if m := tsWittyKindRe.FindStringSubmatch(line); len(m) == 3 {
				name := m[1]
				val, convErr := strconv.Atoi(m[2])
				if convErr != nil {
					continue
				}
				checked++
				seen[name] = true
				goVal, ok := goKinds[name]
				if !ok {
					issues = append(issues, fmt.Sprintf("WITTY_KIND.%s (%d) in events.ts has no matching Kind* constant in core/core.go", name, val))
				} else if goVal != val {
					issues = append(issues, fmt.Sprintf("WITTY_KIND.%s mismatch: events.ts=%d vs core/core.go=%d", name, val, goVal))
				}
			}
		}
	}
	for name := range goKinds {
		if (strings.HasPrefix(name, "HARNESS_") || strings.HasPrefix(name, "LIBRARY_")) && !seen[name] {
			issues = append(issues, "missing desktop event: "+name)
		}
	}
	if checked == 0 {
		issues = append(issues, "WITTY_KIND parity check found 0 entries in desktop/ui/bridge/events.ts")
	}
	return issues
}

// camelToUpperSnake converts CamelCase Go constant suffixes (e.g. ModelTextDelta) to UPPER_SNAKE (MODEL_TEXT_DELTA).
// camelToUpperSnake 将 Go 驼峰常量后缀转换为前端大写下划线命名，便于自动对齐核验。
func camelToUpperSnake(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && unicode.IsUpper(r) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	return b.String()
}

// auditFrozenTemp verifies the frozen temp/ directory matches its exact SHA-256 manifest (shallow-clone safe).
// auditFrozenTemp 校验冻结目录 temp/ 的全部文件名与 LF 规范化 SHA-256 清单，支持浅克隆 CI 校验。
func auditFrozenTemp() []string {
	entries, err := os.ReadDir("temp")
	if err != nil {
		return []string{fmt.Sprintf("read frozen temp/: %v", err)}
	}
	var issues []string
	seen := make(map[string]bool)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			issues = append(issues, fmt.Sprintf("unexpected directory inside frozen temp/: %s", name))
			continue
		}
		wantHash, ok := frozenTempManifest[name]
		if !ok {
			issues = append(issues, fmt.Sprintf("unexpected file inside frozen temp/: %s", name))
			continue
		}
		seen[name] = true
		raw, rErr := os.ReadFile(filepath.Join("temp", name))
		if rErr != nil {
			issues = append(issues, fmt.Sprintf("read temp/%s: %v", name, rErr))
			continue
		}
		norm := strings.ReplaceAll(string(raw), "\r\n", "\n")
		sum := sha256.Sum256([]byte(norm))
		gotHash := hex.EncodeToString(sum[:])
		if gotHash != wantHash {
			issues = append(issues, fmt.Sprintf("frozen temp/%s modified (sha256=%s, want=%s)", name, gotHash[:12], wantHash[:12]))
		}
	}
	for name := range frozenTempManifest {
		if !seen[name] {
			issues = append(issues, fmt.Sprintf("missing frozen file temp/%s", name))
		}
	}
	return issues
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
