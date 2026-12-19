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
	"errors"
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
