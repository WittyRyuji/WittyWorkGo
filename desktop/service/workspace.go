/*
    WITTYCODE APPLICATION

	WorkspaceService: mounted project and workspace catalog CRUD, picked-path authorization, and Git branch metadata cache

    File    : desktop/service/workspace.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:45
	Note	: Never deletes user files on RemoveProject; delegates confined file operations to workspace_file.go.
*/

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	if pid == core.DefaultProjectID {
		defDir := w.local.DefaultWorkspaceDir()
		if mkErr := os.MkdirAll(defDir, 0o700); mkErr != nil {
			return "", fmt.Errorf("create default workspace dir: %w", mkErr)
		}
		if realRoot, evalErr := filepath.EvalSymlinks(defDir); evalErr == nil {
			return filepath.Clean(realRoot), nil
		}
		return filepath.Clean(defDir), nil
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

// findGitDir locates the active .git metadata directory for dir (supporting nested subdirs and worktree .git files) in pure Go with zero subprocess spawn.
// findGitDir 纯 Go 逐级查找 dir 对应的 .git 元数据目录（兼容子目录与 gitdir 工作树文件），零子进程开销。
func findGitDir(dir string) string {
	cur := filepath.Clean(strings.TrimSpace(dir))
	if cur == "" || cur == "." {
		return ""
	}
	for {
		dotGit := filepath.Join(cur, ".git")
		info, err := os.Stat(dotGit)
		if err == nil {
			if info.IsDir() {
				return dotGit
			}
			// Linked worktree or submodule: `.git` is a small text file containing `gitdir: <path>`.
			if raw, rErr := os.ReadFile(dotGit); rErr == nil {
				line := strings.TrimSpace(string(raw))
				if strings.HasPrefix(strings.ToLower(line), "gitdir:") {
					target := strings.TrimSpace(line[len("gitdir:"):])
					if target != "" {
						if !filepath.IsAbs(target) {
							target = filepath.Join(cur, target)
						}
						target = filepath.Clean(target)
						if st, sErr := os.Stat(target); sErr == nil && st.IsDir() {
							return target
						}
					}
				}
			}
			return ""
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

// detectGitBranch inspects the current Git branch name for dir by reading .git/HEAD directly (<0.1ms, zero git.exe spawn for non-Git or normal repos).
// detectGitBranch 直接纯 Go 读取 .git/HEAD 获取当前 Git 分支名（非 Git 目录与常规分支零子进程、耗时 <0.1ms），仅在特殊引用格式时兜底调用 git rev-parse。
func detectGitBranch(dir string) string {
	gitDir := findGitDir(dir)
	if gitDir == "" {
		return ""
	}
	if raw, err := os.ReadFile(filepath.Join(gitDir, "HEAD")); err == nil {
		line := strings.TrimSpace(string(raw))
		if strings.HasPrefix(line, "ref: refs/heads/") {
			return strings.TrimSpace(strings.TrimPrefix(line, "ref: refs/heads/"))
		}
		if strings.HasPrefix(line, "ref: ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "ref: "))
		}
		if len(line) >= 40 && isHexString(line) {
			return "HEAD"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD")
	tool.HideConsoleWindow(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return ""
	}
	return strings.TrimSpace(out.String())
}

// isHexString reports whether s consists exclusively of ASCII hexadecimal digits (SHA-1 / SHA-256 commit hashes).
// isHexString 判断字符串是否完全由十六进制字符组成（用于识别分离 HEAD 状态的提交哈希）。
func isHexString(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
