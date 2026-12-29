/*
    WITTYCODE APPLICATION

	Consolidated white-box unit tests for Layer 1 core/tool encoding detection, lossless transcoding, and binary sniffing

    File    : core/tool/tool_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/18 - 10:10
	Note	: Runs 100% offline under CGO_ENABLED=0 WITTYCODE_OFFLINE=1.
*/

package tool

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDetectDecodeAndLosslessRoundTrip verifies BOM, header declaration, UTF-8, GBK/GB18030, Big5, Shift_JIS, and Windows-1252 byte-for-byte preservation.
// TestDetectDecodeAndLosslessRoundTrip 验证 BOM、文件头声明、UTF-8、GBK/GB18030、Big5、Shift_JIS 与 Windows-1252 的探测及字节级无损往返。
func TestDetectDecodeAndLosslessRoundTrip(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		text     string
		enc      Encoding
		wantBOM  bool
	}{
		{
			name:     "utf8 plain",
			filename: "main.go",
			text:     "package main\n// 你好 WittyWorkGo\n",
			enc:      EncodingUTF8,
		},
		{
			name:     "utf8 with bom",
			filename: "config.json",
			text:     "{\"greeting\":\"你好\"}\n",
			enc:      EncodingUTF8BOM,
			wantBOM:  true,
		},
		{
			name:     "utf16le with bom",
			filename: "legacy.ini",
			text:     "[App]\r\nTitle=中文标题\r\n",
			enc:      EncodingUTF16LE,
			wantBOM:  true,
		},
		{
			name:     "utf16be with bom",
			filename: "legacy_be.txt",
			text:     "BigEndian 中文测试",
			enc:      EncodingUTF16BE,
			wantBOM:  true,
		},
		{
			name:     "gbk python PEP 263 header",
			filename: "script.py",
			text:     "# -*- coding: gbk -*-\nprint('简体中文脚本测试，保持原有编码不乱码')\n",
			enc:      EncodingGB18030,
		},
		{
			name:     "gb18030 without header",
			filename: "notes.txt",
			text:     "这是一份未声明文件头的简体中文历史配置文件，需要准确识别为中文编码并无损写回。",
			enc:      EncodingGB18030,
		},
		{
			name:     "shift_jis japanese text",
			filename: "readme.txt",
			text:     "これは日本語のShift_JISテストファイルです。かなと漢字を含みます。",
			enc:      EncodingShiftJIS,
		},
		{
			name:     "big5 xml header",
			filename: "manifest.xml",
			text:     "<?xml version=\"1.0\" encoding=\"big5\"?>\n<root>繁體中文測試內容</root>\n",
			enc:      EncodingBig5,
		},
		{
			name:     "windows-1252 western text",
			filename: "europe.txt",
			text:     "Café résumé naïve — price 42€\n",
			enc:      EncodingWindows1252,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := EncodeStrict(tc.text, tc.enc)
			if err != nil {
				t.Fatalf("EncodeStrict(%s): %v", tc.enc, err)
			}
			got := DetectAndDecode(raw, tc.filename)
			if got.IsBinary {
				t.Fatalf("expected text file, got IsBinary=true")
			}
			if got.Encoding != tc.enc {
				t.Fatalf("Encoding = %q, want %q", got.Encoding, tc.enc)
			}
			if got.HasBOM != tc.wantBOM {
				t.Fatalf("HasBOM = %v, want %v", got.HasBOM, tc.wantBOM)
			}
			if got.Content != tc.text {
				t.Fatalf("Content = %q, want %q", got.Content, tc.text)
			}
			reEncoded, err := EncodeStrict(got.Content, got.Encoding)
			if err != nil {
				t.Fatalf("round-trip EncodeStrict(%s): %v", got.Encoding, err)
			}
			if !bytes.Equal(reEncoded, raw) {
				t.Fatalf("round-trip byte mismatch for %s: got %x, want %x", tc.enc, reEncoded, raw)
			}
		})
	}
}

// TestUnrepresentableCharAndBinaryGuards verifies strict rejection of lossy chars (no '???') and true binary files.
// TestUnrepresentableCharAndBinaryGuards 验证不可表示字符严格报错不静默变 ???，以及真二进制文件只读拦截。
func TestUnrepresentableCharAndBinaryGuards(t *testing.T) {
	// Unrepresentable characters must fail with ErrUnrepresentableChar and never silently output '?'.
	for _, tc := range []struct {
		enc  Encoding
		text string
	}{
		{EncodingWindows1252, "hello 中文"},
		{EncodingShiftJIS, "rocket 🚀 emoji"},
		{EncodingBig5, "rocket 🚀 emoji"},
	} {
		out, err := EncodeStrict(tc.text, tc.enc)
		if !errors.Is(err, ErrUnrepresentableChar) || len(out) != 0 {
			t.Fatalf("EncodeStrict(%q, %s) = (%x, %v), want ErrUnrepresentableChar", tc.text, tc.enc, out, err)
		}
	}

	// True binary files (NUL bytes without UTF-16 BOM, or blacklisted binary extension).
	if got := DetectAndDecode([]byte{0x00, 0xFF, 0xFE, 0x89}, "raw.dat"); !got.IsBinary {
		t.Fatalf("expected NUL payload flagged IsBinary=true, got %+v", got)
	}
	if got := DetectAndDecode([]byte("plain text inside fake png"), "photo.png"); !got.IsBinary {
		t.Fatalf("expected .png extension flagged IsBinary=true, got %+v", got)
	}
	// Custom text extension override allows editing a custom extension explicitly registered in Settings -> Coding.
	if got := DetectAndDecode([]byte("hello custom"), "data.bin", ".bin"); got.IsBinary || got.Content != "hello custom" {
		t.Fatalf("expected custom text extension override to decode cleanly, got %+v", got)
	}
	// Empty file defaults to UTF-8 without BOM.
	if got := DetectAndDecode(nil, "new.txt"); got.IsBinary || got.Encoding != EncodingUTF8 || got.HasBOM {
		t.Fatalf("empty file = %+v, want utf-8 no BOM", got)
	}
}

// TestMediaImageGIFAndVideoHelpers verifies Layer 1 image budget scaling, 3-frame animated GIF extraction, and ffmpeg lookup/fallback.
// TestMediaImageGIFAndVideoHelpers 验证 Layer 1 图片预算缩放、动图三帧合成抽取与可选 ffmpeg 探测及时间戳计算。
func TestMediaImageGIFAndVideoHelpers(t *testing.T) {
	// 1. Budget resolution enforces unified 4 MiB hard ceiling across all side tiers.
	for _, tc := range []struct {
		in   int
		want int
	}{
		{-1, 0},
		{0, DefaultModelImageSide},
		{1024, 1024},
		{1280, 1280},
		{1568, 1568},
		{2048, 2048},
	} {
		side, maxB := ResolveImageBudget(tc.in)
		if side != tc.want || maxB != HardCeilingImageBytes {
			t.Fatalf("ResolveImageBudget(%d) = (%d, %d), want (%d, %d)", tc.in, side, maxB, tc.want, HardCeilingImageBytes)
		}
	}

	// 2. Oversized PNG is downscaled within targetSide and re-encoded as JPEG.
	big := image.NewRGBA(image.Rect(0, 0, 1600, 800))
	for y := 0; y < 800; y++ {
		for x := 0; x < 1600; x++ {
			big.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 180, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, big); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	mime, outBytes, dataURL := NormalizeImageWithBudget("image/png", pngBuf.Bytes(), "data:image/png;base64,orig", 800, HardCeilingImageBytes)
	if mime != "image/jpeg" || len(outBytes) == 0 || dataURL == "data:image/png;base64,orig" {
		t.Fatalf("expected re-encoded JPEG, got mime=%q len=%d", mime, len(outBytes))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(outBytes))
	if err != nil || cfg.Width > 800 || cfg.Height > 800 {
		t.Fatalf("decoded resized config = (%dx%d, err=%v), want <= 800", cfg.Width, cfg.Height, err)
	}

	// 3. 5-frame animated GIF yields start, middle, and end frames (3 total).
	pal := color.Palette{color.White, color.RGBA{R: 220, G: 40, B: 60, A: 255}}
	anim := &gif.GIF{Config: image.Config{Width: 16, Height: 16, ColorModel: pal}}
	for i := 0; i < 5; i++ {
		fr := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
		fr.SetColorIndex(i, i, 1)
		anim.Image = append(anim.Image, fr)
		anim.Delay = append(anim.Delay, 10)
	}
	var gifBuf bytes.Buffer
	if err := gif.EncodeAll(&gifBuf, anim); err != nil {
		t.Fatalf("gif.EncodeAll: %v", err)
	}
	frames := ExtractGIFFrames3("demo.gif", gifBuf.Bytes(), 1024, HardCeilingImageBytes)
	if len(frames) != 3 {
		t.Fatalf("ExtractGIFFrames3 returned %d frames, want 3", len(frames))
	}

	// 4. Adaptive video timestamps + custom ffmpeg lookup + missing ffmpeg sentinel.
	if len(ComputeVideoTimestamps(3.0)) != 3 || len(ComputeVideoTimestamps(30.0)) != 6 || len(ComputeVideoTimestamps(300.0)) != MaxVideoExtractedFrame {
		t.Fatalf("unexpected ComputeVideoTimestamps counts")
	}
	fakeFFmpeg := filepath.Join(t.TempDir(), "ffmpeg-custom")
	if err := os.WriteFile(fakeFFmpeg, []byte("stub"), 0o600); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}
	if got := LocateFFmpeg(fakeFFmpeg); got != fakeFFmpeg {
		t.Fatalf("LocateFFmpeg(custom) = %q, want %q", got, fakeFFmpeg)
	}
	origPath := os.Getenv("PATH")
	t.Setenv("PATH", "")
	_, _, vidErr := ExtractVideoFramesFFmpeg(context.Background(), "clip.mkv", []byte("raw"), 1024, HardCeilingImageBytes, "")
	t.Setenv("PATH", origPath)
	if !errors.Is(vidErr, ErrFFmpegMissing) {
		t.Fatalf("ExtractVideoFramesFFmpeg without ffmpeg err = %v, want ErrFFmpegMissing", vidErr)
	}
}

// TestValidUTF8MetaTagAndGIFBombGuard verifies Round 4 P1 fixes:
// (1) valid UTF-8 source containing literal charset="gbk" stays UTF-8 without garbling Chinese text;
// (2) multi-frame GIF pixel budget prevents OOM on high-resolution GIF bombs.
// TestValidUTF8MetaTagAndGIFBombGuard 验证合法 UTF-8 源码内嵌 charset=gbk 字面量不会误判乱码，且超大分辨率多帧 GIF 触发安全帧数与像素预算护栏。
func TestValidUTF8MetaTagAndGIFBombGuard(t *testing.T) {
	utf8HTML := []byte(`<!doctype html><meta charset="gbk"><title>中文源码测试</title>`)
	res := DetectAndDecode(utf8HTML, "index.html")
	if res.Encoding != EncodingUTF8 || res.Content != string(utf8HTML) {
		t.Fatalf("valid UTF-8 with <meta charset=gbk> misdetected: enc=%q content=%q", res.Encoding, res.Content)
	}

	// Build a minimal GIF header declaring 10000x10000 with 2 image descriptors (200M total pixels > 128M cap).
	var bomb bytes.Buffer
	bomb.WriteString("GIF89a")
	bomb.Write([]byte{0x10, 0x27, 0x10, 0x27}) // width=10000, height=10000
	bomb.Write([]byte{0x00, 0x00, 0x00})       // packed=0 (no GCT), bg=0, aspect=0
	// Two minimal image descriptors (0x2C + 9 bytes + LZW min code size + 0 terminator)
	for i := 0; i < 2; i++ {
		bomb.WriteByte(0x2C)
		bomb.Write(make([]byte, 9))
		bomb.Write([]byte{0x02, 0x00})
	}
	bomb.WriteByte(0x3B)
	if n := countGIFFrameHeaders(bomb.Bytes(), 8); n != 2 {
		t.Fatalf("countGIFFrameHeaders = %d, want 2", n)
	}

	// Pure-Chinese GB18030 paragraph > 256 KiB with zero ASCII bytes near the 256 KiB boundary (odd-byte cut) must still detect as GB18030.
	longZH := strings.Repeat("繁简兼容无标点超长中文段落测试", 12000) // ~360 KiB GB18030 with 0 ASCII bytes
	gbLong, err := EncodeStrict(longZH, EncodingGB18030)
	if err != nil {
		t.Fatalf("EncodeStrict(longZH): %v", err)
	}
	// Prepend 1 ASCII byte so the 256 KiB sample cut lands mid-character inside a 2-byte GB18030 sequence.
	gbShifted := append([]byte{'#'}, gbLong...)
	decLong := DetectAndDecode(gbShifted, "legacy_long.txt")
	if decLong.Encoding != EncodingGB18030 || decLong.Content != "#"+longZH {
		t.Fatalf("long pure-Chinese GB18030 odd-cut detection failed: enc=%q match=%v", decLong.Encoding, decLong.Content == "#"+longZH)
	}

	// Corrupt invalid byte sequence appended AFTER the 256 KiB sample window must disqualify GB18030 candidate (no silent U+FFFD corruption).
	gbCorruptTail := append(append([]byte(nil), gbLong...), 0xFF, 0xFE, 0xFF)
	decCorrupt := DetectAndDecode(gbCorruptTail, "corrupt_tail.txt")
	if decCorrupt.Encoding == EncodingGB18030 {
		t.Fatalf("corrupt tail after 256 KiB should not falsely match GB18030 cleanly")
	}

	// Adversarial v8 P2-A: 272 KiB pure ASCII prefix + 64 KiB binary control bytes (0x01..0x14) must be rejected as binary, never fall back to Windows-1252.
	asciiHead := bytes.Repeat([]byte("A"), 272*1024)
	ctrlTail := make([]byte, 64*1024)
	for i := range ctrlTail {
		ctrlTail[i] = byte(1 + (i % 20))
	}
	binBuf := append(append(append([]byte(nil), asciiHead...), ctrlTail...), 0xFF, 0xFE, 0xFF)
	decBin := DetectAndDecode(binBuf, "archive.dat")
	if !decBin.IsBinary {
		t.Fatalf("272 KiB ASCII + 64 KiB binary ctrl tail must be binary, got enc=%q conf=%.2f", decBin.Encoding, decBin.Confidence)
	}

	// Counter-check: 272 KiB ASCII prefix + valid GB18030 Chinese tail must still resolve cleanly to GB18030 via full-file re-scoring.
	gbTail, err := EncodeStrict(strings.Repeat("尾部中文校验段落", 200), EncodingGB18030)
	if err != nil {
		t.Fatalf("EncodeStrict(gbTail): %v", err)
	}
	decAsciiGB := DetectAndDecode(append(append([]byte(nil), asciiHead...), gbTail...), "mixed_legacy.log")
	if decAsciiGB.IsBinary || decAsciiGB.Encoding != EncodingGB18030 {
		t.Fatalf("272 KiB ASCII + GB18030 tail expected GB18030, got isBinary=%v enc=%q", decAsciiGB.IsBinary, decAsciiGB.Encoding)
	}
}

// region P4.3 resource classification --------------------------------------

// TestP43ShellAccess verifies whole-command classification and binding changes.
// TestP43ShellAccess 验证完整命令分类和等待期间的程序绑定变化。
func TestP43ShellAccess(t *testing.T) {
	for _, tc := range []struct {
		command string
		read    bool
	}{
		{command: "ls", read: true}, {command: "ll", read: true}, {command: "grep Error a.txt", read: true},
		{command: "ls > x"}, {command: "ls | tee b"}, {command: "grep x a && ls"}, {command: "ls $(touch x)"},
		{command: "ls -l"}, {command: "git status"}, {command: "go test ./..."}, {command: "python build.py"},
		{command: "ls\nrm a"}, {command: "ls ../a"}, {command: "ll; echo hi"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			binding := "v1"
			resolve := func(n string) ShellBinding {
				if n == "ll" {
					n = "ls"
				}
				return ShellBinding{Builtin: n, Identity: binding}
			}
			calls := 0
			run := func(_ context.Context, _ Env, cmd ShellCommand) (Result, error) {
				calls++
				if (cmd.Raw == "") != tc.read {
					t.Fatal(cmd)
				}
				return Result{}, nil
			}
			inv, err := ParseShell(tc.command, resolve, run)
			if err != nil || (inv.Access()[0].Mode == AccessRead) != tc.read {
				t.Fatal(inv, err)
			}
			if _, err = inv.Run(context.Background(), Env{}); err != nil {
				t.Fatal(err)
			}
			binding = "changed"
			if _, err = inv.Run(context.Background(), Env{}); err == nil || calls != 1 {
				t.Fatal("ran altered binding")
			}
			unknown, err := ParseShell("ll", nil, run)
			if err != nil || unknown.Access()[0].Mode != AccessModify {
				t.Fatal("unverified alias")
			}
		})
	}
	if AccessValidate([]Access{{}}) == nil || AccessValidate(nil) == nil {
		t.Fatal("invalid declaration")
	}
}

//endregion

// TestP43PatchRequiresUniqueContext guards against ambiguous and overlapping matches.
// TestP43PatchRequiresUniqueContext 拒绝多处匹配及重叠匹配，保留无关改动。
func TestP43PatchRequiresUniqueContext(t *testing.T) {
	for _, s := range []string{"abc", "aaa", "aa-aa"} {
		if _, err := ExactPatch([]byte(s), []byte("aa"), []byte("v")); err == nil {
			t.Fatal(s)
		}
	}
	got, err := ExactPatch([]byte("user aa unrelated"), []byte("aa"), []byte("change"))
	if err != nil || string(got) != "user change unrelated" {
		t.Fatal(string(got), err)
	}
}
