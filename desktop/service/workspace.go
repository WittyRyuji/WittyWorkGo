/*
    WITTYCODE APPLICATION

	WorkspaceService: mounted project catalog, confined file tree, PRO direct-edit atomic save + go/format, and Git HEAD diff base

    File    : desktop/service/workspace.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 20:18
	Note	: Enforces strict filepath.EvalSymlinks prefix confinement inside mounted project roots; never deletes user files on RemoveProject.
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
	"sync"
	"time"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/core/tool"
)

// region Constants ---------------------------------------------------------

// Safety limits for WorkspaceService file browsing and PRO editor reads.
// WorkspaceService 文件树扫描深度、数量与单文件读取体积上限常量。
const (
	defaultListDepth   = 4
	maxListEntries     = 600
	maxReadFileBytes   = 4 * 1024 * 1024
	maxReadBinaryBytes = 24 * 1024 * 1024
	gitCommandTimeout  = 3 * time.Second
)

// ignoredDirNames lists heavy/VCS folders skipped during lightweight sidebar project scans.
// ignoredDirNames 列出左侧轻量文件树扫描时自动跳过的版本库与构建缓存目录。
var ignoredDirNames = map[string]bool{
	".git":         true,
	"node_modules": true,
	"dist":         true,
	".venv":        true,
	"__pycache__":  true,
	"vendor":       true,
}

//endregion -----------------------------------------------------------------
// region DTOs --------------------------------------------------------------

// ProjectDTO represents one mounted physical project folder in the sidebar.
// ProjectDTO 表示左侧项目栏中的单个已挂载物理项目目录。
type ProjectDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	LocalPath string `json:"path"`
	Branch    string `json:"branch"`
	Exists    bool   `json:"exists"`
}

// WorkspaceDTO represents one logical workspace along with its mounted physical projects.
// WorkspaceDTO 表示包含已挂载物理项目列表的单个逻辑工作区。
type WorkspaceDTO struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Projects  []ProjectDTO `json:"projects"`
	CreatedAt int64        `json:"createdAt"`
	UpdatedAt int64        `json:"updatedAt"`
}

// AddProjectReq carries target workspace ID, physical directory path, and optional directory creation flag.
// AddProjectReq 承载挂载或真实新建物理项目目录所需的目标工作区 ID、目录路径与自动建目录开关。
type AddProjectReq struct {
	WorkspaceID     string `json:"workspaceId"`
	LocalPath       string `json:"localPath"`
	CreateIfMissing bool   `json:"createIfMissing"`
}

// FileTreeNodeDTO describes one file or folder entry inside a mounted project.
// FileTreeNodeDTO 描述已挂载项目内的单个文件或文件夹树节点。
type FileTreeNodeDTO struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Lang   string `json:"lang"`
	Added  int    `json:"added,omitempty"`
	Remove int    `json:"removed,omitempty"`
}

// FileContentDTO returns current disk content plus optional Git HEAD baseline for PRO Edit/Diff views.
// FileContentDTO 返回文件当前磁盘内容及可选 Git HEAD 基线文本，供 PRO 编辑与 Diff 对比使用。
type FileContentDTO struct {
	Path            string `json:"path"`
	Name            string `json:"name"`
	Lang            string `json:"lang"`
	Content         string `json:"content"`
	OriginalContent string `json:"originalContent"`
	Hash            string `json:"hash,omitempty"`
	Encoding        string `json:"encoding,omitempty"`
	HasBOM          bool   `json:"hasBom,omitempty"`
	ReadOnly        bool   `json:"readOnly"`
	IsBinary        bool   `json:"isBinary,omitempty"`
}

// BinaryFileDTO returns a confined project file or user-picked document encoded as base64 (or UTF-8 text) for rich right-panel previewers.
// BinaryFileDTO 返回经沙箱或用户显式选框授权的文件二进制（base64）或文本内容，供右侧栏 Word/Excel/PPT/PDF/图片/Markdown 预览器使用。
type BinaryFileDTO struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Ext       string `json:"ext"`
	Kind      string `json:"kind"`
	Mime      string `json:"mime"`
	SizeBytes int64  `json:"sizeBytes"`
	Base64    string `json:"base64,omitempty"`
	Text      string `json:"text,omitempty"`
}

// WriteFileReq carries PRO editor save inputs for Workspace.WriteFile.
// WriteFileReq 承载 PRO 模式直接保存文件时的项目 ID、相对路径、正文、可选冲突校验哈希及 gofmt 开关。
type WriteFileReq struct {
	ProjectID    string `json:"projectId"`
	RelPath      string `json:"relPath"`
	Content      string `json:"content"`
	ExpectedHash string `json:"expectedHash,omitempty"`
	Encoding     string `json:"encoding,omitempty"`
	FormatGo     bool   `json:"formatGo"`
}

// FileSaveDTO confirms an atomic PRO file save, or returns a single-round-trip Conflict Diff payload when disk bytes changed.
// FileSaveDTO 返回原子写盘结果、编码与最新 SHA-256 哈希；若磁盘被外部修改，则返回 Conflict=true 及磁盘最新正文与编码供 Diff 解决框使用。
type FileSaveDTO struct {
	Bytes        int    `json:"bytes"`
	Formatted    bool   `json:"formatted"`
	Content      string `json:"content"`
	Hash         string `json:"hash,omitempty"`
	Encoding     string `json:"encoding,omitempty"`
	Conflict     bool   `json:"conflict,omitempty"`
	DiskContent  string `json:"diskContent,omitempty"`
	DiskHash     string `json:"diskHash,omitempty"`
	DiskEncoding string `json:"diskEncoding,omitempty"`
}

// FormatContentReq carries an in-memory file path and buffer content for non-destructive formatting.
// FormatContentReq 承载内存编辑器的文件路径与正文内容，用于无损格式化而不强制落盘。
type FormatContentReq struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// FormatContentDTO reports the formatted buffer, whether bytes changed, the engine used, and any syntax error.
// FormatContentDTO 返回格式化后的正文、是否发生变更、使用的引擎名称及可选语法错误提示。
type FormatContentDTO struct {
	Content   string `json:"content"`
	Formatted bool   `json:"formatted"`
	Changed   bool   `json:"changed"`
	Engine    string `json:"engine"`
	Error     string `json:"error,omitempty"`
}

// CreateEntryReq requests creating a new file or folder via sidebar right-click menu.
// CreateEntryReq 承载侧栏右键新建文件或文件夹的请求参数。
type CreateEntryReq struct {
	ProjectID string `json:"projectId"`
	RelPath   string `json:"relPath"`
	Kind      string `json:"kind"`
}

//endregion -----------------------------------------------------------------
// region Workspace Service -------------------------------------------------

// branchCacheEntry caches one project's detected Git branch with a short TTL to avoid spawning git on every poll.
// branchCacheEntry 短周期缓存单个项目的 Git 分支名，避免高频文件操作重复拉起 git 子进程。
type branchCacheEntry struct {
	branch string
	at     time.Time
}

// Workspace manages workspace.json, project/<pid>/meta.json, and strictly confined local file IO.
// Workspace 管理 workspace.json、项目元数据与严格受项目目录沙箱约束的本地文件读写。
type Workspace struct {
	local       *core.DataLocal
	router      *locale.Router
	delegate    WindowDelegate
	mu          sync.Mutex
	writeMu     sync.Mutex
	pickedPaths map[string]bool
	pickedDirs  map[string]bool
	branchCache map[string]branchCacheEntry
}

// NewWorkspace constructs a Workspace service bound to local and router.
// NewWorkspace 构造绑定 DataLocal 与多语言路由器的 Workspace 服务。
func NewWorkspace(local *core.DataLocal, router *locale.Router) *Workspace {
	return &Workspace{
		local:       local,
		router:      router,
		pickedPaths: make(map[string]bool),
		pickedDirs:  make(map[string]bool),
		branchCache: make(map[string]branchCacheEntry),
	}
}

// setWindowDelegate attaches the OS WindowDelegate for native path authorization confirmations (package-internal).
// setWindowDelegate 注入操作系统窗口委托以弹出原生路径确认对话框（仅包内调用，绝不暴露给前端 JS）。
func (w *Workspace) setWindowDelegate(del WindowDelegate) {
	w.mu.Lock()
	w.delegate = del
	w.mu.Unlock()
}

// confirmExternalDir asks the OS user via native confirmation dialog to authorize mounting an unpicked directory path.
// confirmExternalDir 通过操作系统原生确认弹窗向用户请求授权挂载手填目录路径，无头或取消时严格 Fail-Closed 拒绝。
func (w *Workspace) confirmExternalDir(ctx context.Context, absPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	del := w.delegate
	w.mu.Unlock()
	if del == nil {
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.path_outside_workspace"))
	}
	title := formatLocalizedString(w.router, "desktop.confirm.add_project_title")
	body := formatLocalizedString(w.router, "desktop.confirm.add_project_body", locale.NewArg("path", absPath))
	ok, err := del.ConfirmAction(ctx, title, body)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.confirm_unavailable"))
	}
	if !ok {
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.action_cancelled"))
	}
	return nil
}

// allowPickedPath records a file path explicitly chosen by the user via the OS native file dialog for ReadPickedFile.
// allowPickedPath 记录用户通过系统原生文件对话框显式选中的文件路径（包内专用，绝不暴露给前端 Wails JS）。
func (w *Workspace) allowPickedPath(absPath string) {
	clean := filepath.Clean(strings.TrimSpace(absPath))
	if clean == "" || clean == "." {
		return
	}
	w.mu.Lock()
	if w.pickedPaths == nil {
		w.pickedPaths = make(map[string]bool)
	}
	w.pickedPaths[strings.ToLower(clean)] = true
	w.mu.Unlock()
}

// allowPickedDir records a directory explicitly chosen by the user via the OS native directory picker for AddProject.
// allowPickedDir 记录用户通过系统原生目录对话框显式选中的目录路径，仅允许白名单目录挂载为项目。
func (w *Workspace) allowPickedDir(absPath string) {
	clean := filepath.Clean(strings.TrimSpace(absPath))
	if clean == "" || clean == "." {
		return
	}
	if abs, err := filepath.Abs(clean); err == nil {
		clean = filepath.Clean(abs)
	}
	w.mu.Lock()
	if w.pickedDirs == nil {
		w.pickedDirs = make(map[string]bool)
	}
	w.pickedDirs[strings.ToLower(clean)] = true
	w.mu.Unlock()
}

// isPickedDirLocked reports whether absPath (or its immediate parent when createIfMissing is true) was authorized via PickDirectory.
// isPickedDirLocked 判断目录路径（或新建子目录场景下的直接父目录）是否已经过原生目录对话框授权。
func (w *Workspace) isPickedDirLocked(absPath string, createIfMissing bool) bool {
	if w.pickedDirs[strings.ToLower(absPath)] {
		return true
	}
	if createIfMissing {
		parent := filepath.Clean(filepath.Dir(absPath))
		if parent != absPath && w.pickedDirs[strings.ToLower(parent)] {
			return true
		}
	}
	return false
}

// ListWorkspaces returns all logical workspaces with their hydrated project lists (initializing a Default workspace when empty).
// ListWorkspaces 返回全部逻辑工作区及其已挂载物理项目列表（首次为空时自动初始化 Default 工作区）。
func (w *Workspace) ListWorkspaces() ([]WorkspaceDTO, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	doc, err := w.ensureWorkspacesLocked()
	if err != nil {
		return nil, err
	}
	out := make([]WorkspaceDTO, 0, len(doc.Workspaces))
	for _, entry := range doc.Workspaces {
		projects := make([]ProjectDTO, 0, len(entry.Projects))
		seen := make(map[core.ProjectID]bool, len(entry.Projects))
		for _, pid := range entry.Projects {
			if seen[pid] {
				continue
			}
			seen[pid] = true
			if dto, ok := w.hydrateProjectLocked(pid); ok {
				projects = append(projects, dto)
			}
		}
		out = append(out, WorkspaceDTO{
			ID:        string(entry.ID),
			Name:      entry.Name,
			Projects:  projects,
			CreatedAt: entry.CreatedAt,
			UpdatedAt: entry.UpdatedAt,
		})
	}
	return out, nil
}

// CreateWorkspace creates and persists a new named logical workspace inside workspace.json.
// CreateWorkspace 在 workspace.json 中新建并持久化一个具名逻辑工作区。
func (w *Workspace) CreateWorkspace(name string) (WorkspaceDTO, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return WorkspaceDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.workspace_name_required"))
	}
	if len([]rune(cleanName)) > 80 {
		cleanName = string([]rune(cleanName)[:80])
	}

	doc, err := w.ensureWorkspacesLocked()
	if err != nil {
		return WorkspaceDTO{}, err
	}
	for _, existing := range doc.Workspaces {
		if strings.EqualFold(strings.TrimSpace(existing.Name), cleanName) {
			return WorkspaceDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.workspace_exists", locale.NewArg("name", cleanName)))
		}
	}

	wid, err := core.NewWorkspaceID()
	if err != nil {
		return WorkspaceDTO{}, err
	}
	now := time.Now().Unix()
	entry := core.WorkspaceEntry{
		ID:        wid,
		Name:      cleanName,
		Projects:  []core.ProjectID{},
		CreatedAt: now,
		UpdatedAt: now,
	}
	doc.Workspaces = append(doc.Workspaces, entry)
	if err := core.SaveWorkspaces(w.local.WorkspaceFile(), doc); err != nil {
		return WorkspaceDTO{}, err
	}
	return WorkspaceDTO{
		ID:        string(entry.ID),
		Name:      entry.Name,
		Projects:  []ProjectDTO{},
		CreatedAt: entry.CreatedAt,
		UpdatedAt: entry.UpdatedAt,
	}, nil
}

// DeleteWorkspace removes a logical workspace from workspace.json (refusing deletion of the final workspace and never deleting disk files).
// DeleteWorkspace 从 workspace.json 移除指定逻辑工作区（禁止删除最后一个工作区，且绝不删除磁盘上的任何项目文件）。
func (w *Workspace) DeleteWorkspace(workspaceID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	wid, err := core.WorkspaceIDParse(strings.TrimSpace(workspaceID))
	if err != nil {
		return err
	}
	doc, err := core.LoadWorkspaces(w.local.WorkspaceFile())
	if err != nil {
		return err
	}
	if len(doc.Workspaces) <= 1 {
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.workspace_last"))
	}
	kept := make([]core.WorkspaceEntry, 0, len(doc.Workspaces))
	removed := false
	for _, entry := range doc.Workspaces {
		if entry.ID == wid {
			removed = true
			continue
		}
		kept = append(kept, entry)
	}
	if !removed {
		return formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.workspace_not_found", locale.NewArg("id", workspaceID)))
	}
	doc.Workspaces = kept
	return core.SaveWorkspaces(w.local.WorkspaceFile(), doc)
}

// ListProjects returns all mounted projects from workspace.json hydrated with project/<pid>/meta.json.
// ListProjects 从 workspace.json 与各项目 meta.json 加载全部已挂载项目列表。
func (w *Workspace) ListProjects() ([]ProjectDTO, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.listProjectsLocked()
}

// AddProject mounts an existing local directory into the default workspace and writes project/<pid>/meta.json.
// AddProject 校验本地目录存在后挂载至默认工作区，并写入 project/<pid>/meta.json。
func (w *Workspace) AddProject(ctx context.Context, localPath string) (ProjectDTO, error) {
	return w.AddProjectToWorkspace(ctx, AddProjectReq{
		LocalPath:       localPath,
		CreateIfMissing: false,
	})
}

// AddProjectToWorkspace mounts an existing directory (or creates it on disk when CreateIfMissing is true) into the target workspace.
// AddProjectToWorkspace 将本地目录挂载至指定工作区（启用 CreateIfMissing 时真实创建磁盘项目目录），并写入项目元数据。
func (w *Workspace) AddProjectToWorkspace(ctx context.Context, req AddProjectReq) (ProjectDTO, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	trimmed := strings.TrimSpace(req.LocalPath)
	if trimmed == "" {
		return ProjectDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.project_path_required"))
	}
	absPath, err := filepath.Abs(trimmed)
	if err != nil {
		return ProjectDTO{}, err
	}
	absPath = filepath.Clean(absPath)

	w.mu.Lock()
	authorized := w.isPickedDirLocked(absPath, req.CreateIfMissing)
	w.mu.Unlock()
	if !authorized {
		// Release mutex before invoking blocking native OS confirmation dialog to avoid stalling sibling RPCs.
		if err := w.confirmExternalDir(ctx, absPath); err != nil {
			return ProjectDTO{}, err
		}
		w.allowPickedDir(absPath)
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	info, statErr := os.Stat(absPath)
	if statErr != nil {
		if req.CreateIfMissing && errors.Is(statErr, os.ErrNotExist) {
			if mkErr := os.MkdirAll(absPath, 0o755); mkErr != nil {
				return ProjectDTO{}, fmt.Errorf("create project directory: %w", mkErr)
			}
			info, statErr = os.Stat(absPath)
		}
	}
	if statErr != nil || !info.IsDir() {
		return ProjectDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.project_dir_unavailable", locale.NewArg("path", absPath)))
	}

	doc, err := w.ensureWorkspacesLocked()
	if err != nil {
		return ProjectDTO{}, err
	}

	targetIdx := 0
	if trimmedWID := strings.TrimSpace(req.WorkspaceID); trimmedWID != "" {
		found := false
		for i := range doc.Workspaces {
			if string(doc.Workspaces[i].ID) == trimmedWID {
				targetIdx = i
				found = true
				break
			}
		}
		if !found {
			return ProjectDTO{}, formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.workspace_not_found", locale.NewArg("id", trimmedWID)))
		}
	}

	var pid core.ProjectID
	existing, err := w.listProjectsLocked()
	if err != nil {
		return ProjectDTO{}, err
	}
	for _, p := range existing {
		if strings.EqualFold(filepath.Clean(p.LocalPath), absPath) {
			parsed, parseErr := core.ProjectIDParse(p.ID)
			if parseErr == nil {
				pid = parsed
				break
			}
		}
	}

	now := time.Now().Unix()
	name := filepath.Base(absPath)
	if pid == "" {
		newPID, idErr := core.NewProjectID()
		if idErr != nil {
			return ProjectDTO{}, idErr
		}
		pid = newPID
		meta := core.ProjectMeta{
			ID:        pid,
			Name:      name,
			LocalPath: absPath,
			UpdatedAt: now,
		}
		metaPath, metaErr := w.local.ProjectMetaFile(pid)
		if metaErr != nil {
			return ProjectDTO{}, metaErr
		}
		if saveErr := core.SaveProjectMeta(metaPath, meta); saveErr != nil {
			return ProjectDTO{}, saveErr
		}
	}

	alreadyInWS := false
	for _, cur := range doc.Workspaces[targetIdx].Projects {
		if cur == pid {
			alreadyInWS = true
			break
		}
	}
	if !alreadyInWS {
		doc.Workspaces[targetIdx].Projects = append(doc.Workspaces[targetIdx].Projects, pid)
		doc.Workspaces[targetIdx].UpdatedAt = now
		if saveErr := core.SaveWorkspaces(w.local.WorkspaceFile(), doc); saveErr != nil {
			return ProjectDTO{}, saveErr
		}
	}

	if dto, ok := w.hydrateProjectLocked(pid); ok {
		return dto, nil
	}
	return ProjectDTO{
		ID:        string(pid),
		Name:      name,
		LocalPath: absPath,
		Branch:    detectGitBranch(absPath),
		Exists:    true,
	}, nil
}

// RemoveProjectFromWorkspace unmounts projectID from a specific workspace (or all workspaces when workspaceID is empty) without deleting disk files.
// RemoveProjectFromWorkspace 仅从指定工作区解绑项目引用（workspaceID 为空时从全部工作区解绑），绝不删除磁盘文件。
func (w *Workspace) RemoveProjectFromWorkspace(workspaceID, projectID string) error {
	if strings.TrimSpace(workspaceID) == "" {
		return w.RemoveProject(projectID)
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	wid, err := core.WorkspaceIDParse(strings.TrimSpace(workspaceID))
	if err != nil {
		return err
	}
	pid, err := core.ProjectIDParse(strings.TrimSpace(projectID))
	if err != nil {
		return err
	}
	doc, err := core.LoadWorkspaces(w.local.WorkspaceFile())
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	for i := range doc.Workspaces {
		if doc.Workspaces[i].ID != wid {
			continue
		}
		kept := make([]core.ProjectID, 0, len(doc.Workspaces[i].Projects))
		for _, cur := range doc.Workspaces[i].Projects {
			if cur != pid {
				kept = append(kept, cur)
			}
		}
		doc.Workspaces[i].Projects = kept
		doc.Workspaces[i].UpdatedAt = now
	}
	return core.SaveWorkspaces(w.local.WorkspaceFile(), doc)
}

// RemoveProject unmounts projectID from workspace.json without touching any user files on disk.
// RemoveProject 仅从 workspace.json 中解绑项目引用，绝不删除磁盘上的任何用户文件。
func (w *Workspace) RemoveProject(projectID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	pid, err := core.ProjectIDParse(projectID)
	if err != nil {
		return err
	}
	doc, err := core.LoadWorkspaces(w.local.WorkspaceFile())
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	for i := range doc.Workspaces {
		kept := make([]core.ProjectID, 0, len(doc.Workspaces[i].Projects))
		for _, cur := range doc.Workspaces[i].Projects {
			if cur != pid {
				kept = append(kept, cur)
			}
		}
		doc.Workspaces[i].Projects = kept
		doc.Workspaces[i].UpdatedAt = now
	}
	return core.SaveWorkspaces(w.local.WorkspaceFile(), doc)
}

// projectPath resolves and verifies the canonical local directory root for a mounted projectID (package-internal).
// projectPath 解析并返回已挂载项目的规范化本地绝对根目录路径（包内专用，不暴露给前端 JS）。
func (w *Workspace) projectPath(projectID string) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.projectRootLocked(projectID)
}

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
	lowerSlash := strings.ToLower(filepath.ToSlash(resolved))
	for _, denied := range []string{
		"/.ssh/",
		"/.aws/",
		"/.gnupg/",
		"/.kube/",
		"/.azure/",
		"/.config/gcloud/",
		"/microsoft/credentials/",
		"/microsoft/protect/",
		"/windows/system32/config/",
	} {
		if strings.Contains(lowerSlash, denied) {
			return true
		}
	}
	if w.local != nil {
		if authRoot, err := filepath.EvalSymlinks(w.local.AuthDir()); err == nil {
			if pathWithinRoot(resolved, authRoot) {
				return true
			}
		} else if pathWithinRoot(resolved, w.local.AuthDir()) {
			return true
		}
	}
	base := strings.ToLower(filepath.Base(resolved))
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return true
	}
	switch base {
	case "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", ".netrc", ".npmrc", ".pypirc",
		"credentials.json", "auth.json", "secrets.json", "secret.json", "token.json":
		return true
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".pem", ".key", ".p12", ".pfx", ".jks", ".kdbx":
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

	// Never permit reads inside auth/ or credential directories regardless of extension.
	lowerSlash := strings.ToLower(filepath.ToSlash(resolved))
	for _, denied := range []string{"/.ssh/", "/.aws/", "/.gnupg/", "/.kube/"} {
		if strings.Contains(lowerSlash, denied) {
			return false
		}
	}
	if w.local != nil {
		if authRoot, err := filepath.EvalSymlinks(w.local.AuthDir()); err == nil {
			if pathWithinRoot(resolved, authRoot) {
				return false
			}
		} else if pathWithinRoot(resolved, w.local.AuthDir()) {
			return false
		}
	}

	inAllowedRoot := false
	var candidateRoots []string
	if w.local != nil {
		candidateRoots = append(candidateRoots, w.local.CacheDir(), w.local.MemoryRootDir())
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

// ensureWorkspacesLocked loads workspace.json and persists a Default workspace if none exist yet.
// ensureWorkspacesLocked 在持锁状态下读取 workspace.json，若尚未存在工作区则自动创建并持久化 Default 工作区。
func (w *Workspace) ensureWorkspacesLocked() (core.WorkspaceDocument, error) {
	doc, err := core.LoadWorkspaces(w.local.WorkspaceFile())
	if err != nil {
		return core.WorkspaceDocument{}, err
	}
	if len(doc.Workspaces) == 0 {
		wid, idErr := core.NewWorkspaceID()
		if idErr != nil {
			return core.WorkspaceDocument{}, idErr
		}
		now := time.Now().Unix()
		doc.Workspaces = append(doc.Workspaces, core.WorkspaceEntry{
			ID:        wid,
			Name:      "Default",
			Projects:  []core.ProjectID{},
			CreatedAt: now,
			UpdatedAt: now,
		})
		if saveErr := core.SaveWorkspaces(w.local.WorkspaceFile(), doc); saveErr != nil {
			return core.WorkspaceDocument{}, saveErr
		}
	}
	return doc, nil
}

// hydrateProjectLocked loads metadata, disk presence, and Git branch for a single project ID.
// hydrateProjectLocked 加载单个项目 ID 对应的本地路径、目录存在状态与 Git 分支信息。
func (w *Workspace) hydrateProjectLocked(pid core.ProjectID) (ProjectDTO, bool) {
	metaPath, pErr := w.local.ProjectMetaFile(pid)
	if pErr != nil {
		return ProjectDTO{}, false
	}
	meta, mErr := core.LoadProjectMeta(metaPath)
	if mErr != nil {
		return ProjectDTO{}, false
	}
	info, sErr := os.Stat(meta.LocalPath)
	exists := sErr == nil && info.IsDir()
	branch := ""
	if exists {
		branch = w.cachedGitBranchLocked(meta.LocalPath)
	}
	name := strings.TrimSpace(meta.Name)
	if name == "" && meta.LocalPath != "" {
		name = filepath.Base(meta.LocalPath)
	}
	return ProjectDTO{
		ID:        string(pid),
		Name:      name,
		LocalPath: meta.LocalPath,
		Branch:    branch,
		Exists:    exists,
	}, true
}

// listProjectsLocked loads all projects from workspace.json without re-acquiring w.mu.
// listProjectsLocked 在已持锁状态下读取全部已挂载项目摘要。
func (w *Workspace) listProjectsLocked() ([]ProjectDTO, error) {
	doc, err := core.LoadWorkspaces(w.local.WorkspaceFile())
	if err != nil {
		return nil, err
	}
	seen := make(map[core.ProjectID]bool)
	out := make([]ProjectDTO, 0)
	for _, ws := range doc.Workspaces {
		for _, pid := range ws.Projects {
			if seen[pid] {
				continue
			}
			seen[pid] = true
			if dto, ok := w.hydrateProjectLocked(pid); ok {
				out = append(out, dto)
			}
		}
	}
	return out, nil
}

// cachedGitBranchLocked returns a 5-second TTL-cached Git branch name for dir to avoid redundant subprocess spawns.
// cachedGitBranchLocked 返回 5 秒 TTL 缓存的 Git 分支名，减少侧栏刷新时的子进程开销。
func (w *Workspace) cachedGitBranchLocked(dir string) string {
	key := strings.ToLower(filepath.Clean(dir))
	if w.branchCache != nil {
		if entry, ok := w.branchCache[key]; ok && time.Since(entry.at) < 5*time.Second {
			return entry.branch
		}
	}
	br := detectGitBranch(dir)
	if w.branchCache == nil {
		w.branchCache = make(map[string]branchCacheEntry)
	}
	w.branchCache[key] = branchCacheEntry{branch: br, at: time.Now()}
	return br
}

// projectRootLocked resolves the canonical EvalSymlinks root directory for projectID directly from project/<pid>/meta.json
// without enumerating sibling projects or invoking git rev-parse.
// projectRootLocked 仅校验 projectID 归属并直接读取目标项目 meta.json，彻底消除单文件读写时的全项目 git 探测开销。
func (w *Workspace) projectRootLocked(projectID string) (string, error) {
	pid, err := core.ProjectIDParse(strings.TrimSpace(projectID))
	if err != nil {
		return "", formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.project_not_found", locale.NewArg("id", projectID)))
	}
	doc, err := core.LoadWorkspaces(w.local.WorkspaceFile())
	if err != nil {
		return "", err
	}
	mounted := false
	for _, ws := range doc.Workspaces {
		for _, candidate := range ws.Projects {
			if candidate == pid {
				mounted = true
				break
			}
		}
		if mounted {
			break
		}
	}
	if !mounted {
		return "", formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.project_not_found", locale.NewArg("id", projectID)))
	}
	metaPath, pErr := w.local.ProjectMetaFile(pid)
	if pErr != nil {
		return "", formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.project_not_found", locale.NewArg("id", projectID)))
	}
	meta, mErr := core.LoadProjectMeta(metaPath)
	if mErr != nil {
		return "", formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.project_not_found", locale.NewArg("id", projectID)))
	}
	info, sErr := os.Stat(meta.LocalPath)
	if sErr != nil || !info.IsDir() {
		return "", formatBoundaryError(w.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.project_not_found", locale.NewArg("id", projectID)))
	}
	if realRoot, evalErr := filepath.EvalSymlinks(meta.LocalPath); evalErr == nil {
		return filepath.Clean(realRoot), nil
	}
	return filepath.Clean(meta.LocalPath), nil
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

// detectGitBranch inspects the current Git branch name for dir (empty when not a Git repo).
// detectGitBranch 读取指定目录当前所在的 Git 分支名（非 Git 仓库时返回空串）。
func detectGitBranch(dir string) string {
	ctx, cancel := context.WithTimeout(context.Background(), gitCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD")
	hideConsoleWindow(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return ""
	}
	return strings.TrimSpace(out.String())
}

// readGitHeadBytes reads raw HEAD:<relPath> bytes via git show for PRO Diff comparisons (returns false when untracked or non-git).
// readGitHeadBytes 通过 git show 读取文件的 HEAD 原始字节流供按同编码解码后进行 Diff 对比（未追踪或非 Git 目录时返回 false）。
func readGitHeadBytes(dir, slashRel string) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), gitCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "show", "HEAD:./"+slashRel)
	hideConsoleWindow(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, false
	}
	return out.Bytes(), true
}

//endregion -----------------------------------------------------------------
