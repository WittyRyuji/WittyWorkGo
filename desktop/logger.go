/*
    WITTYCODE APPLICATION

	Level-split 2 MiB rolling diagnostic file logger under <DataRoot>/log/ with secret redaction

    File    : desktop/logger.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 07:35
	Note	: Ensures -H=windowsgui desktop builds preserve sanitized info/error rolling logs inside DataLocal.LogDir().
*/

package desktop

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"wittycode/core"
)

// region Constants & Patterns ----------------------------------------------

// rollingLogMaxBytes caps each 0-based daily log shard at 2 MiB per docs/layout_spec.md §1.1.
// rollingLogMaxBytes 按 docs/layout_spec.md §1.1 锁定单个每日日志分片上限为 2 MiB。
const rollingLogMaxBytes int64 = 2 << 20

// logSecretPatterns redacts API keys, bearer tokens, cloud/GitHub credentials, and token query/log values before writing logs to disk.
// logSecretPatterns 在诊断日志落盘前脱敏常见 API Key、Bearer/OAuth 令牌、云厂商密钥及 token= 参数，确保 log/ 目录零明文密钥。
var logSecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._\-]{8,}`),
	regexp.MustCompile(`\b(sk-[A-Za-z0-9_\-]{12,}|xai-[A-Za-z0-9_\-]{12,}|AIza[0-9A-Za-z_\-]{16,}|ghp_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,}|gho_[A-Za-z0-9]{16,}|AKIA[0-9A-Z]{16})\b`),
	regexp.MustCompile(`(?i)((?:x-api-key|api[_-]?key|refresh[_-]?token|access[_-]?token|[?&]token|\btoken)\s*[:=]\s*["']?)([^\s"',;)}\]]{6,})`),
}

// nonErrorLogPatterns filters out benign status lines such as "0 errors" or "err: nil" so they are not duplicated into error.*.log.
// nonErrorLogPatterns 过滤诸如 "0 errors" 或 "err: nil" 等正常状态输出，避免误判归档进 error.*.log。
var nonErrorLogPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b0\s+errors?\b`),
	regexp.MustCompile(`(?i)\berrors?\s*[:=]\s*0\b`),
	regexp.MustCompile(`(?i)\berr(?:or)?\s*[:=]\s*(?:nil|<nil>|none)\b`),
	regexp.MustCompile(`(?i)\bno\s+errors?\b`),
}

// errorLogPattern matches genuine error, failure, panic, or fatal markers at token boundaries.
// errorLogPattern 在词边界匹配真实错误、失败、panic 或 fatal 关键词。
var errorLogPattern = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_])(error|err:|failed|failure|panic|fatal)(?:$|[^a-z0-9_])`)

//endregion -----------------------------------------------------------------
// region Rolling File Logger -----------------------------------------------

// rollingFileLogger writes sanitized info and error log shards under <DataRoot>/log/{info,error}.YYYYMMDD.XXXX.log.
// Each write appends and closes immediately so Windows test directories and external log readers never hit file locks.
// rollingFileLogger 将脱敏后的诊断日志按 2 MiB 分片滚动写入 <DataRoot>/log/{info,error}.YYYYMMDD.XXXX.log，每次追加后立即释放句柄以免 Windows 文件锁冲突。
type rollingFileLogger struct {
	local *core.DataLocal
	nowFn func() time.Time

	mu            sync.Mutex
	closed        bool
	crashAttached bool
	infoDay       string
	infoShard     uint32
	errDay        string
	errShard      uint32
}

// bestEffortLogWriter writes to primary first and mirrors to an optional secondary writer (such as os.Stderr) without allowing secondary write failures to short-circuit primary logging.
// bestEffortLogWriter 先写入主日志落盘器再尽力镜像到次级输出（如 os.Stderr），防止 Windows -H=windowsgui 无控制台句柄错误导致 io.MultiWriter 短路丢日志。
type bestEffortLogWriter struct {
	primary io.Writer
	mirror  io.Writer
}

// newBestEffortLogWriter wraps primary and an optional best-effort mirror writer.
// newBestEffortLogWriter 构造优先保障主日志落盘、忽略次级输出错误的双路日志写入器。
func newBestEffortLogWriter(primary, mirror io.Writer) io.Writer {
	return &bestEffortLogWriter{primary: primary, mirror: mirror}
}

// Write forwards p to primary first and mirrors to mirror ignoring mirror errors (e.g. ERROR_INVALID_HANDLE under -H=windowsgui).
// Write 先保证主文件日志完整落盘，再尽力镜像至控制台输出并忽略无控制台时的句柄错误。
func (w *bestEffortLogWriter) Write(p []byte) (int, error) {
	if w == nil {
		return len(p), nil
	}
	var err error
	if w.primary != nil {
		_, err = w.primary.Write(p)
	}
	if w.mirror != nil {
		_, _ = w.mirror.Write(p)
	}
	return len(p), err
}

// newRollingFileLogger constructs a rollingFileLogger bound to local's locked log/ directory.
// newRollingFileLogger 构造绑定到 DataLocal.LogDir() 的分级滚动诊断日志写入器。
func newRollingFileLogger(local *core.DataLocal) *rollingFileLogger {
	return &rollingFileLogger{
		local: local,
		nowFn: time.Now,
	}
}

// Write implements io.Writer so Go's standard log package mirrors sanitized diagnostic records into <DataRoot>/log/.
// Write 实现 io.Writer 接口，将标准库 log 输出自动脱敏并按级别分片落盘至 <DataRoot>/log/。
func (l *rollingFileLogger) Write(p []byte) (int, error) {
	if l == nil || l.local == nil || len(p) == 0 {
		return len(p), nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return len(p), nil
	}

	sanitized := sanitizeLogLine(string(p))
	if !strings.HasSuffix(sanitized, "\n") {
		sanitized += "\n"
	}
	day := l.nowFn().Format("20060102")
	_ = l.appendToLevelLocked(day, false, sanitized)
	if isErrorLogLine(sanitized) {
		_ = l.appendToLevelLocked(day, true, sanitized)
	}
	return len(p), nil
}

// AttachCrashOutput binds Go's runtime crash reporter (debug.SetCrashOutput) to today's error log shard so unrecovered goroutine panics are captured even under -H=windowsgui.
// AttachCrashOutput 将 Go 运行时崩溃转储绑定至当日 error 日志分片，使 -H=windowsgui 下任何子协程未捕获 panic 均能落盘留证。
func (l *rollingFileLogger) AttachCrashOutput() {
	if l == nil || l.local == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	day := l.nowFn().Format("20060102")
	path, err := l.local.LogErrorFile(day, 0)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	setErr := debug.SetCrashOutput(f, debug.CrashOptions{})
	_ = f.Close()
	if setErr == nil {
		l.crashAttached = true
	}
}

// Close marks the rolling logger inactive and detaches runtime crash output so Windows directories release all handles cleanly.
// Close 标记滚动日志写入器已关闭并解除运行时崩溃输出句柄绑定，确保退出与临时目录清理零文件锁残留。
func (l *rollingFileLogger) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	l.closed = true
	attached := l.crashAttached
	l.crashAttached = false
	l.mu.Unlock()
	if attached {
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
	}
	return nil
}

// RecordPanic persists a sanitized panic value and stack trace directly into both info and error rolling logs.
// RecordPanic 将未捕获崩溃信息与调用栈脱敏后直接写入 info 与 error 滚动日志，补齐 -H=windowsgui 下 stderr 不可见的黑匣子盲区。
func (l *rollingFileLogger) RecordPanic(val any, stack []byte) {
	if l == nil || l.local == nil {
		return
	}
	cleanStack := sanitizeLogLine(strings.TrimSpace(strings.ReplaceAll(string(stack), "\r\n", "\n")))
	msg := "FATAL PANIC: " + cleanStack
	if val != nil {
		valStr := sanitizeLogLine(strings.TrimSpace(fmt.Sprint(val)))
		if cleanStack != "" {
			msg = "FATAL PANIC: " + valStr + "\n" + cleanStack
		} else {
			msg = "FATAL PANIC: " + valStr
		}
	}
	_, _ = l.Write([]byte(msg))
}

// appendToLevelLocked selects the active <2 MiB shard for day (starting from the cached shard index) and appends line atomically with 0600 permissions.
// appendToLevelLocked 从缓存的活动分片号起按日期与级别定位未超过 2 MiB 上限的分片，并以 0600 权限安全追加单条脱敏日志。
func (l *rollingFileLogger) appendToLevelLocked(day string, isError bool, line string) error {
	startShard := uint32(0)
	if isError {
		if l.errDay == day {
			startShard = l.errShard
		} else {
			l.errDay = day
			l.errShard = 0
		}
	} else {
		if l.infoDay == day {
			startShard = l.infoShard
		} else {
			l.infoDay = day
			l.infoShard = 0
		}
	}
	var targetPath string
	var chosenShard uint32
	for shard := startShard; shard < 10000; shard++ {
		var path string
		var err error
		if isError {
			path, err = l.local.LogErrorFile(day, shard)
		} else {
			path, err = l.local.LogInfoFile(day, shard)
		}
		if err != nil {
			return err
		}
		info, statErr := os.Stat(path)
		if statErr != nil || info.Size()+int64(len(line)) <= rollingLogMaxBytes {
			targetPath = path
			chosenShard = shard
			break
		}
	}
	if targetPath == "" {
		return nil
	}
	if isError {
		l.errShard = chosenShard
	} else {
		l.infoShard = chosenShard
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString(line)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// sanitizeLogLine strips bearer tokens, cloud/GitHub keys, and query/log token values from a diagnostic log string.
// sanitizeLogLine 清除诊断日志行中的 Bearer 令牌、常见模型/云端 API Key 与 token= 参数，防止凭据误写入本地日志。
func sanitizeLogLine(raw string) string {
	out := raw
	out = logSecretPatterns[0].ReplaceAllString(out, "${1}[REDACTED]")
	out = logSecretPatterns[1].ReplaceAllString(out, "[REDACTED]")
	out = logSecretPatterns[2].ReplaceAllString(out, "${1}[REDACTED]")
	return out
}

// isErrorLogLine identifies genuine error, failure, or panic lines while filtering out benign "0 errors" / "err: nil" lines.
// isErrorLogLine 识别包含真实错误、失败或崩溃关键词的日志行并排除 "0 errors"/"err: nil" 等正常消息，同步归档至 error.*.log。
func isErrorLogLine(line string) bool {
	cleaned := line
	for _, pat := range nonErrorLogPatterns {
		cleaned = pat.ReplaceAllString(cleaned, " ")
	}
	return errorLogPattern.MatchString(cleaned)
}

//endregion -----------------------------------------------------------------
