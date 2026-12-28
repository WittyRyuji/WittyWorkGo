/*
    WITTYCODE APPLICATION

	Strongly-typed cross-platform ID codecs (Base36 / Base62) and date bucket validators

    File    : core/id_codec.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:10
	Note	: Generates NTFS case-insensitive safe Base36 IDs and Base62 cloud UserIDs with rejection sampling.
*/

package core

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"
)

// region Constants & Types -------------------------------------------------

const (
	// base36Alphabet defines the lowercase NTFS-safe alphabet for local directory and file IDs.
	// base36Alphabet 定义面向本地文件名、兼容 Windows NTFS 大小写不敏感的纯小写 Base36 字符集。
	base36Alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"

	// base62Alphabet defines the case-sensitive alphabet for cloud UserID values.
	// base62Alphabet 定义用于云端 UserID 的区分大小写 Base62 字符集。
	base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

	// DefaultProjectID is the reserved ProjectID for the shared built-in default project (<DataRoot>/workspace/default).
	// DefaultProjectID 是内置默认项目（<DataRoot>/workspace/default）的保留项目 ID，绝不会由随机生成器重复抽中。
	DefaultProjectID ProjectID = "defa-ult0"
)

// SessionID is a 12-character lowercase Base36 identifier formatted as "xxxx-xxxx-xxxx".
// SessionID 是格式化为 "xxxx-xxxx-xxxx" 的 12 位小写 Base36 会话标识。
type SessionID string

// ProjectID is an 8-character lowercase Base36 identifier formatted as "xxxx-xxxx".
// ProjectID 是格式化为 "xxxx-xxxx" 的 8 位小写 Base36 物理项目标识。
type ProjectID string

// WorkspaceID is an 8-character lowercase Base36 identifier formatted as "xxxx-xxxx".
// WorkspaceID 是格式化为 "xxxx-xxxx" 的 8 位小写 Base36 逻辑工作区标识。
type WorkspaceID string

// MemoryID is a 4-character lowercase Base36 identifier used inside daily memory buckets ("mem.xxxx.md").
// MemoryID 是用于每日记忆分桶文件（"mem.xxxx.md"）的 4 位小写 Base36 标识。
type MemoryID string

// UserID is an 8-character case-sensitive Base62 cloud account identifier ("xxxxxxxx").
// UserID 是用于云端账号体系的 8 位区分大小写 Base62 标识。
type UserID string

//endregion -----------------------------------------------------------------
// region Constructors (New<Type>) ------------------------------------------

// NewSessionID generates a cryptographically random SessionID ("xxxx-xxxx-xxxx").
// NewSessionID 使用密码学安全随机数生成新的会话 ID（"xxxx-xxxx-xxxx"）。
func NewSessionID() (SessionID, error) {
	raw, err := randomAlphabet(base36Alphabet, 12)
	if err != nil {
		return "", fmt.Errorf("new session id: %w", err)
	}
	return SessionID(raw[0:4] + "-" + raw[4:8] + "-" + raw[8:12]), nil
}

// NewProjectID generates a cryptographically random ProjectID ("xxxx-xxxx"), redrawing if it collides with DefaultProjectID.
// NewProjectID 使用密码学安全随机数生成新的物理项目 ID（"xxxx-xxxx"），若命中保留默认项目 ID 则自动重抽。
func NewProjectID() (ProjectID, error) {
	for {
		raw, err := randomAlphabet(base36Alphabet, 8)
		if err != nil {
			return "", fmt.Errorf("new project id: %w", err)
		}
		id := ProjectID(raw[0:4] + "-" + raw[4:8])
		if id != DefaultProjectID {
			return id, nil
		}
	}
}

// NewWorkspaceID generates a cryptographically random WorkspaceID ("xxxx-xxxx").
// NewWorkspaceID 使用密码学安全随机数生成新的逻辑工作区 ID（"xxxx-xxxx"）。
func NewWorkspaceID() (WorkspaceID, error) {
	raw, err := randomAlphabet(base36Alphabet, 8)
	if err != nil {
		return "", fmt.Errorf("new workspace id: %w", err)
	}
	return WorkspaceID(raw[0:4] + "-" + raw[4:8]), nil
}

// NewMemoryID generates a cryptographically random MemoryID ("xxxx").
// NewMemoryID 使用密码学安全随机数生成新的单日记忆 ID（"xxxx"）。
func NewMemoryID() (MemoryID, error) {
	raw, err := randomAlphabet(base36Alphabet, 4)
	if err != nil {
		return "", fmt.Errorf("new memory id: %w", err)
	}
	return MemoryID(raw), nil
}

// NewUserID generates a cryptographically random case-sensitive Base62 UserID ("xxxxxxxx").
// NewUserID 使用密码学安全随机数生成新的区分大小写 Base62 云端用户 ID。
func NewUserID() (UserID, error) {
	raw, err := randomAlphabet(base62Alphabet, 8)
	if err != nil {
		return "", fmt.Errorf("new user id: %w", err)
	}
	return UserID(raw), nil
}

//endregion -----------------------------------------------------------------
// region Parsers & Validators (<Type><Action>) -----------------------------

// SessionIDParse trims, validates, and returns a typed SessionID.
// SessionIDParse 去除首尾空白、校验格式并返回强类型 SessionID。
func SessionIDParse(raw string) (SessionID, error) {
	id := SessionID(strings.TrimSpace(raw))
	if err := SessionIDValidate(id); err != nil {
		return "", err
	}
	return id, nil
}

// SessionIDValidate verifies that id matches the lowercase Base36 "xxxx-xxxx-xxxx" format.
// SessionIDValidate 校验 id 是否严格符合小写 Base36 的 "xxxx-xxxx-xxxx" 格式。
func SessionIDValidate(id SessionID) error {
	s := string(id)
	if len(s) != 14 || s[4] != '-' || s[9] != '-' {
		return fmt.Errorf("%w: session id %q", ErrInvalidID, s)
	}
	if !isLowerBase36(s[0:4]) || !isLowerBase36(s[5:9]) || !isLowerBase36(s[10:14]) {
		return fmt.Errorf("%w: session id %q", ErrInvalidID, s)
	}
	return nil
}

// ProjectIDParse trims, validates, and returns a typed ProjectID.
// ProjectIDParse 去除首尾空白、校验格式并返回强类型 ProjectID。
func ProjectIDParse(raw string) (ProjectID, error) {
	id := ProjectID(strings.TrimSpace(raw))
	if err := ProjectIDValidate(id); err != nil {
		return "", err
	}
	return id, nil
}

// ProjectIDValidate verifies that id matches the lowercase Base36 "xxxx-xxxx" format.
// ProjectIDValidate 校验 id 是否严格符合小写 Base36 的 "xxxx-xxxx" 格式。
func ProjectIDValidate(id ProjectID) error {
	s := string(id)
	if len(s) != 9 || s[4] != '-' || !isLowerBase36(s[0:4]) || !isLowerBase36(s[5:9]) {
		return fmt.Errorf("%w: project id %q", ErrInvalidID, s)
	}
	return nil
}

// WorkspaceIDParse trims, validates, and returns a typed WorkspaceID.
// WorkspaceIDParse 去除首尾空白、校验格式并返回强类型 WorkspaceID。
func WorkspaceIDParse(raw string) (WorkspaceID, error) {
	id := WorkspaceID(strings.TrimSpace(raw))
	if err := WorkspaceIDValidate(id); err != nil {
		return "", err
	}
	return id, nil
}

// WorkspaceIDValidate verifies that id matches the lowercase Base36 "xxxx-xxxx" format.
// WorkspaceIDValidate 校验 id 是否严格符合小写 Base36 的 "xxxx-xxxx" 格式。
func WorkspaceIDValidate(id WorkspaceID) error {
	s := string(id)
	if len(s) != 9 || s[4] != '-' || !isLowerBase36(s[0:4]) || !isLowerBase36(s[5:9]) {
		return fmt.Errorf("%w: workspace id %q", ErrInvalidID, s)
	}
	return nil
}

// MemoryIDParse trims, validates, and returns a typed MemoryID.
// MemoryIDParse 去除首尾空白、校验格式并返回强类型 MemoryID。
func MemoryIDParse(raw string) (MemoryID, error) {
	id := MemoryID(strings.TrimSpace(raw))
	if err := MemoryIDValidate(id); err != nil {
		return "", err
	}
	return id, nil
}

// MemoryIDValidate verifies that id is a 4-character lowercase Base36 string.
// MemoryIDValidate 校验 id 是否严格符合 4 位小写 Base36 格式。
func MemoryIDValidate(id MemoryID) error {
	s := string(id)
	if len(s) != 4 || !isLowerBase36(s) {
		return fmt.Errorf("%w: memory id %q", ErrInvalidID, s)
	}
	return nil
}

// UserIDParse trims, validates, and returns a typed case-sensitive Base62 UserID.
// UserIDParse 去除首尾空白、校验格式并返回强类型区分大小写 Base62 UserID。
func UserIDParse(raw string) (UserID, error) {
	id := UserID(strings.TrimSpace(raw))
	if err := UserIDValidate(id); err != nil {
		return "", err
	}
	return id, nil
}

// UserIDValidate verifies that id is an 8-character Base62 string.
// UserIDValidate 校验 id 是否严格符合 8 位 Base62 格式。
func UserIDValidate(id UserID) error {
	s := string(id)
	if len(s) != 8 || !isBase62(s) {
		return fmt.Errorf("%w: user id %q", ErrInvalidID, s)
	}
	return nil
}

// DayFormat formats t into the uniform 6-character YYMMDD daily bucket string.
// DayFormat 将时间 t 格式化为统一的 6 位 YYMMDD 每日分桶目录名。
func DayFormat(t time.Time) string {
	return t.Format("060102")
}

// DayValidate verifies that day is a valid 6-digit calendar date in YYMMDD format.
// DayValidate 校验 day 是否为合法的 6 位 YYMMDD 日历日期。
func DayValidate(day string) error {
	if len(day) != 6 || !isDigits(day) {
		return fmt.Errorf("%w: %q", ErrInvalidDay, day)
	}
	if _, err := time.Parse("060102", day); err != nil {
		return fmt.Errorf("%w: %q", ErrInvalidDay, day)
	}
	return nil
}

// LogDayFormat formats t into the 8-character YYYYMMDD diagnostic log date string.
// LogDayFormat 将时间 t 格式化为 8 位 YYYYMMDD 诊断日志日期字符串。
func LogDayFormat(t time.Time) string {
	return t.Format("20060102")
}

// LogDayValidate verifies that day is a valid 8-digit calendar date in YYYYMMDD format.
// LogDayValidate 校验 day 是否为合法的 8 位 YYYYMMDD 日志日历日期。
func LogDayValidate(day string) error {
	if len(day) != 8 || !isDigits(day) {
		return fmt.Errorf("%w: %q", ErrInvalidDay, day)
	}
	if _, err := time.Parse("20060102", day); err != nil {
		return fmt.Errorf("%w: %q", ErrInvalidDay, day)
	}
	return nil
}

//endregion -----------------------------------------------------------------
// region Internal Codec Helpers --------------------------------------------

// randomAlphabet produces n uniformly distributed characters from alphabet via rejection sampling.
// randomAlphabet 使用拒绝采样从字符集 alphabet 中生成 n 个无模偏差的密码学随机字符。
func randomAlphabet(alphabet string, n int) (string, error) {
	base := byte(len(alphabet))
	// Reject bytes >= maxValid so byte%base is strictly uniform without modulo bias.
	maxValid := byte(256 - (256 % int(base)))
	out := make([]byte, 0, n)
	buf := make([]byte, n*2)

	for len(out) < n {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			if b >= maxValid {
				continue
			}
			out = append(out, alphabet[b%base])
			if len(out) == n {
				break
			}
		}
	}
	return string(out), nil
}

// isLowerBase36 reports whether every byte in s is within [0-9a-z].
// isLowerBase36 判断字符串 s 是否全部由小写 Base36 字符（0-9、a-z）组成。
func isLowerBase36(s string) bool {
	for i := range len(s) {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') {
			continue
		}
		return false
	}
	return true
}

// isBase62 reports whether every byte in s is within [0-9A-Za-z].
// isBase62 判断字符串 s 是否全部由 Base62 字符（0-9、A-Z、a-z）组成。
func isBase62(s string) bool {
	for i := range len(s) {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			continue
		}
		return false
	}
	return true
}

// isDigits reports whether every byte in s is an ASCII decimal digit.
// isDigits 判断字符串 s 是否全部由 ASCII 十进制数字组成。
func isDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

//endregion -----------------------------------------------------------------
