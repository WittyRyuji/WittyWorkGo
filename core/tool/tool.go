/*
    WITTYCODE APPLICATION

	Layer 1 pure-Go text encoding detection, lossless transcoding, and binary file sniffing contracts

    File    : core/tool/tool.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/18 - 10:00
	Note	: Layer 1 package; imports only stdlib, core/locale, and official pure-Go golang.org/x/text (CGO_ENABLED=0).
*/

package tool

import (
	"errors"
	"strings"
)

// region Encoding Contract -------------------------------------------------

// Encoding identifies a canonical lossless text encoding supported by PRO editor and workspace tools.
// Encoding 标识 PRO 编辑器与工作区文件工具支持的标准无损文本编码类型。
type Encoding string

const (
	// EncodingUTF8 represents UTF-8 without a byte order mark (default for new files).
	// EncodingUTF8 表示无 BOM 的标准 UTF-8 编码（新建文件默认编码）。
	EncodingUTF8 Encoding = "utf-8"
	// EncodingUTF8BOM represents UTF-8 prefixed with the EF BB BF byte order mark.
	// EncodingUTF8BOM 表示带有 EF BB BF 字节序标记的 UTF-8 编码。
	EncodingUTF8BOM Encoding = "utf-8-bom"
	// EncodingUTF16LE represents little-endian UTF-16 with FF FE BOM.
	// EncodingUTF16LE 表示带 FF FE BOM 的小端 UTF-16 编码。
	EncodingUTF16LE Encoding = "utf-16le"
	// EncodingUTF16BE represents big-endian UTF-16 with FE FF BOM.
	// EncodingUTF16BE 表示带 FE FF BOM 的大端 UTF-16 编码。
	EncodingUTF16BE Encoding = "utf-16be"
	// EncodingGB18030 represents GB18030 (binary-compatible superset of GBK and GB2312).
	// EncodingGB18030 表示简体中文 GB18030 编码（严格二进制超集，兼容 GBK 与 GB2312）。
	EncodingGB18030 Encoding = "gb18030"
	// EncodingBig5 represents Traditional Chinese Big5 encoding.
	// EncodingBig5 表示繁体中文 Big5 编码。
	EncodingBig5 Encoding = "big5"
	// EncodingShiftJIS represents Japanese Shift_JIS encoding.
	// EncodingShiftJIS 表示日文 Shift_JIS 编码。
	EncodingShiftJIS Encoding = "shift_jis"
	// EncodingWindows1252 represents Western European Windows-1252 (CP1252) encoding.
	// EncodingWindows1252 表示西欧 Windows-1252（CP1252）单字节编码。
	EncodingWindows1252 Encoding = "windows-1252"
)

// DecodedText holds the decoded UTF-8 view of a disk file together with its detected source encoding metadata.
// DecodedText 保存磁盘文件解码后的 UTF-8 文本正文及其原始编码、BOM、二进制标记与置信度元数据。
type DecodedText struct {
	Content    string   `json:"content"`
	Encoding   Encoding `json:"encoding"`
	HasBOM     bool     `json:"hasBom"`
	IsBinary   bool     `json:"isBinary"`
	Confidence float64  `json:"confidence"`
}

var (
	// ErrBinaryFile indicates a file contains raw binary payloads and cannot be safely edited as text.
	// ErrBinaryFile 表示文件为真二进制内容，禁止按文本解码或覆盖保存。
	ErrBinaryFile = errors.New("tool: binary file cannot be decoded as text")
	// ErrUnrepresentableChar indicates one or more characters cannot be represented in the target encoding without data loss.
	// ErrUnrepresentableChar 表示文本中存在目标编码无法表示的字符，拒绝静默降级为 ??? 造成乱码丢字。
	ErrUnrepresentableChar = errors.New("tool: character cannot be represented in target encoding")
	// ErrUnknownEncoding indicates an unrecognized or unsupported text encoding identifier.
	// ErrUnknownEncoding 表示未识别或不受支持的文本编码名称。
	ErrUnknownEncoding = errors.New("tool: unsupported text encoding")
)

// SupportedEncodings returns the canonical ordered list of lossless encodings offered in the PRO editor.
// SupportedEncodings 返回 PRO 编辑器支持的标准无损编码有序列表。
func SupportedEncodings() []Encoding {
	return []Encoding{
		EncodingUTF8,
		EncodingUTF8BOM,
		EncodingUTF16LE,
		EncodingUTF16BE,
		EncodingGB18030,
		EncodingBig5,
		EncodingShiftJIS,
		EncodingWindows1252,
	}
}

// ParseEncoding maps a canonical name or common alias (such as gbk, cp936, sjis, latin1) to a supported Encoding.
// ParseEncoding 将标准编码名或常见别名（如 gbk、cp936、sjis、latin1）规范化为受支持的 Encoding 枚举值。
func ParseEncoding(raw string) (Encoding, error) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	norm = strings.ReplaceAll(norm, "_", "-")
	switch norm {
	case "", "utf-8", "utf8":
		return EncodingUTF8, nil
	case "utf-8-bom", "utf8-bom", "utf-8-sig":
		return EncodingUTF8BOM, nil
	case "utf-16le", "utf16le", "utf-16-le":
		return EncodingUTF16LE, nil
	case "utf-16be", "utf16be", "utf-16-be":
		return EncodingUTF16BE, nil
	case "gb18030", "gbk", "gb2312", "cp936", "ms936":
		return EncodingGB18030, nil
	case "big5", "cp950", "big5-hkscs":
		return EncodingBig5, nil
	case "shift-jis", "shiftjis", "sjis", "cp932", "ms932", "windows-31j":
		return EncodingShiftJIS, nil
	case "windows-1252", "cp1252", "iso-8859-1", "latin1", "latin-1":
		return EncodingWindows1252, nil
	default:
		return "", ErrUnknownEncoding
	}
}

//endregion -----------------------------------------------------------------
