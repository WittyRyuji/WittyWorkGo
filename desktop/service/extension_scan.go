/*
    WITTYCODE APPLICATION

	Read-only local Skill/MCP discovery across installed AI clients and DataLocal storage consumption accounting

    File    : desktop/service/extension_scan.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:45
	Note	: Strictly read-only discovery; redacts all external MCP secrets/args and never mutates third-party client directories.
*/

package service

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// StorageStats walks local DataLocal zones to report real disk consumption in MiB.
// StorageStats 统计 DataLocal 下各本地区域的真实磁盘空间占用（单位 MiB）。
func (s *Settings) StorageStats() (StorageStatsDTO, error) {
	prefs, err := s.RuntimePrefs()
	if err != nil {
		return StorageStatsDTO{}, err
	}

	sessionBytes := dirSizeBytes(s.local.SessionRootDir())
	// Count SQLite index DBs (including session/index.db and per-session session_self.db plus WAL/SHM) strictly once.
	indexBytes := dirMatchingBytes(s.local.SessionRootDir(), ".db") +
		dirMatchingBytes(s.local.SessionRootDir(), ".db-wal") +
		dirMatchingBytes(s.local.SessionRootDir(), ".db-shm")
	historyBytes := maxInt64(sessionBytes-indexBytes, 0)
	dumpBytes := dirSizeBytes(s.local.LogDir())
	cacheBytes := dirSizeBytes(s.local.CacheDir())

	toMiB := func(b int64) float64 {
		return float64(int64((float64(b)/(1024*1024))*100+0.5)) / 100
	}
	out := StorageStatsDTO{
		MaxGiB:     prefs.StorageMaxGiB,
		HistoryMiB: toMiB(historyBytes),
		DumpMiB:    toMiB(dumpBytes),
		CacheMiB:   toMiB(cacheBytes),
		IndexMiB:   toMiB(indexBytes),
	}
	out.TotalMiB = toMiB(historyBytes + dumpBytes + cacheBytes + indexBytes)
	return out, nil
}

// DiscoverLocalExtensions performs a read-only scan of standard local Skill and MCP directories across installed clients.
// DiscoverLocalExtensions 只读扫描本机 DataLocal 及常见 AI 客户端目录中已安装的 Skills 与 MCP 服务清单（不泄露密钥）。
func (s *Settings) DiscoverLocalExtensions() ([]LocalExtensionDTO, error) {
	homeFn := s.homeDirFunc
	if homeFn == nil {
		homeFn = os.UserHomeDir
	}
	homeDir, _ := homeFn()
	seen := make(map[string]struct{})
	out := make([]LocalExtensionDTO, 0, 16)

	addUnique := func(item LocalExtensionDTO) {
		key := item.Kind + ":" + strings.ToLower(strings.TrimSpace(item.Name))
		if _, dup := seen[key]; dup || strings.TrimSpace(item.Name) == "" {
			return
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}

	type skillRoot struct {
		dir   string
		label string
	}
	roots := []skillRoot{
		{dir: s.local.CacheSkillDir(), label: "DataLocal\\cache\\skill"},
	}
	if homeDir != "" {
		roots = append(roots,
			skillRoot{dir: filepath.Join(homeDir, ".agents", "skills"), label: "~/.agents/skills"},
			skillRoot{dir: filepath.Join(homeDir, ".codex", "skills"), label: "~/.codex/skills"},
			skillRoot{dir: filepath.Join(homeDir, ".claude", "skills"), label: "~/.claude/skills"},
			skillRoot{dir: filepath.Join(homeDir, ".gemini", "antigravity", "skills"), label: "~/.gemini/antigravity/skills"},
			skillRoot{dir: filepath.Join(homeDir, ".cursor", "skills"), label: "~/.cursor/skills"},
		)
	}

	for _, r := range roots {
		entries, err := os.ReadDir(r.dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			skillMD := filepath.Join(r.dir, ent.Name(), "SKILL.md")
			name, desc, isOfficial, ok := parseSkillFrontmatter(skillMD, ent.Name())
			if !ok {
				continue
			}
			addUnique(LocalExtensionDTO{
				ID:          "local-skill-" + sanitizeExtID(name),
				Kind:        "skill",
				Name:        name,
				Source:      filepath.Join(r.label, ent.Name()),
				Description: desc,
				Enabled:     true,
				Official:    isOfficial,
			})
		}
	}

	// Read-only MCP server metadata discovery from installed third-party clients (names & executable basenames only;
	// never reads env/secret maps and stays strictly inside locked DataLocal 6-dir boundaries).
	var mcpConfigs []struct {
		path  string
		label string
	}
	if homeDir != "" {
		mcpConfigs = append(mcpConfigs,
			struct {
				path  string
				label string
			}{path: filepath.Join(homeDir, ".cursor", "mcp.json"), label: "~/.cursor/mcp.json"},
			struct {
				path  string
				label string
			}{path: filepath.Join(homeDir, ".claude.json"), label: "~/.claude.json"},
		)
	}
	for _, cfg := range mcpConfigs {
		for _, srv := range readMCPConfigNames(cfg.path, cfg.label) {
			addUnique(srv)
		}
	}

	if homeDir != "" {
		agyMCPDir := filepath.Join(homeDir, ".gemini", "antigravity", "mcp")
		if entries, err := os.ReadDir(agyMCPDir); err == nil {
			for _, ent := range entries {
				if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
					continue
				}
				addUnique(LocalExtensionDTO{
					ID:          "local-mcp-" + sanitizeExtID(ent.Name()),
					Kind:        "mcp",
					Name:        ent.Name(),
					Source:      "~/.gemini/antigravity/mcp/" + ent.Name(),
					Description: "Discovered local MCP server schema from Antigravity",
					Enabled:     true,
					Official:    false,
				})
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].Official != out[j].Official {
			return out[i].Official
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// readMCPConfigNames extracts non-secret MCP server names and command previews from a standard JSON config.
// readMCPConfigNames 从标准 MCP JSON 配置中仅提取服务名称与启动命令摘要（绝不读取 env 或敏感密钥字段）。
func readMCPConfigNames(path, sourceLabel string) []LocalExtensionDTO {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
			URL     string   `json:"url"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.MCPServers) == 0 {
		return nil
	}
	out := make([]LocalExtensionDTO, 0, len(doc.MCPServers))
	for name, cfg := range doc.MCPServers {
		// H3: NEVER extract or forward args, env, headers, or URL query/userinfo from external MCP configs.
		transport := "stdio"
		summary := "stdio"
		if rawCmd := strings.TrimSpace(cfg.Command); rawCmd != "" {
			summary = "stdio · " + filepath.Base(rawCmd)
		} else if rawURL := strings.TrimSpace(cfg.URL); rawURL != "" {
			transport = "http"
			if parsed, pErr := url.Parse(rawURL); pErr == nil && parsed.Host != "" {
				summary = fmt.Sprintf("%s · %s://%s", transport, parsed.Scheme, parsed.Host)
			} else {
				summary = "http"
			}
		}
		out = append(out, LocalExtensionDTO{
			ID:          "local-mcp-" + sanitizeExtID(name),
			Kind:        "mcp",
			Name:        name,
			Source:      sourceLabel,
			Description: summary,
			Enabled:     true,
			Official:    false,
			Command:     summary,
		})
	}
	return out
}

// sanitizeExtID normalizes an extension name into a compact URL-safe identifier slug.
// sanitizeExtID 将本地扩展名称归一化为简洁的标识符后缀。
func sanitizeExtID(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "ext"
	}
	return s
}

// defaultOfficialConnectors returns the built-in official workspace and runtime tool connectors.
// defaultOfficialConnectors 返回官方内置的工作区文件、Git、终端与网页抓取工具连接器清单。
func defaultOfficialConnectors() []LocalExtensionDTO {
	return []LocalExtensionDTO{
		{
			ID:          "conn-official-workspace",
			Kind:        "connectors",
			Name:        "Workspace Filesystem",
			Source:      "WittyWorkGo Built-in",
			Description: "Confined read, write, search, and diff inspection across mounted project directories.",
			Enabled:     true,
			Official:    true,
		},
		{
			ID:          "conn-official-git",
			Kind:        "connectors",
			Name:        "Git & Worktree Engine",
			Source:      "WittyWorkGo Built-in",
			Description: "Branch status, HEAD diff comparison, and isolated worktree inspection.",
			Enabled:     true,
			Official:    true,
		},
		{
			ID:          "conn-official-terminal",
			Kind:        "connectors",
			Name:        "Local Shell & Sandbox",
			Source:      "WittyWorkGo Built-in",
			Description: "Policy-gated command execution with 4 MiB output safety caps.",
			Enabled:     true,
			Official:    true,
		},
		{
			ID:          "conn-official-browser",
			Kind:        "connectors",
			Name:        "Built-in WebView & Fetch",
			Source:      "WittyWorkGo Built-in",
			Description: "Docked in-pane browser preview and lightweight documentation fetching.",
			Enabled:     true,
			Official:    true,
		},
	}
}

// dirSizeBytes recursively sums regular file byte sizes under root (0 if absent).
// dirSizeBytes 递归统计目录下所有普通文件的字节总量（目录不存在时返回 0）。
func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// dirMatchingBytes sums file sizes under root whose filename ends with suffix.
// dirMatchingBytes 统计目录下符合指定后缀的文件字节总量。
func dirMatchingBytes(root, suffix string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(p), suffix) {
			if info, statErr := d.Info(); statErr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// maxInt64 returns a when a >= b, otherwise b.
// maxInt64 返回两个 int64 中的较大值。
func maxInt64(a, b int64) int64 {
	if a >= b {
		return a
	}
	return b
}

//endregion -----------------------------------------------------------------
