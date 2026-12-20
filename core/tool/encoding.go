/*
    WITTYCODE APPLICATION

	Pure-Go binary sniffing, BOM/header/byte-scoring encoding detection, and strict lossless encoder

    File    : core/tool/encoding.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/18 - 10:05
	Note	: Built on golang.org/x/text/encoding; never silently substitutes '?' on unrepresentable runes.
*/

package tool

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	xenc "golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	xunicode "golang.org/x/text/encoding/unicode"
)

// region Constants & Patterns ----------------------------------------------

var (
	// binaryExtBlacklist lists extensions that must always be treated as non-editable binary payloads unless overridden.
	// binaryExtBlacklist 列出默认按真二进制只读处理的文件扩展名黑名单。
	binaryExtBlacklist = map[string]bool{
		".exe": true, ".dll": true, ".so": true, ".dylib": true, ".bin": true,
		".obj": true, ".o": true, ".a": true, ".lib": true, ".pdb": true,
		".zip": true, ".gz": true, ".tgz": true, ".tar": true, ".7z": true, ".rar": true, ".xz": true,
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true, ".ico": true,
		".pdf": true, ".docx": true, ".xlsx": true, ".xls": true, ".pptx": true, ".doc": true, ".ppt": true,
		".mp4": true, ".mkv": true, ".avi": true, ".mov": true, ".webm": true, ".flv": true,
		".mp3": true, ".wav": true, ".flac": true, ".ogg": true, ".m4a": true,
		".wasm": true, ".ttf": true, ".otf": true, ".woff": true, ".woff2": true,
		".db": true, ".sqlite": true, ".sqlite3": true, ".pyc": true, ".class": true, ".jar": true,
	}

	// knownTextExts lists common source, config, and prose extensions that guide fallback text scoring.
	// knownTextExts 列出常见可编辑源码与配置后缀，用于辅助旧编码文本打分。
	knownTextExts = map[string]bool{
		".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
		".py": true, ".pyw": true, ".rs": true, ".java": true, ".kt": true, ".cs": true, ".cpp": true,
		".cc": true, ".cxx": true, ".c": true, ".h": true, ".hpp": true, ".rb": true, ".php": true,
		".swift": true, ".scala": true, ".lua": true, ".sh": true, ".bash": true, ".zsh": true,
		".ps1": true, ".psm1": true, ".bat": true, ".cmd": true, ".sql": true, ".json": true,
		".yaml": true, ".yml": true, ".toml": true, ".ini": true, ".cfg": true, ".conf": true,
		".env": true, ".xml": true, ".html": true, ".htm": true, ".css": true, ".scss": true,
		".less": true, ".md": true, ".markdown": true, ".mdx": true, ".txt": true, ".csv": true,
		".tsv": true, ".log": true, ".properties": true, ".gradle": true, ".cmake": true, ".mk": true,
	}

	// headerPythonCodingRe detects PEP 263 coding comments in the first two lines of source files.
	// headerPythonCodingRe 识别源码前两行中的 Python PEP 263 coding 编码声明。
	headerPythonCodingRe = regexp.MustCompile(`(?i)coding[:=]\s*([-\w.]+)`)
	// headerXMLEncodingRe detects XML prolog encoding="..." declarations.
	// headerXMLEncodingRe 识别 XML 文件头中的 encoding="..." 编码声明。
	headerXMLEncodingRe = regexp.MustCompile(`(?i)<\?xml[^>]*encoding\s*=\s*["']([^"']+)["']`)
	// headerHTMLCharsetRe detects HTML <meta charset=...> declarations.
	// headerHTMLCharsetRe 识别 HTML 文件头中的 <meta charset=...> 编码声明。
	headerHTMLCharsetRe = regexp.MustCompile(`(?i)<meta[^>]*charset\s*=\s*["']?\s*([-\w.]+)`)
)

//endregion -----------------------------------------------------------------
// region Detection & Decoding ----------------------------------------------

// IsBinaryExt reports whether filename's extension is in the default binary blacklist and not explicitly whitelisted.
// IsBinaryExt 判断文件名后缀是否命中默认二进制黑名单（且未被自定义文本后缀显式放行）。
func IsBinaryExt(filename string, extraTextExts ...string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	if ext == "" {
		return false
	}
	if hasCustomExt(ext, extraTextExts) {
		return false
	}
	return binaryExtBlacklist[ext]
}

// DetectAndDecode inspects raw bytes and filename to either flag a true binary file or decode text losslessly.
// Priority: binary blacklist -> UTF-16/UTF-8 BOM -> NUL byte guard -> strict UTF-8 -> header declaration -> multi-encoding byte scoring.
// DetectAndDecode 按「二进制黑名单 → BOM → NUL 拦截 → 严格 UTF-8 → 文件头声明 → 多编码字节打分」优先级探测并解码文本。
func DetectAndDecode(raw []byte, filename string, extraTextExts ...string) DecodedText {
	if IsBinaryExt(filename, extraTextExts...) {
		return DecodedText{IsBinary: true}
	}
	if len(raw) == 0 {
		return DecodedText{Encoding: EncodingUTF8, Confidence: 1.0}
	}

	// 1. UTF-8 BOM (EF BB BF).
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		if bytes.IndexByte(raw[3:], 0) < 0 && utf8.Valid(raw[3:]) {
			return DecodedText{
				Content:    string(raw[3:]),
				Encoding:   EncodingUTF8BOM,
				HasBOM:     true,
				Confidence: 1.0,
			}
		}
	}

	// 2. UTF-16 LE/BE BOM (checked before NUL guard because UTF-16 legitimately contains 0x00 bytes).
	if len(raw) >= 2 && len(raw)%2 == 0 {
		if raw[0] == 0xFF && raw[1] == 0xFE {
			if decoded, err := decodeUTF16(raw, xunicode.LittleEndian); err == nil {
				return DecodedText{
					Content:    decoded,
					Encoding:   EncodingUTF16LE,
					HasBOM:     true,
					Confidence: 1.0,
				}
			}
		}
		if raw[0] == 0xFE && raw[1] == 0xFF {
			if decoded, err := decodeUTF16(raw, xunicode.BigEndian); err == nil {
				return DecodedText{
					Content:    decoded,
					Encoding:   EncodingUTF16BE,
					HasBOM:     true,
					Confidence: 1.0,
				}
			}
		}
	}

	// 3. True binary guard: any NUL byte without valid UTF-16 BOM -> read-only binary.
	if bytes.IndexByte(raw, 0) >= 0 {
		return DecodedText{IsBinary: true}
	}

	// 4. Strict UTF-8 check BEFORE header comment/meta sniffing so valid UTF-8 source files containing
	// literal "<meta charset=...>" or "encoding:" strings are never misdecoded as legacy encodings.
	if utf8.Valid(raw) {
		return DecodedText{
			Content:    string(raw),
			Encoding:   EncodingUTF8,
			Confidence: 1.0,
		}
	}

	// 5. Explicit file header declaration (Python PEP 263, XML encoding, HTML charset) for non-UTF-8 byte streams.
	if declared, ok := sniffDeclaredEncoding(raw); ok && declared != EncodingUTF8 {
		if dec, err := DecodeWithEncoding(raw, declared); err == nil && !strings.ContainsRune(dec.Content, utf8.RuneError) {
			dec.Confidence = 0.98
			return dec
		}
	}

	// 6. Legacy multi-encoding byte scorer (GB18030, Big5, Shift_JIS, Windows-1252).
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	isKnownText := knownTextExts[ext] || hasCustomExt(ext, extraTextExts)
	best, bestScore := scoreLegacyEncodings(raw)
	if bestScore < 0 && !isKnownText {
		return DecodedText{IsBinary: true}
	}
	if best.Encoding == "" {
		return DecodedText{IsBinary: true}
	}
	return best
}

// DecodeWithEncoding decodes raw bytes explicitly using the caller-specified Encoding.
// DecodeWithEncoding 按用户显式指定的 Encoding 重新解码原始文件字节流（供「以其他编码重新打开」使用）。
func DecodeWithEncoding(raw []byte, enc Encoding) (DecodedText, error) {
	if len(raw) == 0 {
		return DecodedText{Encoding: enc, HasBOM: enc == EncodingUTF8BOM || enc == EncodingUTF16LE || enc == EncodingUTF16BE, Confidence: 1.0}, nil
	}
	switch enc {
	case EncodingUTF8:
		body := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		return DecodedText{Content: string(body), Encoding: EncodingUTF8, Confidence: 1.0}, nil
	case EncodingUTF8BOM:
		hasBOM := bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		body := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		return DecodedText{Content: string(body), Encoding: EncodingUTF8BOM, HasBOM: hasBOM, Confidence: 1.0}, nil
	case EncodingUTF16LE:
		s, err := decodeUTF16(raw, xunicode.LittleEndian)
		if err != nil {
			return DecodedText{}, err
		}
		hasBOM := len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE
		return DecodedText{Content: s, Encoding: EncodingUTF16LE, HasBOM: hasBOM, Confidence: 1.0}, nil
	case EncodingUTF16BE:
		s, err := decodeUTF16(raw, xunicode.BigEndian)
		if err != nil {
			return DecodedText{}, err
		}
		hasBOM := len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF
		return DecodedText{Content: s, Encoding: EncodingUTF16BE, HasBOM: hasBOM, Confidence: 1.0}, nil
	default:
		codec := legacyCodec(enc)
		if codec == nil {
			return DecodedText{}, fmt.Errorf("%w: %s", ErrUnknownEncoding, enc)
		}
		out, err := codec.NewDecoder().Bytes(raw)
		if err != nil {
			return DecodedText{}, err
		}
		return DecodedText{Content: string(out), Encoding: enc, Confidence: 1.0}, nil
	}
}

// EncodeStrict encodes UTF-8 text into enc losslessly (writing standard BOM for UTF-16/UTF-8-BOM), returning ErrUnrepresentableChar on data loss.
// EncodeStrict 将 UTF-8 文本严格无损编码回目标字符集（UTF-16/UTF-8-BOM 默认携带 BOM）；遇到不可表示字符时返回 ErrUnrepresentableChar。
func EncodeStrict(text string, enc Encoding) ([]byte, error) {
	return EncodeStrictWithBOM(text, enc, true)
}

// EncodeStrictWithBOM encodes UTF-8 text into enc losslessly while honoring includeBOM for UTF-16LE/BE files so BOM-less UTF-16 files stay BOM-less.
// EncodeStrictWithBOM 在严格无损编码的基础上保留原文件的 HasBOM 语义，避免无 BOM 的 UTF-16 文件在保存后被强行注入 BOM。
func EncodeStrictWithBOM(text string, enc Encoding, includeBOM bool) ([]byte, error) {
	if strings.IndexByte(text, 0) >= 0 {
		return nil, ErrBinaryFile
	}
	if !utf8.ValidString(text) {
		return nil, ErrBinaryFile
	}
	bomPolicy := xunicode.UseBOM
	if !includeBOM {
		bomPolicy = xunicode.IgnoreBOM
	}
	switch enc {
	case "", EncodingUTF8:
		return []byte(text), nil
	case EncodingUTF8BOM:
		out := make([]byte, 0, 3+len(text))
		out = append(out, 0xEF, 0xBB, 0xBF)
		out = append(out, text...)
		return out, nil
	case EncodingUTF16LE:
		return xunicode.UTF16(xunicode.LittleEndian, bomPolicy).NewEncoder().Bytes([]byte(text))
	case EncodingUTF16BE:
		return xunicode.UTF16(xunicode.BigEndian, bomPolicy).NewEncoder().Bytes([]byte(text))
	default:
		codec := legacyCodec(enc)
		if codec == nil {
			return nil, fmt.Errorf("%w: %s", ErrUnknownEncoding, enc)
		}
		encoded, err := codec.NewEncoder().Bytes([]byte(text))
		if err != nil {
			return nil, fmt.Errorf("%w (%s): %v", ErrUnrepresentableChar, enc, err)
		}
		// Double-check round-trip fidelity so no silent replacement rune can slip through.
		roundTrip, decErr := codec.NewDecoder().Bytes(encoded)
		if decErr != nil || string(roundTrip) != text {
			return nil, fmt.Errorf("%w (%s)", ErrUnrepresentableChar, enc)
		}
		return encoded, nil
	}
}

//endregion -----------------------------------------------------------------
// region Internal Helpers --------------------------------------------------

// legacyCodec returns the golang.org/x/text codec for non-UTF encodings.
// legacyCodec 返回非 UTF 历史字符集对应的 golang.org/x/text 编解码器。
func legacyCodec(enc Encoding) xenc.Encoding {
	switch enc {
	case EncodingGB18030:
		return simplifiedchinese.GB18030
	case EncodingBig5:
		return traditionalchinese.Big5
	case EncodingShiftJIS:
		return japanese.ShiftJIS
	case EncodingWindows1252:
		return charmap.Windows1252
	default:
		return nil
	}
}

// decodeUTF16 decodes UTF-16 LE/BE bytes (stripping a leading BOM if present) and rejects embedded NUL characters.
// decodeUTF16 解码 UTF-16 LE/BE 字节流（存在 BOM 时自动剥离）并拒绝解码后含内嵌 NUL 的异常内容。
func decodeUTF16(raw []byte, endian xunicode.Endianness) (string, error) {
	dec := xunicode.UTF16(endian, xunicode.UseBOM).NewDecoder()
	out, err := dec.Bytes(raw)
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(out, 0) >= 0 {
		return "", ErrBinaryFile
	}
	return string(out), nil
}

// sniffDeclaredEncoding inspects the first 1 KiB of raw for Python PEP 263, XML, or HTML charset headers.
// sniffDeclaredEncoding 扫描文件前 1 KiB 中的 Python coding、XML encoding 与 HTML charset 声明头。
func sniffDeclaredEncoding(raw []byte) (Encoding, bool) {
	headLen := len(raw)
	if headLen > 1024 {
		headLen = 1024
	}
	head := string(raw[:headLen])

	// Check Python PEP 263 coding directive only within the first two lines.
	lines := strings.SplitN(head, "\n", 3)
	firstTwo := lines[0]
	if len(lines) > 1 {
		firstTwo += "\n" + lines[1]
	}
	for _, re := range []*regexp.Regexp{headerPythonCodingRe, headerXMLEncodingRe, headerHTMLCharsetRe} {
		target := head
		if re == headerPythonCodingRe {
			target = firstTwo
		}
		if m := re.FindStringSubmatch(target); len(m) >= 2 {
			if enc, err := ParseEncoding(m[1]); err == nil {
				return enc, true
			}
		}
	}
	return "", false
}

// maxLegacyScoreSampleBytes bounds heuristic legacy-encoding scoring to the first 256 KiB so large files stay snappy.
// maxLegacyScoreSampleBytes 将旧字符集启发式打分样本限制在前 256 KiB 以内，避免大文件重复多轮全量解码卡顿。
const maxLegacyScoreSampleBytes = 256 * 1024

// scoreLegacyEncodings evaluates GB18030, Big5, Shift_JIS, and Windows-1252 candidates and selects the highest-scoring clean decode.
// scoreLegacyEncodings 对 GB18030、Big5、Shift_JIS 与 Windows-1252 进行解码质量打分，返回无替换错误且语言特征最吻合的结果。
func scoreLegacyEncodings(raw []byte) (DecodedText, float64) {
	sample := raw
	if len(sample) > maxLegacyScoreSampleBytes {
		cut := maxLegacyScoreSampleBytes
		// Backtrack to a safe ASCII byte (< 0x80) so we never slice a multi-byte GB18030/Big5/Shift_JIS character in half.
		minCut := max(cut-64, 0)
		for cut > minCut && raw[cut-1] >= 0x80 {
			cut--
		}
		sample = raw[:cut]
	}
	candidates := []Encoding{
		EncodingGB18030,
		EncodingShiftJIS,
		EncodingBig5,
		EncodingWindows1252,
	}
	type scoredCandidate struct {
		enc   Encoding
		text  string
		score float64
	}
	scored := make([]scoredCandidate, 0, len(candidates))
	for _, enc := range candidates {
		codec := legacyCodec(enc)
		if codec == nil {
			continue
		}
		out, err := codec.NewDecoder().Bytes(sample)
		if err != nil {
			continue
		}
		text := string(out)
		// When sampling a >256 KiB file without nearby ASCII boundaries, exempt one trailing U+FFFD from a split final multi-byte char.
		if len(sample) < len(raw) && strings.HasSuffix(text, "\uFFFD") {
			text = strings.TrimSuffix(text, "\uFFFD")
		}
		score, ok := evaluateDecodedScore(sample, text, enc)
		if !ok {
			continue
		}
		scored = append(scored, scoredCandidate{enc: enc, text: text, score: score})
	}
	if len(scored) == 0 {
		return DecodedText{}, -1e9
	}
	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})
	if len(sample) == len(raw) {
		top := scored[0]
		return DecodedText{
			Content:    top.text,
			Encoding:   top.enc,
			Confidence: 0.85,
		}, top.score
	}
	// For >256 KiB files, re-score full-file decodes across candidates so an ASCII header + binary tail
	// can never sneak through Windows-1252 using the ASCII sample score, while true legacy encodings still win cleanly.
	bestFull := DecodedText{}
	bestFullScore := -1e9
	foundFull := false
	for _, cand := range scored {
		if full, err := DecodeWithEncoding(raw, cand.enc); err == nil {
			if fullScore, ok := evaluateDecodedScore(raw, full.Content, cand.enc); ok {
				if !foundFull || fullScore > bestFullScore {
					full.Confidence = 0.85
					bestFull = full
					bestFullScore = fullScore
					foundFull = true
				}
			}
		}
	}
	if foundFull {
		return bestFull, bestFullScore
	}
	return DecodedText{}, -1e9
}

// evaluateDecodedScore computes a heuristic plausibility score normalized per input byte, rejecting invalid sequences and mojibake runs.
// evaluateDecodedScore 计算候选旧编码解码结果的字节归一化合理性分值，过滤非法 U+FFFD 序列、控制噪声与单字节西欧乱码连串。
func evaluateDecodedScore(raw []byte, s string, enc Encoding) (float64, bool) {
	var total, invalid, ctrl, nonASCII, latinRun int
	var score float64
	for _, r := range s {
		total++
		if r == utf8.RuneError {
			invalid++
			continue
		}
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' && r != '\f' {
			ctrl++
			score -= 12
			latinRun = 0
			continue
		}
		if r >= 0x7F && r <= 0x9F {
			ctrl++
			score -= 10
			latinRun = 0
			continue
		}
		if r < 0x7F {
			score += 0.6
			latinRun = 0
			continue
		}
		nonASCII++
		switch {
		case r >= 0x4E00 && r <= 0x9FFF:
			// CJK Unified Ideographs (2+ bytes per rune).
			score += 7.0
			latinRun = 0
		case r >= 0x3040 && r <= 0x30FF:
			// Japanese Hiragana / Katakana strongly favors Shift_JIS.
			if enc == EncodingShiftJIS {
				score += 10.0
			} else {
				score += 3.0
			}
			latinRun = 0
		case (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF01 && r <= 0xFF60):
			score += 5.0
			latinRun = 0
		case (r >= 0x00A0 && r <= 0x024F) || r == '€' || r == '—' || r == '–' || r == '“' || r == '”' || r == '’':
			if enc == EncodingWindows1252 {
				latinRun++
				if latinRun >= 3 {
					// Real Western prose rarely has 3+ consecutive high-byte Latin-1 symbols; that pattern indicates CJK mojibake.
					score -= 3.5
				} else {
					score += 1.6
				}
			} else {
				score += 0.4
				latinRun = 0
			}
		case unicode.IsPrint(r):
			score += 0.2
			latinRun = 0
		default:
			ctrl++
			score -= 8
			latinRun = 0
		}
	}
	if total == 0 || invalid > 0 {
		return -1e9, false
	}
	if float64(ctrl)/float64(total) > 0.10 {
		return -1e9, false
	}
	// Bonus for GB2312 Level-1 common Simplified Chinese lead/trail byte pairs when scoring GB18030.
	if enc == EncodingGB18030 && len(raw) >= 2 {
		gbPairs := 0
		for i := 0; i+1 < len(raw); i++ {
			if raw[i] >= 0xB0 && raw[i] <= 0xD7 && raw[i+1] >= 0xA1 && raw[i+1] <= 0xFE {
				gbPairs++
				i++
			}
		}
		score += float64(gbPairs) * 2.5
	}
	if enc == EncodingWindows1252 && nonASCII > 0 {
		score -= 0.5
	}
	return score / float64(max(1, len(raw))), true
}

// hasCustomExt reports whether normalized lowercase ext appears in extraTextExts (accepting with or without leading dot).
// hasCustomExt 检查扩展名是否命中用户自定义的可编辑文本后缀列表（兼容带点或不带点写法）。
func hasCustomExt(ext string, extraTextExts []string) bool {
	for _, item := range extraTextExts {
		norm := strings.ToLower(strings.TrimSpace(item))
		if norm == "" {
			continue
		}
		if !strings.HasPrefix(norm, ".") {
			norm = "." + norm
		}
		if norm == ext {
			return true
		}
	}
	return false
}

//endregion -----------------------------------------------------------------
