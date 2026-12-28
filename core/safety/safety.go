/*
    WITTYCODE APPLICATION

	Layer 1 pure-Go shell command tokenizer, permission rule-key normalizer, and Ask/Auto/Full safety evaluator

    File    : core/safety/safety.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:30
	Note	: Layer 1 package (pure stdlib, CGO_ENABLED=0); shared by desktop/service and future CLI/Harness execution gates.
*/

package safety

import (
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// region Constants & Patterns ------------------------------------------------

// Permission policy identifiers canonicalized by NormalizePermissionPolicy.
// NormalizePermissionPolicy 输出的标准执行权限档位常量。
const (
	PolicyAsk  = "ask"
	PolicyAuto = "auto"
	PolicyFull = "full"
)

// shellCompoundMetacharPattern rejects shell pipelines, chaining, redirection, command substitution, bare subexpressions, and newlines in allowlist keys.
// shellCompoundMetacharPattern 识别包含管道、串联、重定向、子命令替换、裸括号子表达式或换行的复合命令，禁止将其归入自动放行规则键。
var shellCompoundMetacharPattern = regexp.MustCompile(`[;|&><()` + "`" + `\r\n]|\$\(`)

// multiSubcommandTools lists multi-purpose CLIs whose allowlist rule keys must bind to a concrete subcommand (e.g., execute:git:status).
// multiSubcommandTools 列出必须在规则键中绑定子命令的多功能 CLI 工具，避免放行 git status 后意外放行 git push --force。
var multiSubcommandTools = map[string]bool{
	"git": true, "npm": true, "pnpm": true, "yarn": true, "go": true,
	"cargo": true, "docker": true, "kubectl": true, "pip": true, "pip3": true,
	"python": true, "python3": true, "node": true, "deno": true, "bun": true,
}

// unsafeTrampolineTools lists command trampolines and script interpreters that must never be blanket-allowlisted by bare executable name.
// unsafeTrampolineTools 列出可任意跳板执行命令或内联脚本的工具与解释器，禁止仅凭命令名通配放行。
var unsafeTrampolineTools = map[string]bool{
	"env": true, "xargs": true, "find": true, "make": true,
	"perl": true, "ruby": true, "php": true, "awk": true, "sed": true,
	"sudo": true, "runas": true, "wsl": true, "ssh": true,
}

// catastrophicCommandPatterns matches irreversible system-wiping or database-destroying commands that require confirmation even in Full mode.
// catastrophicCommandPatterns 匹配即便在 Full 模式下也必须二次确认的极端破坏性命令（如删根目录、格式化磁盘、删库等）。
var catastrophicCommandPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\brm\s+-[a-z]*r[a-z]*f[a-z]*\s+(/($|\s|\*)|~($|\s|/)|[a-z]:[/\\]($|\s|\*))`),
	regexp.MustCompile(`(?i)\brm\s+-[a-z]*f[a-z]*r[a-z]*\s+(/($|\s|\*)|~($|\s|/)|[a-z]:[/\\]($|\s|\*))`),
	regexp.MustCompile(`(?i)\b(rd|rmdir)\s+/s\b.*\b[a-z]:[/\\]\s*($|["'])`),
	regexp.MustCompile(`(?i)\bdel\s+/[fqs\s]*\b[a-z]:[/\\]\s*\*`),
	regexp.MustCompile(`(?i)\bremove-item\b.*-recurse.*\b[a-z]:[/\\]\s*($|["'])`),
	regexp.MustCompile(`(?i)\b(format\s+[a-z]:|diskpart\b|mkfs(\.[a-z0-9]+)?\b|dd\s+.*\bof=/dev/)`),
	regexp.MustCompile(`(?i)\b(drop\s+(database|schema|table)|truncate\s+table)\b`),
	regexp.MustCompile(`(?i)\b(shutdown\s+(/s|/r|-h|-r)|stop-computer|restart-computer|reg\s+delete\s+hklm)\b`),
}

// highRiskAutoPatterns matches destructive, remote-mutating, obfuscated, or privilege-escalating operations that require confirmation in Auto mode.
// highRiskAutoPatterns 匹配 Auto 模式下需弹窗确认的高危删除、强制覆盖、远端发布、内联编码执行或系统权限变更命令。
var highRiskAutoPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(rm|del|erase|rmdir|rd|remove-item|clear-content)\b`),
	regexp.MustCompile(`(?i)\bfind\b[^\r\n]*\s-delete\b`),
	regexp.MustCompile(`(?i)\bgit\s+(push\b|reset\s+--hard|clean\s+-[a-z]*f|checkout\s+.*--|restore\b)`),
	regexp.MustCompile(`(?i)\bnpm\s+publish\b`),
	regexp.MustCompile(`(?i)\b(?:powershell|pwsh)(?:\.exe)?\b[^\r\n]*\s-(?:encodedcommand|encoded|enco|enc|ec|en|e)\b`),
	regexp.MustCompile(`(?i)(?:^|\s)-encodedcommand\b`),
	regexp.MustCompile(`(?i)\b(?:python3?|py)(?:\.exe)?\b[^\r\n]*\s-c(?:=|\s|$)`),
	regexp.MustCompile(`(?i)\b(?:node|perl|ruby)(?:\.exe)?\b[^\r\n]*\s(?:-e|--eval)(?:=|\s|$)`),
	regexp.MustCompile(`(?i)\b(sudo|runas|icacls|set-executionpolicy|reg\s+(add|delete)|taskkill\s+/f|stop-process)\b`),
}

// posixDriveMountPattern detects Git Bash / MSYS2 (/c/...) and WSL (/mnt/c/...) Windows drive mounts.
// posixDriveMountPattern 识别 Git Bash/MSYS2（/c/...）与 WSL（/mnt/c/...）形式的 Windows 盘符挂载路径。
var posixDriveMountPattern = regexp.MustCompile(`(?i)^(?:/mnt)?/([a-z])(?:/(.*))?$`)

// outsideWorkspaceTraversalPattern catches parent traversal (..), UNC shares, home/env expansions, and POSIX root paths.
// outsideWorkspaceTraversalPattern 捕获目录穿越（..）、UNC 共享路径、环境变量展开及越界 POSIX 绝对路径，防止 Auto 模式静默逃逸项目目录。
var outsideWorkspaceTraversalPattern = regexp.MustCompile(`(?i)(^|[\s"'=/\\])\.\.($|[\s"'/\\])|\\\\[a-z0-9._-]+\\|(^|[\s"'=])~/|(\$env:[a-z0-9_]+|\$home\b|%(appdata|localappdata|userprofile|systemroot|windir|programfiles|temp|tmp)%)`)

// posixAbsPathPattern extracts POSIX absolute paths (e.g., /etc/passwd, /Users/...) for Auto-mode boundary checks.
// posixAbsPathPattern 提取命令中的 POSIX 绝对路径供 Auto 模式工作区边界核验。
var posixAbsPathPattern = regexp.MustCompile(`(^|[\s"'=])(/[a-zA-Z0-9._-]+(?:/[^\s"'|;]*)*)`)

//endregion -----------------------------------------------------------------
// region Command Parsing & Rule Key Extraction ------------------------------

// SplitShellTokens splits a shell command line into tokens while respecting single and double quotes.
// SplitShellTokens 按空白切分命令行并保留单/双引号内的含空格路径（如 'C:\Program Files\...\git.exe'）。
func SplitShellTokens(raw string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range raw {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
		case r == ' ' || r == '\t' || r == '\r' || r == '\n':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// ExtractCommandRuleKey derives a canonical "<kind>:<commandHead>[:<subcommand>]" key from a single simple tool command.
// Compound shell commands and raw script interpreters without a safe subcommand return "" so they can never be blanket-allowlisted.
// ExtractCommandRuleKey 仅对单一简单命令提取 "<类别>:<主命令>[:<子命令>]" 规则键；复合命令或裸脚本解释器返回空串禁止通配放行。
func ExtractCommandRuleKey(kind, command string) string {
	normKind := strings.ToLower(strings.TrimSpace(kind))
	if normKind == "" {
		normKind = "tool"
	}
	raw := strings.TrimSpace(command)
	if raw == "" {
		return ""
	}
	// Strip a single leading PowerShell call operator "& " before rejecting compound operators.
	checkRaw := raw
	if strings.HasPrefix(checkRaw, "& ") || strings.HasPrefix(checkRaw, "&\t") {
		checkRaw = strings.TrimSpace(checkRaw[1:])
	}
	if shellCompoundMetacharPattern.MatchString(checkRaw) {
		return ""
	}
	fields := SplitShellTokens(checkRaw)
	if len(fields) == 0 {
		return ""
	}
	normBase := func(tok string) string {
		clean := strings.Trim(strings.TrimSpace(tok), `"'`)
		clean = strings.ReplaceAll(clean, `\`, `/`)
		if slash := strings.LastIndexByte(clean, '/'); slash >= 0 {
			clean = clean[slash+1:]
		}
		return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(clean)), ".exe")
	}
	cmdTokens := fields
	base := normBase(cmdTokens[0])
	if base == "powershell" || base == "pwsh" || base == "cmd" || base == "bash" || base == "sh" {
		extracted := false
		for j := 1; j+1 < len(cmdTokens); j++ {
			flag := strings.ToLower(cmdTokens[j])
			if flag == "-c" || flag == "/c" || flag == "-command" {
				innerRaw := strings.TrimSpace(cmdTokens[j+1])
				if strings.HasPrefix(innerRaw, "& ") || strings.HasPrefix(innerRaw, "&\t") {
					innerRaw = strings.TrimSpace(innerRaw[1:])
				}
				if shellCompoundMetacharPattern.MatchString(innerRaw) {
					return ""
				}
				inner := SplitShellTokens(innerRaw)
				if len(inner) > 0 {
					cmdTokens = inner
					base = normBase(cmdTokens[0])
					extracted = true
				}
				break
			}
		}
		if !extracted || base == "powershell" || base == "pwsh" || base == "cmd" || base == "bash" || base == "sh" {
			return ""
		}
	}
	if base == "" || unsafeTrampolineTools[base] {
		return ""
	}
	if multiSubcommandTools[base] {
		sub := ""
		for _, tok := range cmdTokens[1:] {
			cleanTok := strings.TrimSpace(tok)
			if cleanTok == "" {
				continue
			}
			if strings.HasPrefix(cleanTok, "-") {
				// Inline script flags (-c / -e / --eval / -m, including attached or = forms) execute arbitrary code and must never be allowlisted.
				lowFlag := strings.ToLower(cleanTok)
				if lowFlag == "-c" || strings.HasPrefix(lowFlag, "-c=") || (len(lowFlag) > 2 && strings.HasPrefix(lowFlag, "-c")) ||
					lowFlag == "-e" || strings.HasPrefix(lowFlag, "-e=") || (len(lowFlag) > 2 && strings.HasPrefix(lowFlag, "-e")) ||
					lowFlag == "--eval" || strings.HasPrefix(lowFlag, "--eval=") ||
					lowFlag == "-m" || strings.HasPrefix(lowFlag, "-m=") {
					return ""
				}
				continue
			}
			sub = strings.ToLower(cleanTok)
			break
		}
		if sub == "" || strings.ContainsAny(sub, `/\:.`) {
			return ""
		}
		return normKind + ":" + base + ":" + sub
	}
	return normKind + ":" + base
}

//endregion -----------------------------------------------------------------
// region Policy & Boundary Evaluation ---------------------------------------

// NormalizePermissionPolicy canonicalizes execution permission modes into "ask", "auto", or "full".
// NormalizePermissionPolicy 将执行权限档位统一规整为 "ask"、"auto" 或 "full"。
func NormalizePermissionPolicy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "full", "full-access":
		return PolicyFull
	case "ask", "always-ask", "read-only":
		return PolicyAsk
	default:
		return PolicyAuto
	}
}

// IsCatastrophicCommand reports whether command attempts an irreversible catastrophic system or database action.
// IsCatastrophicCommand 判断命令是否触发删根、删库、格式化等极端危险动作（即便在 Full 模式下也必须二次确认）。
func IsCatastrophicCommand(command string) bool {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return false
	}
	for _, pat := range catastrophicCommandPatterns {
		if pat.MatchString(cmd) {
			return true
		}
	}
	return false
}

// IsHighRiskAutoCommand reports whether a tool command is considered high-risk under Ask/Auto policies.
// IsHighRiskAutoCommand 判断工具调用在 Ask/Auto 策略下是否属于高危删除、强推或系统权限变更操作。
func IsHighRiskAutoCommand(kind, command string) bool {
	if strings.EqualFold(strings.TrimSpace(kind), "delete") {
		return true
	}
	cmd := strings.TrimSpace(command)
	for _, pat := range highRiskAutoPatterns {
		if pat.MatchString(cmd) {
			return true
		}
	}
	return false
}

// IsOutsideWorkspaceCommand reports whether command references a path, traversal, UNC share, or env expansion outside workDir.
// IsOutsideWorkspaceCommand 判断工具调用命令是否包含指向项目工作区之外的路径、目录穿越、UNC 共享或系统环境变量。
func IsOutsideWorkspaceCommand(command, workDir string) bool {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return false
	}
	if outsideWorkspaceTraversalPattern.MatchString(cmd) {
		return true
	}
	isWinDrivePath := func(p string) bool {
		return len(p) >= 2 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) && p[1] == ':'
	}
	normalizeWinSlash := func(p string) string {
		s := strings.ReplaceAll(strings.TrimSpace(p), `\`, `/`)
		s = path.Clean(s)
		if len(s) == 2 && s[1] == ':' {
			s += "/"
		}
		return strings.ToLower(s)
	}
	rawRoot := strings.TrimSpace(workDir)
	cleanRoot := filepath.Clean(rawRoot)
	hasWorkspace := rawRoot != "" && cleanRoot != "" && cleanRoot != "."
	rootWinBase := ""
	rootWinPrefix := ""
	rootSlash := ""
	if hasWorkspace {
		if isWinDrivePath(rawRoot) {
			rootWinBase = normalizeWinSlash(rawRoot)
			rootWinPrefix = rootWinBase
			if !strings.HasSuffix(rootWinPrefix, "/") {
				rootWinPrefix += "/"
			}
		}
		rootSlash = strings.ToLower(filepath.ToSlash(cleanRoot))
		if !strings.HasSuffix(rootSlash, "/") {
			rootSlash += "/"
		}
	}
	checkWinCand := func(cand string) bool {
		cand = strings.TrimSpace(strings.TrimRight(cand, " \t,;)'\""))
		if cand == "" {
			return false
		}
		if !hasWorkspace || rootWinBase == "" {
			return true
		}
		candClean := normalizeWinSlash(cand)
		if candClean == rootWinBase {
			return false
		}
		return !strings.HasPrefix(candClean, rootWinPrefix)
	}
	// First inspect quote-preserved shell tokens so quoted paths with spaces (e.g., "C:\Program Files\...") and adjacent unquoted paths are checked individually.
	for _, tok := range SplitShellTokens(cmd) {
		trimmedTok := strings.TrimSpace(tok)
		if idx := strings.Index(trimmedTok, "="); idx >= 0 && idx+1 < len(trimmedTok) {
			trimmedTok = trimmedTok[idx+1:]
		}
		if len(trimmedTok) >= 3 && ((trimmedTok[0] >= 'a' && trimmedTok[0] <= 'z') || (trimmedTok[0] >= 'A' && trimmedTok[0] <= 'Z')) && trimmedTok[1] == ':' && (trimmedTok[2] == '\\' || trimmedTok[2] == '/') {
			if checkWinCand(trimmedTok) {
				return true
			}
		}
	}
	// Scan every ":" directly so URL schemes like "file:///D:/x" skip "e:" while still catching the embedded "D:/x" drive path,
	// and "https://..." skips "s:" because the preceding character is alphanumeric.
	for i := 1; i+1 < len(cmd); i++ {
		if cmd[i] != ':' {
			continue
		}
		drive := cmd[i-1]
		if !((drive >= 'a' && drive <= 'z') || (drive >= 'A' && drive <= 'Z')) {
			continue
		}
		if cmd[i+1] != '\\' && cmd[i+1] != '/' {
			continue
		}
		if i >= 2 {
			prev := cmd[i-2]
			if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') {
				continue
			}
		}
		end := i + 2
		for end < len(cmd) && !strings.ContainsRune("\"'|\r\n;\t ", rune(cmd[end])) {
			end++
		}
		if checkWinCand(cmd[i-1 : end]) {
			return true
		}
	}
	for _, m := range posixAbsPathPattern.FindAllStringSubmatch(cmd, -1) {
		if len(m) < 3 {
			continue
		}
		cand := strings.TrimSpace(strings.TrimRight(m[2], ",;)'\""))
		if cand == "" || strings.HasPrefix(cand, "/c") || strings.HasPrefix(cand, "/C") {
			// Skip cmd.exe "/c" switch; check actual filesystem paths.
			if len(cand) == 2 {
				continue
			}
		}
		// Ignore single-letter Windows command switches like /s /f /q /y.
		if len(cand) == 2 && cand[0] == '/' && (!hasWorkspace || !strings.HasPrefix(cleanRoot, "/")) {
			continue
		}
		// Translate Git Bash /c/... and WSL /mnt/c/... mounts onto Windows drive paths for boundary checks.
		if dm := posixDriveMountPattern.FindStringSubmatch(cand); len(dm) >= 2 && len(cand) > 2 {
			rest := ""
			if len(dm) >= 3 {
				rest = dm[2]
			}
			winPath := strings.ToUpper(dm[1]) + `:\` + strings.ReplaceAll(rest, "/", `\`)
			if checkWinCand(winPath) {
				return true
			}
			continue
		}
		candLow := strings.ToLower(cand)
		if !hasWorkspace {
			return true
		}
		if strings.HasPrefix(cleanRoot, "/") {
			if candLow == strings.TrimSuffix(rootSlash, "/") || strings.HasPrefix(candLow, rootSlash) {
				continue
			}
			return true
		}
		// On Windows workspaces, POSIX system prefixes (/etc, /var, /usr, /root, /home, /tmp, /dev) are always outside.
		for _, sysPrefix := range []string{"/etc", "/var", "/usr", "/root", "/home", "/tmp", "/dev", "/bin", "/sbin", "/proc"} {
			if candLow == sysPrefix || strings.HasPrefix(candLow, sysPrefix+"/") {
				return true
			}
		}
	}
	return false
}

// EvaluateShellPermission decides whether a tool command can be auto-approved under policy, workspace bounds, and explicit allow rules.
// Catastrophic commands are ALWAYS denied auto-approval across every policy; Full permits other commands;
// Ask honors explicit allow rules only for safe in-workspace commands; Auto permits safe in-workspace commands.
// EvaluateShellPermission 综合极端高危硬拦截、Ask/Auto/Full 策略、工作区边界与显式放行规则返回最终是否免批结果。
func EvaluateShellPermission(policy, kind, command, workDir string, hasExplicitAllowRule bool) bool {
	if IsCatastrophicCommand(command) {
		return false
	}
	switch NormalizePermissionPolicy(policy) {
	case PolicyFull:
		return true
	case PolicyAsk:
		if IsHighRiskAutoCommand(kind, command) || IsOutsideWorkspaceCommand(command, workDir) {
			return false
		}
		return hasExplicitAllowRule
	case PolicyAuto:
		if IsHighRiskAutoCommand(kind, command) || IsOutsideWorkspaceCommand(command, workDir) {
			return false
		}
		return true
	default:
		return false
	}
}

//endregion -----------------------------------------------------------------
