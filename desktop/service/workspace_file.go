/*
    WITTYCODE APPLICATION

	WorkspaceService confined file tree walker, lossless encoding reader/writer, chat-link previewer, and go/format helper

    File    : desktop/service/workspace_file.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:45
	Note	: Enforces strict filepath.EvalSymlinks prefix confinement inside mounted project roots and blocks sensitive credential paths.
*/

package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/core/tool"
)

// ListFiles walks a mounted project up to maxDepth levels while skipping VCS and build-cache directories.
// ListFiles 扫描已挂载项目下的轻量文件与目录树（自动跳过 .git、node_modules、dist 等重目录）。
func (w *Workspace) ListFiles(projectID string, maxDepth int) ([]FileTreeNodeDTO, error) {
	root, err := w.projectPath(projectID)
	if err != nil {
		return nil, err
	}
	if maxDepth <= 0 {
		maxDepth = defaultListDepth
	}

	nodes := make([]FileTreeNodeDTO, 0, 64)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == root {
			return nil
		}
		name := d.Name()
		if d.IsDir() && ignoredDirNames[name] {
			return filepath.SkipDir
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		depth := strings.Count(slashRel, "/") + 1
		if depth > maxDepth {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if len(nodes) >= maxListEntries {
			return fs.SkipAll
		}
		kind := "file"
		if d.IsDir() {
			kind = "folder"
		}
		nodes = append(nodes, FileTreeNodeDTO{
			Path: slashRel,
			Name: name,
			Kind: kind,
			Lang: detectFileLang(name),
		})
		return nil
	})
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Kind != nodes[j].Kind {
			return nodes[i].Kind == "folder"
		}
		return nodes[i].Path < nodes[j].Path
	})
	return nodes, nil
}

// ReadFile reads one confined file inside projectID with lossless encoding detection and Git HEAD baseline for Diff view.
// ReadFile 经符号链接越界检查后读取项目内单个文件并探测其原始编码，同时按相同编码解码 Git HEAD 原文供 Diff 对比。
func (w *Workspace) ReadFile(projectID, relPath string) (FileContentDTO, error) {
	return w.readFileInternal(projectID, relPath, "")
}

// ReadFileWithEncoding re-reads a confined project file using an explicitly chosen lossless encoding.
// ReadFileWithEncoding 按用户显式指定的编码重新解码项目内文件，供 PRO 编辑器「以其他编码重新打开」使用。
func (w *Workspace) ReadFileWithEncoding(projectID, relPath, encoding string) (FileContentDTO, error) {
	if _, err := tool.ParseEncoding(encoding); err != nil {
		return FileContentDTO{}, formatBoundaryError(w.router, locale.NewError(
			locale.SurfaceDesktop,
			"desktop.err.unsupported_encoding",
			locale.NewArg("encoding", encoding),
		))
	}
	return w.readFileInternal(projectID, relPath, encoding)
}

// readFileInternal implements confined file reading with auto-detection or explicit encoding override.
// readFileInternal 实现受沙箱约束的文件读取，支持自动编码探测或显式指定编码重解码。
func (w *Workspace) readFileInternal(projectID, relPath, forcedEncoding string) (FileContentDTO, error) {
	root, err := w.projectPath(projectID)
	if err != nil {
		return FileContentDTO{}, err
	}
	absTarget, cleanRel, err := w.confineExistingPath(root, relPath)
	if err != nil {
		return FileContentDTO{}, err
	}
	info, err := os.Stat(absTarget)
	if err != nil {
		return FileContentDTO{}, err
	}
	if info.IsDir() {
		return FileContentDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.target_is_dir", locale.NewArg("path", cleanRel)))
	}
	if info.Size() > maxReadFileBytes {
		return FileContentDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.file_too_large", locale.NewArg("path", cleanRel)))
	}
	raw, err := os.ReadFile(absTarget)
	if err != nil {
		return FileContentDTO{}, err
	}

	var decoded tool.DecodedText
	if strings.TrimSpace(forcedEncoding) != "" {
		enc, pErr := tool.ParseEncoding(forcedEncoding)
		if pErr != nil {
			return FileContentDTO{}, formatBoundaryError(w.router, locale.NewError(
				locale.SurfaceDesktop,
				"desktop.err.unsupported_encoding",
				locale.NewArg("encoding", forcedEncoding),
			))
		}
		if dec, dErr := tool.DecodeWithEncoding(raw, enc); dErr == nil {
			decoded = dec
		} else {
			return FileContentDTO{
				Path:     cleanRel,
				Name:     filepath.Base(absTarget),
				Lang:     detectFileLang(absTarget),
				ReadOnly: true,
				IsBinary: true,
			}, nil
		}
	} else {
		decoded = tool.DetectAndDecode(raw, absTarget, w.customTextExtensions()...)
	}

	if decoded.IsBinary {
		return FileContentDTO{
			Path:     cleanRel,
			Name:     filepath.Base(absTarget),
			Lang:     detectFileLang(absTarget),
			ReadOnly: true,
			IsBinary: true,
		}, nil
	}

	sum := sha256.Sum256(raw)
	orig := decoded.Content
	if headRaw, hasHead := readGitHeadBytes(root, cleanRel); hasHead {
		if headDec, dErr := tool.DecodeWithEncoding(headRaw, decoded.Encoding); dErr == nil {
			orig = headDec.Content
		} else if autoHead := tool.DetectAndDecode(headRaw, absTarget, w.customTextExtensions()...); !autoHead.IsBinary {
			orig = autoHead.Content
		}
	}
	return FileContentDTO{
		Path:            cleanRel,
		Name:            filepath.Base(absTarget),
		Lang:            detectFileLang(absTarget),
		Content:         decoded.Content,
		OriginalContent: orig,
		Hash:            hex.EncodeToString(sum[:]),
		Encoding:        string(decoded.Encoding),
		HasBOM:          decoded.HasBOM,
		ReadOnly:        false,
		IsBinary:        false,
	}, nil
}

// customTextExtensions reads user-registered extra editable file extensions from Settings -> Coding if present.
// customTextExtensions 从 settings.json 的 Coding 自定义扩展名中读取用户放行的额外可编辑文本后缀。
func (w *Workspace) customTextExtensions() []string {
	if w.local == nil {
		return nil
	}
	var sec struct {
		Prefs struct {
			Coding struct {
				CustomLanguages []CustomCodeLanguageDTO `json:"customLanguages"`
			} `json:"coding"`
		} `json:"prefs"`
	}
	if ok, err := core.LoadSettingsSection(w.local.SettingsFile(), DesktopSettingsSectionKey, &sec); err != nil || !ok {
		return nil
	}
	var out []string
	for _, langCfg := range sec.Prefs.Coding.CustomLanguages {
		for _, ext := range langCfg.Extensions {
			if clean := strings.TrimSpace(ext); clean != "" {
				out = append(out, clean)
			}
		}
	}
	return out
}

// ReadBinaryFile reads a confined project file (Office, PDF, image, Markdown, or text) up to 24 MiB for rich right-panel previewing.
// ReadBinaryFile 在严格项目沙箱内读取二进制或文档文件（支持 Word/Excel/PPT/PDF/图片/Markdown，上限 24 MiB）。
func (w *Workspace) ReadBinaryFile(projectID, relPath string) (BinaryFileDTO, error) {
	root, err := w.projectPath(projectID)
	if err != nil {
		return BinaryFileDTO{}, err
	}
	absTarget, cleanRel, err := w.confineExistingPath(root, relPath)
	if err != nil {
		return BinaryFileDTO{}, err
	}
	return readPreviewFilePayload(absTarget, cleanRel)
}

// ReadChatLinkFile reads an existing local file explicitly clicked by the user from a chat link for read-only right-panel preview,
// resolving symlinks and hard-blocking sensitive credential/key/auth paths regardless of extension.
// ReadChatLinkFile 为用户在聊天区主动点击的本地文件链接提供只读右侧栏预览，先解析符号链接并严格拦截密钥/凭据/授权目录与敏感文件。
func (w *Workspace) ReadChatLinkFile(absPath string) (BinaryFileDTO, error) {
	clean := filepath.Clean(strings.TrimSpace(absPath))
	if clean == "" || !filepath.IsAbs(clean) {
		return BinaryFileDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_project"))
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return BinaryFileDTO{}, err
	}
	resolved = filepath.Clean(resolved)
	if w.isSensitivePreviewPath(resolved) {
		return BinaryFileDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_project"))
	}
	return readPreviewFilePayload(resolved, clean)
}

// isSensitivePreviewPath reports whether resolved targets a credential directory, auth store, system secret hive, or well-known secret file.
// isSensitivePreviewPath 判断解析后的真实路径是否命中凭据目录、应用授权库、系统安全配置或常见密钥文件，命中即强制拒绝读取。
func (w *Workspace) isSensitivePreviewPath(resolved string) bool {
	return isSensitiveLocalPath(w.local, resolved)
}

// isSensitiveLocalPath reports whether resolved targets a credential directory, DataLocal auth/log store, or well-known secret file.
// isSensitiveLocalPath 独立判断路径是否命中凭据目录、DataLocal 敏感区或常见密钥文件，供 Workspace 预览与 Window.OpenLocalPath 共享拦截。
func isSensitiveLocalPath(local *core.DataLocal, resolved string) bool {
	lowerSlash := strings.ToLower(filepath.ToSlash(resolved))
	lowerDirSlash := strings.TrimRight(lowerSlash, "/") + "/"
	for _, denied := range []string{
		"/.ssh/",
		"/.aws/",
		"/.gnupg/",
		"/.kube/",
		"/.azure/",
		"/.docker/",
		"/.config/gcloud/",
		"/microsoft/credentials/",
		"/microsoft/protect/",
		"/windows/system32/config/",
	} {
		if strings.Contains(lowerDirSlash, denied) {
			return true
		}
	}
	if local != nil {
		denyUnder := func(dir string) bool {
			if strings.TrimSpace(dir) == "" {
				return false
			}
			if realDir, err := filepath.EvalSymlinks(dir); err == nil {
				if pathWithinRoot(resolved, realDir) {
					return true
				}
			}
			return pathWithinRoot(resolved, dir)
		}
		if denyUnder(local.AuthDir()) || denyUnder(local.LogDir()) || denyUnder(filepath.Join(local.Root(), "chatgpt")) {
			return true
		}
		// Block direct chat-link reads of settings.json, legacy Phase 1 root credential files, and per-session hot_cache.json
		// outside <DataRoot>/workspace/ so user files like .vscode/settings.json inside the default project remain accessible.
		if denyUnder(local.Root()) && !denyUnder(local.WorkspaceRootDir()) {
			base := strings.ToLower(filepath.Base(resolved))
			switch base {
			case "settings.json", "master.key", "hot_cache.json", "providers.json", "models.json", "grok.json":
				return true
			}
		}
	}
	base := strings.ToLower(filepath.Base(resolved))
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return true
	}
	switch base {
	case "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", ".netrc", ".npmrc", ".pypirc",
		".git-credentials", "terraform.tfstate", "terraform.tfstate.backup",
		"credentials.json", "auth.json", "secrets.json", "secret.json", "token.json", "master.key":
		return true
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".pem", ".key", ".p12", ".pfx", ".jks", ".kdbx", ".ppk":
		return true
	}
	return false
}

// ReadPickedFile reads a user-picked file from Window.PickFile or a verified safe local image under mounted projects, DataLocal cache/memory, temp dir, or local agent artifact directories.
// ReadPickedFile 读取经 PickFile 白名单授权的本地文件，或位于安全目录（已挂载项目、缓存/记忆、系统临时目录及本机代理产物目录）且通过魔数校验的纯图片文件，绝不放行任意非图片路径。
func (w *Workspace) ReadPickedFile(absPath string) (BinaryFileDTO, error) {
	clean := filepath.Clean(strings.TrimSpace(absPath))
	w.mu.Lock()
	allowed := w.pickedPaths != nil && w.pickedPaths[strings.ToLower(clean)]
	w.mu.Unlock()
	if !allowed && !w.isSafeLocalPreviewImage(clean) {
		return BinaryFileDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_project"))
	}
	return readPreviewFilePayload(clean, clean)
}

// isSafeLocalPreviewImage validates that clean points to an existing raster image file (verified by extension + MIME magic bytes) inside safe local directories.
// isSafeLocalPreviewImage 严格校验目标路径为安全目录内的真实光栅图片（同时检查扩展名、符号链接归位、大小上限与文件头魔数），供聊天区 Markdown 图片安全渲染。
func (w *Workspace) isSafeLocalPreviewImage(clean string) bool {
	if clean == "" {
		return false
	}
	ext := strings.ToLower(filepath.Ext(clean))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico":
	default:
		return false
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return false
	}
	resolved = filepath.Clean(resolved)
	info, err := os.Stat(resolved)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxReadBinaryBytes {
		return false
	}

	// Never permit reads inside auth/, log/, or credential directories regardless of extension.
	if isSensitiveLocalPath(w.local, resolved) {
		return false
	}

	inAllowedRoot := false
	var candidateRoots []string
	if w.local != nil {
		candidateRoots = append(candidateRoots, w.local.CacheDir(), w.local.MemoryRootDir(), w.local.DefaultWorkspaceDir())
	}
	if tmpDir := strings.TrimSpace(os.TempDir()); tmpDir != "" {
		candidateRoots = append(candidateRoots, tmpDir)
	}
	if homeDir, err := os.UserHomeDir(); err == nil && strings.TrimSpace(homeDir) != "" {
		candidateRoots = append(
			candidateRoots,
			filepath.Join(homeDir, ".gemini", "antigravity", "brain"),
			filepath.Join(homeDir, ".gemini", "antigravity-cli", "brain"),
			filepath.Join(homeDir, ".gemini", "tmp"),
		)
		for _, agentDir := range []string{".codex", ".claude", ".devin", ".factory"} {
			candidateRoots = append(candidateRoots, filepath.Join(homeDir, agentDir))
		}
	}
	if projs, err := w.ListProjects(); err == nil {
		for _, p := range projs {
			if strings.TrimSpace(p.LocalPath) != "" {
				candidateRoots = append(candidateRoots, p.LocalPath)
			}
		}
	}
	for _, root := range candidateRoots {
		if root == "" {
			continue
		}
		if evalRoot, err := filepath.EvalSymlinks(root); err == nil {
			if pathWithinRoot(resolved, evalRoot) {
				inAllowedRoot = true
				break
			}
		}
		if pathWithinRoot(resolved, root) {
			inAllowedRoot = true
			break
		}
	}
	if !inAllowedRoot {
		return false
	}

	// Verify file magic bytes actually match a raster image format (blocks disguised non-image secrets).
	f, err := os.Open(resolved)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var head [512]byte
	n, err := f.Read(head[:])
	if err != nil && err != io.EOF {
		return false
	}
	if n == 0 {
		return false
	}
	mime := strings.ToLower(http.DetectContentType(head[:n]))
	return strings.HasPrefix(mime, "image/")
}

// pathWithinRoot reports whether target resides equal to or strictly inside root (case-insensitive on Windows).
// pathWithinRoot 判断目标路径是否严格落在指定根目录之内（自动兼容 Windows 路径大小写）。
func pathWithinRoot(target, root string) bool {
	cTarget := filepath.Clean(target)
	cRoot := filepath.Clean(root)
	rel, err := filepath.Rel(cRoot, cTarget)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !filepath.IsAbs(rel)
}

// readPreviewFilePayload loads absTarget (capped at 24 MiB) and classifies its preview kind and MIME type.
// readPreviewFilePayload 读取目标预览文件（上限 24 MiB）并分类返回预览类型、MIME 与文本/base64 载荷。
func readPreviewFilePayload(absTarget, displayPath string) (BinaryFileDTO, error) {
	info, err := os.Stat(absTarget)
	if err != nil {
		return BinaryFileDTO{}, err
	}
	if info.IsDir() {
		return BinaryFileDTO{}, fmt.Errorf("target is a directory: %s", displayPath)
	}
	if info.Size() > maxReadBinaryBytes {
		return BinaryFileDTO{}, fmt.Errorf("file exceeds 24 MiB preview limit: %s", displayPath)
	}
	raw, err := os.ReadFile(absTarget)
	if err != nil {
		return BinaryFileDTO{}, err
	}
	name := filepath.Base(absTarget)
	ext := strings.ToLower(filepath.Ext(name))
	kind, mime, isBinary := classifyPreviewFile(ext)
	dto := BinaryFileDTO{
		Path:      displayPath,
		Name:      name,
		Ext:       ext,
		Kind:      kind,
		Mime:      mime,
		SizeBytes: info.Size(),
	}
	if isBinary {
		dto.Base64 = base64.StdEncoding.EncodeToString(raw)
	} else {
		if decoded := tool.DetectAndDecode(raw, absTarget); !decoded.IsBinary {
			dto.Text = decoded.Content
		} else {
			dto.Text = string(raw)
		}
	}
	return dto, nil
}

// classifyPreviewFile maps a lowercase file extension to right-panel preview kind, MIME type, and binary encoding flag.
// classifyPreviewFile 按文件扩展名映射右侧栏预览类别（word/sheet/slides/pdf/image/markdown/code）、MIME 与是否二进制编码。
func classifyPreviewFile(ext string) (kind, mime string, isBinary bool) {
	switch ext {
	case ".docx":
		return "word", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", true
	case ".xlsx":
		return "sheet", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", true
	case ".xls":
		return "sheet", "application/vnd.ms-excel", true
	case ".csv":
		return "sheet", "text/csv", true
	case ".pptx":
		return "slides", "application/vnd.openxmlformats-officedocument.presentationml.presentation", true
	case ".pdf":
		return "pdf", "application/pdf", true
	case ".png":
		return "image", "image/png", true
	case ".jpg", ".jpeg":
		return "image", "image/jpeg", true
	case ".gif":
		return "image", "image/gif", true
	case ".webp":
		return "image", "image/webp", true
	case ".bmp":
		return "image", "image/bmp", true
	case ".svg":
		return "image", "image/svg+xml", true
	case ".md", ".markdown", ".mdx":
		return "markdown", "text/markdown", false
	default:
		return "code", "text/plain", false
	}
}

// WriteFile atomically writes content strictly inside projectID preserving lossless encoding and returning Conflict Diff payloads on stale hashes.
// WriteFile 在严格目录越界检查下按原编码或显式目标编码无损原子保存文件，并在磁盘哈希过期时一次往返带回冲突 Diff 所需磁盘最新正文。
func (w *Workspace) WriteFile(req WriteFileReq) (FileSaveDTO, error) {
	root, err := w.projectPath(req.ProjectID)
	if err != nil {
		return FileSaveDTO{}, err
	}
	absTarget, _, err := w.confineTargetPath(root, req.RelPath)
	if err != nil {
		return FileSaveDTO{}, err
	}

	if strings.IndexByte(req.Content, 0) >= 0 {
		return FileSaveDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.binary_text_write"))
	}

	w.writeMu.Lock()
	defer w.writeMu.Unlock()

	// Preserve existing file mode bits, detect current disk encoding, reject binary overwrites, and perform fail-closed optimistic hash conflict check.
	filePerm := fs.FileMode(0o644)
	targetEnc := tool.EncodingUTF8
	preserveBOM := true
	if st, statErr := os.Stat(absTarget); statErr == nil && !st.IsDir() {
		filePerm = st.Mode().Perm()
		curRaw, rErr := os.ReadFile(absTarget)
		if rErr != nil {
			// Fail closed: never bypass binary detection or ExpectedHash conflict check when an existing file cannot be read.
			return FileSaveDTO{}, rErr
		}
		curDecoded := tool.DetectAndDecode(curRaw, absTarget, w.customTextExtensions()...)
		if curDecoded.IsBinary {
			return FileSaveDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.binary_text_write"))
		}
		if curDecoded.Encoding != "" {
			targetEnc = curDecoded.Encoding
			preserveBOM = curDecoded.HasBOM
		}
		if expected := strings.TrimSpace(req.ExpectedHash); expected != "" {
			curSum := sha256.Sum256(curRaw)
			curHash := hex.EncodeToString(curSum[:])
			if !strings.EqualFold(curHash, expected) {
				return FileSaveDTO{
					Conflict:     true,
					DiskContent:  curDecoded.Content,
					DiskHash:     curHash,
					DiskEncoding: string(curDecoded.Encoding),
				}, nil
			}
		}
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return FileSaveDTO{}, statErr
	}

	if requested := strings.TrimSpace(req.Encoding); requested != "" {
		parsed, pErr := tool.ParseEncoding(requested)
		if pErr != nil {
			return FileSaveDTO{}, formatBoundaryError(w.router, locale.NewError(
				locale.SurfaceDesktop,
				"desktop.err.unsupported_encoding",
				locale.NewArg("encoding", requested),
			))
		}
		if parsed != targetEnc {
			preserveBOM = parsed == tool.EncodingUTF8BOM || parsed == tool.EncodingUTF16LE || parsed == tool.EncodingUTF16BE
		}
		targetEnc = parsed
	}

	contentText := req.Content
	formatted := false
	if req.FormatGo && strings.EqualFold(filepath.Ext(absTarget), ".go") {
		if fmtBytes, fmtErr := format.Source([]byte(contentText)); fmtErr == nil {
			contentText = string(fmtBytes)
			formatted = true
		}
	}

	payload, encErr := tool.EncodeStrictWithBOM(contentText, targetEnc, preserveBOM)
	if encErr != nil {
		if errors.Is(encErr, tool.ErrUnrepresentableChar) {
			return FileSaveDTO{}, formatBoundaryError(w.router, locale.NewError(
				locale.SurfaceDesktop,
				"desktop.err.encoding_unrepresentable",
				locale.NewArg("encoding", string(targetEnc)),
			))
		}
		return FileSaveDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.binary_text_write"))
	}

	if err := os.MkdirAll(filepath.Dir(absTarget), 0o755); err != nil {
		return FileSaveDTO{}, err
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(absTarget), ".witty-*.tmp")
	if err != nil {
		return FileSaveDTO{}, err
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(payload); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return FileSaveDTO{}, err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return FileSaveDTO{}, err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return FileSaveDTO{}, err
	}
	_ = os.Chmod(tmpPath, filePerm)
	if err := os.Rename(tmpPath, absTarget); err != nil {
		_ = os.Remove(tmpPath)
		return FileSaveDTO{}, err
	}
	outSum := sha256.Sum256(payload)
	return FileSaveDTO{
		Bytes:     len(payload),
		Formatted: formatted,
		Content:   contentText,
		Hash:      hex.EncodeToString(outSum[:]),
		Encoding:  string(targetEnc),
	}, nil
}

// FormatContent formats an in-memory buffer cleanly (gofmt for .go, JSON pretty-print for .json, whitespace normalization otherwise) without writing to disk.
// FormatContent 对内存中的文件内容执行无损格式化（.go 走标准库 go/format，.json 走标准库缩进美化，其余规范换行与行尾空白），不强制落盘。
func (w *Workspace) FormatContent(req FormatContentReq) FormatContentDTO {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(req.Path)))
	raw := req.Content

	switch ext {
	case ".go":
		formatted, err := format.Source([]byte(raw))
		if err != nil {
			return FormatContentDTO{
				Content:   raw,
				Formatted: false,
				Changed:   false,
				Engine:    "gofmt",
				Error:     err.Error(),
			}
		}
		out := strings.TrimRight(string(formatted), "\n")
		return FormatContentDTO{
			Content:   out,
			Formatted: true,
			Changed:   out != raw,
			Engine:    "gofmt",
		}
	case ".json":
		var buf bytes.Buffer
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return FormatContentDTO{Content: "", Formatted: true, Changed: raw != "", Engine: "json"}
		}
		if err := json.Indent(&buf, []byte(trimmed), "", "  "); err != nil {
			return FormatContentDTO{
				Content:   raw,
				Formatted: false,
				Changed:   false,
				Engine:    "json",
				Error:     err.Error(),
			}
		}
		out := strings.TrimRight(buf.String(), "\n")
		return FormatContentDTO{
			Content:   out,
			Formatted: true,
			Changed:   out != raw,
			Engine:    "json",
		}
	case ".md", ".markdown", ".mdx", ".patch", ".diff":
		// Preserve semantic trailing spaces (Markdown hard breaks / unified diff context lines) untouched.
		return FormatContentDTO{
			Content:   raw,
			Formatted: true,
			Changed:   false,
			Engine:    "preserve",
		}
	default:
		out := normalizeTextWhitespace(raw)
		return FormatContentDTO{
			Content:   out,
			Formatted: true,
			Changed:   out != raw,
			Engine:    "whitespace",
		}
	}
}

// normalizeTextWhitespace strips trailing spaces/tabs while preserving original line endings (CRLF vs LF) and intentional blank lines.
// normalizeTextWhitespace 仅清理行尾多余空白，完整保留原文件换行风格（CRLF/LF）及有意留白，绝不破坏 diff 或结构空行。
func normalizeTextWhitespace(raw string) string {
	if raw == "" {
		return ""
	}
	eol := "\n"
	if strings.Contains(raw, "\r\n") {
		eol = "\r\n"
	}
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	for i, ln := range lines {
		lines[i] = strings.TrimRight(ln, " \t")
	}
	return strings.Join(lines, eol)
}

// CreateEntry creates a new empty file or directory strictly inside projectID.
// CreateEntry 在严格路径隔离校验后于项目目录内新建空文件或子目录。
func (w *Workspace) CreateEntry(req CreateEntryReq) (FileTreeNodeDTO, error) {
	root, err := w.projectPath(req.ProjectID)
	if err != nil {
		return FileTreeNodeDTO{}, err
	}
	absTarget, cleanRel, err := w.confineTargetPath(root, req.RelPath)
	if err != nil {
		return FileTreeNodeDTO{}, err
	}

	if strings.EqualFold(strings.TrimSpace(req.Kind), "folder") {
		if err := os.MkdirAll(absTarget, 0o755); err != nil {
			return FileTreeNodeDTO{}, err
		}
		return FileTreeNodeDTO{
			Path: cleanRel,
			Name: filepath.Base(absTarget),
			Kind: "folder",
			Lang: "markdown",
		}, nil
	}

	if err := os.MkdirAll(filepath.Dir(absTarget), 0o755); err != nil {
		return FileTreeNodeDTO{}, err
	}
	f, openErr := os.OpenFile(absTarget, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if openErr != nil {
		if !errors.Is(openErr, os.ErrExist) {
			return FileTreeNodeDTO{}, openErr
		}
	} else {
		_ = f.Close()
	}
	return FileTreeNodeDTO{
		Path: cleanRel,
		Name: filepath.Base(absTarget),
		Kind: "file",
		Lang: detectFileLang(absTarget),
	}, nil
}

// confineExistingPath verifies that relPath resolves (after EvalSymlinks) strictly inside root.
// confineExistingPath 校验已存在目标路径（解析符号链接后）严格落在项目根目录内部。
func (w *Workspace) confineExistingPath(root, relPath string) (string, string, error) {
	absTarget, cleanRel, err := w.confineTargetPath(root, relPath)
	if err != nil {
		return "", "", err
	}
	realTarget, err := filepath.EvalSymlinks(absTarget)
	if err != nil {
		return "", "", err
	}
	if !isPathWithinRoot(root, realTarget) {
		return "", "", formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_project"))
	}
	return realTarget, cleanRel, nil
}

// windowsReservedDeviceNames lists Windows DOS device names refused in relative workspace paths to prevent device-file hangs or escapes.
// windowsReservedDeviceNames 列出 Windows 保留设备名，防止相对路径创建或写入 CON/NUL/COM1 等特殊设备文件。
var windowsReservedDeviceNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// hasInvalidWindowsPathSegment rejects NTFS Alternate Data Streams (':') and reserved DOS device names in any relative path segment.
// hasInvalidWindowsPathSegment 拦截含冒号（Windows NTFS 备用数据流 ADS）或保留设备名的路径段。
func hasInvalidWindowsPathSegment(slashRel string) bool {
	for _, seg := range strings.Split(slashRel, "/") {
		if seg == "" || seg == "." {
			continue
		}
		if strings.ContainsRune(seg, ':') || strings.IndexByte(seg, 0) >= 0 {
			return true
		}
		stem := seg
		if dot := strings.IndexByte(stem, '.'); dot >= 0 {
			stem = stem[:dot]
		}
		stem = strings.ToUpper(strings.TrimRight(stem, " "))
		if windowsReservedDeviceNames[stem] {
			return true
		}
	}
	return false
}

// confineTargetPath validates relPath (for existing or new files) against traversal, NTFS ADS, reserved device names, and escaping parent symlinks.
// confineTargetPath 校验相对路径无越界跳出、无 NTFS ADS 与保留设备名，且最近已存在父目录经 EvalSymlinks 后仍严格位于项目根目录内。
func (w *Workspace) confineTargetPath(root, relPath string) (string, string, error) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	if trimmed == "" || strings.HasPrefix(trimmed, "/") || filepath.IsAbs(trimmed) || filepath.VolumeName(trimmed) != "" || hasInvalidWindowsPathSegment(trimmed) {
		return "", "", formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_project"))
	}
	joined := filepath.Clean(filepath.Join(root, filepath.FromSlash(trimmed)))
	if !isPathWithinRoot(root, joined) {
		return "", "", formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_project"))
	}

	// Walk up to the nearest existing ancestor and verify its resolved real path stays inside root.
	probe := joined
	for {
		if _, err := os.Lstat(probe); err == nil {
			realProbe, evalErr := filepath.EvalSymlinks(probe)
			if evalErr != nil || !isPathWithinRoot(root, realProbe) {
				return "", "", formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_project"))
			}
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return "", "", formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_project"))
		}
		probe = parent
	}

	rel, err := filepath.Rel(root, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", "", formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_project"))
	}
	return joined, filepath.ToSlash(rel), nil
}

//endregion -----------------------------------------------------------------
// region Helpers -----------------------------------------------------------

// isPathWithinRoot checks whether candidate equals root or resides strictly beneath root.
// isPathWithinRoot 判断候选绝对路径是否等于或严格位于根目录之下。
func isPathWithinRoot(root, candidate string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(candidate))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

// detectFileLang maps file extensions to frontend Shiki/CodeMirror language tags.
// detectFileLang 按文件扩展名映射前端编辑器与代码高亮语言标识。
func detectFileLang(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "go"
	case ".sql":
		return "sql"
	case ".ts", ".tsx":
		return "typescript"
	case ".js", ".jsx":
		return "javascript"
	case ".json":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	case ".py":
		return "python"
	case ".rs":
		return "rust"
	case ".sh", ".bash":
		return "bash"
	case ".css":
		return "css"
	case ".html":
		return "html"
	default:
		return "markdown"
	}
}

// readGitHeadBytes reads raw bytes of a file at git HEAD via git show for same-encoding diff baseline comparison.
// readGitHeadBytes 通过 git show 读取文件的 HEAD 原始字节流供按同编码解码后进行 Diff 对比（未追踪或非 Git 目录时返回 false）。
func readGitHeadBytes(dir, slashRel string) ([]byte, bool) {
	if findGitDir(dir) == "" {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "show", "HEAD:./"+slashRel)
	tool.HideConsoleWindow(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, false
	}
	return out.Bytes(), true
}

//endregion -----------------------------------------------------------------
