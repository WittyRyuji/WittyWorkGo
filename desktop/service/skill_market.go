/*
    WITTYCODE APPLICATION

	Skill Market catalog fetching, SKILL.md frontmatter parsing, and confined install/uninstall lifecycle under DataLocal/cache/skill

    File    : desktop/service/skill_market.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:45
	Note	: Uses safe core/provider.HTTPClient for online GitHub skill index lookups and enforces strict cache/skill confinement.
*/

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"wittycode/core/locale"
	"wittycode/core/provider"
)

// InstallMarketSkill installs a Skill Market entry directly into DataLocal/cache/skill/<slug>/SKILL.md and returns its extension descriptor.
// InstallMarketSkill 将技能商店条目直接安装到 DataLocal/cache/skill/<slug>/SKILL.md（严格遵守六大顶层目录规范）并返回本地扩展元数据。
func (s *Settings) InstallMarketSkill(req InstallSkillReq) (LocalExtensionDTO, error) {
	if s.local == nil {
		return LocalExtensionDTO{}, fmt.Errorf("data local root is not configured")
	}
	slug := sanitizeExtID(req.Slug)
	if slug == "" || slug == "ext" {
		slug = sanitizeExtID(req.Name)
	}
	if slug == "" || strings.Contains(slug, "..") {
		return LocalExtensionDTO{}, formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.skill_invalid_slug"))
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = slug
	}
	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = "Installed from WittyWorkGo Skill Market"
	}
	skillsRoot := s.local.CacheSkillDir()
	if err := os.MkdirAll(skillsRoot, 0o755); err != nil {
		return LocalExtensionDTO{}, err
	}
	realRoot := skillsRoot
	if evalRoot, rErr := filepath.EvalSymlinks(skillsRoot); rErr == nil {
		realRoot = evalRoot
	}
	targetDir := filepath.Join(realRoot, slug)
	relCheck, err := filepath.Rel(realRoot, targetDir)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return LocalExtensionDTO{}, fmt.Errorf("invalid skill install path")
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return LocalExtensionDTO{}, err
	}
	if realTarget, tErr := filepath.EvalSymlinks(targetDir); tErr != nil || !pathWithinRoot(realTarget, realRoot) {
		return LocalExtensionDTO{}, fmt.Errorf("invalid skill install symlink target")
	}
	body := strings.TrimSpace(req.Content)
	reg := strings.TrimSpace(req.Registry)
	if !strings.HasPrefix(body, "---") {
		safeName := strings.ReplaceAll(name, "\n", " ")
		safeDesc := strings.ReplaceAll(desc, "\n", " ")
		officialFlag := "false"
		if req.Official {
			officialFlag = "true"
		}
		regLine := ""
		if reg != "" {
			regLine = fmt.Sprintf("registry: %s\n", strings.ReplaceAll(reg, "\n", " "))
		}
		body = fmt.Sprintf("---\nname: %s\ndescription: %s\nofficial: %s\n%s---\n\n# %s\n\n%s\n", safeName, safeDesc, officialFlag, regLine, safeName, body)
	}
	skillFile := filepath.Join(targetDir, "SKILL.md")
	if err := os.WriteFile(skillFile, []byte(body), 0o644); err != nil {
		return LocalExtensionDTO{}, err
	}
	src := strings.TrimSpace(req.Source)
	if src == "" {
		src = "DataLocal\\cache\\skill\\" + slug
	}
	return LocalExtensionDTO{
		ID:          "local-skill-" + slug,
		Kind:        "skill",
		Name:        name,
		Source:      src,
		Description: desc,
		Enabled:     true,
		Official:    req.Official,
	}, nil
}

// FetchOnlineSkills lists all SKILL.md entries from a public GitHub repository (owner/repo) via the Git Trees API.
// FetchOnlineSkills 通过 GitHub Git Trees 接口在线拉取公开仓库（owner/repo）下的全部 SKILL.md 技能清单并带短时缓存。
func (s *Settings) FetchOnlineSkills(ctx context.Context, repo string) ([]OnlineSkillDTO, error) {
	cleanRepo, err := normalizeGitHubRepo(repo)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if cached, ok := s.onlineCache[cleanRepo]; ok && time.Since(s.onlineAt[cleanRepo]) < 10*time.Minute {
		out := append([]OnlineSkillDTO(nil), cached...)
		s.mu.Unlock()
		return out, nil
	}
	httpCli := s.httpClient
	s.mu.Unlock()

	if strings.TrimSpace(os.Getenv("WITTYCODE_OFFLINE")) == "1" {
		return []OnlineSkillDTO{}, nil
	}
	if httpCli == nil {
		httpCli = provider.NewHTTPClient(provider.HTTPConfig{})
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	headers := http.Header{
		"Accept":     {"application/vnd.github+json"},
		"User-Agent": {"WittyWorkGo-Desktop"},
	}

	branch := "main"
	var metaDoc struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := httpCli.DoJSON(reqCtx, "github", http.MethodGet, fmt.Sprintf("https://api.github.com/repos/%s", cleanRepo), headers, nil, &metaDoc); err == nil {
		if strings.TrimSpace(metaDoc.DefaultBranch) != "" {
			branch = strings.TrimSpace(metaDoc.DefaultBranch)
		}
	}

	treeURL := fmt.Sprintf("https://api.github.com/repos/%s/git/trees/%s?recursive=1", cleanRepo, url.PathEscape(branch))
	var treeDoc struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
		} `json:"tree"`
	}
	if err := httpCli.DoJSON(reqCtx, "github", http.MethodGet, treeURL, headers, nil, &treeDoc); err != nil {
		return nil, fmt.Errorf("fetch github skill catalog %s: %w", cleanRepo, err)
	}

	seen := make(map[string]struct{})
	items := make([]OnlineSkillDTO, 0, 64)
	for _, node := range treeDoc.Tree {
		if node.Type != "blob" {
			continue
		}
		if !strings.EqualFold(filepath.Base(node.Path), "SKILL.md") {
			continue
		}
		dir := filepath.ToSlash(filepath.Dir(node.Path))
		if dir == "." || dir == "" {
			continue
		}
		parts := strings.Split(dir, "/")
		rawSlug := parts[len(parts)-1]
		slug := sanitizeExtID(rawSlug)
		if slug == "" || slug == "ext" {
			continue
		}
		if _, dup := seen[slug]; dup {
			continue
		}
		seen[slug] = struct{}{}

		cat := inferSkillCategory(dir, slug)
		tags := []string{cleanRepo}
		if len(parts) >= 2 && parts[len(parts)-2] != "skills" {
			tags = append(tags, parts[len(parts)-2])
		}
		items = append(items, OnlineSkillDTO{
			Slug:        slug,
			Name:        humanizeSlug(rawSlug),
			Description: fmt.Sprintf("Community skill from %s (%s)", cleanRepo, node.Path),
			Registry:    cleanRepo,
			Category:    cat,
			Path:        node.Path,
			RawURL:      fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s", cleanRepo, branch, node.Path),
			RepoURL:     fmt.Sprintf("https://github.com/%s/blob/%s/%s", cleanRepo, branch, node.Path),
			Official:    false,
			Tags:        tags,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})

	s.mu.Lock()
	s.onlineCache[cleanRepo] = append([]OnlineSkillDTO(nil), items...)
	s.onlineAt[cleanRepo] = time.Now()
	s.mu.Unlock()
	return items, nil
}

// FetchSkillContent downloads the raw SKILL.md markdown body strictly from an allowlisted raw.githubusercontent.com URL.
// FetchSkillContent 仅从白名单域名 raw.githubusercontent.com 安全拉取目标技能的完整 SKILL.md 原文（上限 512 KiB）。
func (s *Settings) FetchSkillContent(ctx context.Context, rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Hostname(), "raw.githubusercontent.com") {
		return "", fmt.Errorf("skill content URL must be https://raw.githubusercontent.com/...")
	}
	if strings.TrimSpace(os.Getenv("WITTYCODE_OFFLINE")) == "1" {
		return "", formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.offline_mode"))
	}

	s.mu.Lock()
	httpCli := s.httpClient
	s.mu.Unlock()
	if httpCli == nil {
		httpCli = provider.NewHTTPClient(provider.HTTPConfig{})
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	resp, err := httpCli.DoStream(reqCtx, "github", http.MethodGet, u.String(), http.Header{"User-Agent": {"WittyWorkGo-Desktop"}}, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// UninstallMarketSkill removes a Skill Market directory strictly confined under DataLocal/cache/skill/<slug>.
// UninstallMarketSkill 安全卸载位于 DataLocal/cache/skill/<slug> 下的已安装技能目录（严格防路径逃逸）。
func (s *Settings) UninstallMarketSkill(slug string) error {
	if s.local == nil {
		return fmt.Errorf("data local root is not configured")
	}
	clean := sanitizeExtID(slug)
	if clean == "" || clean == "ext" || strings.Contains(clean, "..") {
		return formatBoundaryError(s.router, locale.NewError(locale.SurfaceDesktop, "desktop.err.skill_invalid_slug"))
	}
	skillsRoot := s.local.CacheSkillDir()
	targetDir := filepath.Join(skillsRoot, clean)
	relCheck, err := filepath.Rel(skillsRoot, targetDir)
	if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return fmt.Errorf("invalid skill uninstall path")
	}
	if err := os.RemoveAll(targetDir); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// parseSkillFrontmatter extracts name and description from a SKILL.md YAML frontmatter block safely.
// parseSkillFrontmatter 安全解析 SKILL.md 顶部 YAML Frontmatter 中的 name、description 与 official 字段（未声明时归为社区技能）。
func parseSkillFrontmatter(path, fallbackName string) (string, string, bool, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", false, false
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	name := fallbackName
	desc := ""
	official := false
	if strings.HasPrefix(text, "---\n") {
		rest := text[4:]
		if end := strings.Index(rest, "\n---"); end >= 0 {
			header := rest[:end]
			for _, line := range strings.Split(header, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "name:") {
					if v := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "name:")), `"'`); v != "" {
						name = v
					}
				} else if strings.HasPrefix(trimmed, "description:") {
					if v := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "description:")), `"'`); v != "" {
						desc = v
					}
				} else if strings.HasPrefix(trimmed, "official:") {
					v := strings.ToLower(strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "official:")), `"'`))
					official = v == "true"
				}
			}
		}
	}
	if desc == "" {
		desc = "Local SKILL.md instruction bundle"
	}
	if runes := []rune(desc); len(runes) > 180 {
		desc = string(runes[:177]) + "..."
	}
	return name, desc, official, true
}

// normalizeGitHubRepo validates and normalizes a GitHub repository specifier ("owner/repo" or full github.com URL).
// normalizeGitHubRepo 校验并归一化 GitHub 仓库标识（支持 owner/repo 或 https://github.com/owner/repo）。
func normalizeGitHubRepo(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "https://github.com/")
	s = strings.TrimPrefix(s, "http://github.com/")
	s = strings.TrimSuffix(s, ".git")
	s = strings.Trim(s, "/")
	parts := strings.Split(s, "/")
	if len(parts) < 2 {
		return "", fmt.Errorf("invalid GitHub repository %q (expected owner/repo)", raw)
	}
	owner, name := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if owner == "" || name == "" || strings.ContainsAny(owner+name, " \t\r\n?#") {
		return "", fmt.Errorf("invalid GitHub repository %q", raw)
	}
	return owner + "/" + name, nil
}

// inferSkillCategory maps a repository path and slug into one of the UI skill market categories.
// inferSkillCategory 根据仓库路径与目录名将在线技能归类到工程、审阅、工作流或文档分类。
func inferSkillCategory(dirPath, slug string) string {
	s := strings.ToLower(dirPath + " " + slug)
	switch {
	case strings.Contains(s, "review") || strings.Contains(s, "audit") || strings.Contains(s, "security") || strings.Contains(s, "test") || strings.Contains(s, "debug"):
		return "review"
	case strings.Contains(s, "doc") || strings.Contains(s, "pdf") || strings.Contains(s, "docx") || strings.Contains(s, "pptx") || strings.Contains(s, "xlsx") || strings.Contains(s, "write") || strings.Contains(s, "markdown"):
		return "docs"
	case strings.Contains(s, "git") || strings.Contains(s, "workflow") || strings.Contains(s, "plan") || strings.Contains(s, "deploy") || strings.Contains(s, "ci"):
		return "workflow"
	default:
		return "engineering"
	}
}

// humanizeSlug converts a hyphen/underscore skill folder name into a readable display title.
// humanizeSlug 将带连字符或下划线的目录名转换为易读标题格式。
func humanizeSlug(slug string) string {
	parts := strings.FieldsFunc(slug, func(r rune) bool { return r == '-' || r == '_' })
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	if len(parts) == 0 {
		return slug
	}
	return strings.Join(parts, " ")
}
