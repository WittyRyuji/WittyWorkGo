/*
    WITTYCODE APPLICATION

	Layer 1 pure-Go multimodal image budget normalization, 3-frame animated GIF compositing, and optional ffmpeg video keyframe extraction

    File    : core/tool/media.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:30
	Note	: Pure Go stdlib image/* + optional external ffmpeg binary; shared by desktop/service and future CLI/Harness pipelines.
*/

package tool

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// region Constants & Types ---------------------------------------------------

// boundedMediaBuffer caps captured stdout/stderr bytes from external ffmpeg probe invocations.
// boundedMediaBuffer 限制外部 ffmpeg 探测输出缓冲大小，防止异常媒体流刷爆进程内存。
type boundedMediaBuffer struct {
	buf   bytes.Buffer
	limit int
}

// Write appends up to limit bytes into the internal buffer and silently discards any excess bytes.
// Write 写入不超过 limit 上限的字节并静默丢弃超出部分，避免阻塞子进程管道。
func (b *boundedMediaBuffer) Write(p []byte) (int, error) {
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

// Default and hard ceiling constants for the unified Go media attachment pipeline.
// 统一 Go 媒体附件管线的默认边长与上游安全体积硬上限常量。
const (
	DefaultModelImageSide  = 2048
	HardCeilingImageBytes  = 4 * 1024 * 1024
	MaxVideoExtractedFrame = 8
	maxGIFDecodedFrames    = 600
	maxGIFCanvasPixels     = 16 * 1024 * 1024
)

// ErrFFmpegMissing reports that neither a configured ffmpeg binary nor PATH ffmpeg is available for video decoding fallback.
// ErrFFmpegMissing 表示用户未配置有效 ffmpeg 路径且系统 PATH 中也未检测到 ffmpeg，无法执行视频抽帧兜底。
var ErrFFmpegMissing = errors.New("tool: local ffmpeg binary not found")

// MediaFrame holds a single normalized JPEG keyframe extracted from an animated GIF or video stream.
// MediaFrame 表示从动图或视频流中抽取并归一化后的单张 JPEG 关键帧。
type MediaFrame struct {
	Label    string
	MimeType string
	Data     []byte
	DataURL  string
}

// ffmpegDurationPattern parses "Duration: HH:MM:SS.xx" lines from ffmpeg stderr probe output.
// ffmpegDurationPattern 从 ffmpeg 探测输出中解析视频总时长（小时:分钟:秒）。
var ffmpegDurationPattern = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)

//endregion -----------------------------------------------------------------
// region Image Normalization & GIF Compositing ------------------------------

// ResolveImageBudget translates user-selected maxImageSide (-1 original, 2048 default, 1568, 1280, 1024) into target side and 4 MiB hard ceiling.
// ResolveImageBudget 严格按用户选择的像素档位缩放，仅保留单图 4 MiB 绝对硬顶以防上游 413。
func ResolveImageBudget(maxImageSide int) (targetSide int, maxBytes int) {
	switch maxImageSide {
	case -1:
		return 0, HardCeilingImageBytes
	case 1024, 1280, 1568:
		return maxImageSide, HardCeilingImageBytes
	default:
		return DefaultModelImageSide, HardCeilingImageBytes
	}
}

// DownscaleImage proportionally shrinks src so neither width nor height exceeds maxSide using pure-Go resampling.
// DownscaleImage 使用纯 Go 按比例缩放超大图片，确保宽高均不超过 maxSide。
func DownscaleImage(src image.Image, maxSide int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 || (sw <= maxSide && sh <= maxSide) {
		return src
	}
	var dw, dh int
	if sw >= sh {
		dw = maxSide
		dh = max(1, (sh*maxSide)/sw)
	} else {
		dh = maxSide
		dw = max(1, (sw*maxSide)/sh)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := b.Min.Y + (y*sh)/dh
		for x := 0; x < dw; x++ {
			sx := b.Min.X + (x*sw)/dw
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

// EncodeRGBAWithinBudget encodes src as JPEG within targetSide and maxBytes using adaptive quality and side fallback.
// EncodeRGBAWithinBudget 按目标边长与字节预算对图像进行自适应 JPEG 编码，确保不超上游硬顶。
func EncodeRGBAWithinBudget(src image.Image, targetSide, maxBytes int) ([]byte, string, bool) {
	flatten := func(img image.Image) *image.RGBA {
		b := img.Bounds()
		dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
		draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
		return dst
	}
	sides := []int{targetSide}
	if targetSide == 0 {
		sides = []int{0, 2048, 1568, 1280, 960}
	} else {
		for _, step := range []int{1568, 1280, 1024, 800, 640} {
			if step < targetSide {
				sides = append(sides, step)
			}
		}
	}
	for i, s := range sides {
		cur := src
		if s > 0 {
			cur = DownscaleImage(src, s)
		}
		flat := flatten(cur)
		for j, q := range []int{85, 76, 66, 54, 42} {
			var buf bytes.Buffer
			if encErr := jpeg.Encode(&buf, flat, &jpeg.Options{Quality: q}); encErr != nil {
				continue
			}
			isLast := i == len(sides)-1 && j == 4
			if buf.Len() <= maxBytes || isLast {
				out := buf.Bytes()
				return out, "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(out), true
			}
		}
	}
	return nil, "", false
}

// NormalizeImageWithBudget preserves small compliant images verbatim and downscales/compresses oversized ones cleanly.
// NormalizeImageWithBudget 保持合规小图原样透传，仅在超过目标边长或体积预算时等比缩放压缩。
func NormalizeImageWithBudget(mime string, raw []byte, origURL string, targetSide, maxBytes int) (string, []byte, string) {
	lowerMime := strings.ToLower(strings.TrimSpace(mime))
	needsReencode := len(raw) > maxBytes
	if !needsReencode && targetSide > 0 {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil {
			if cfg.Width > targetSide || cfg.Height > targetSide {
				needsReencode = true
			}
		}
	}
	if !needsReencode {
		return lowerMime, raw, origURL
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return lowerMime, raw, origURL
	}
	if encoded, dataURL, ok := EncodeRGBAWithinBudget(img, targetSide, maxBytes); ok {
		return "image/jpeg", encoded, dataURL
	}
	return lowerMime, raw, origURL
}

// countGIFFrameHeaders scans raw GIF sub-blocks without allocating pixel buffers so GIF bombs cannot OOM gif.DecodeAll.
// countGIFFrameHeaders 在零像素分配的前提下预扫描 GIF 帧数量，防止高帧数 GIF 炸弹在 gif.DecodeAll 阶段耗尽内存。
func countGIFFrameHeaders(raw []byte, limit int) int {
	// Skip 6-byte header + 7-byte logical screen descriptor (+ optional global color table).
	if len(raw) < 13 || (!bytes.HasPrefix(raw, []byte("GIF87a")) && !bytes.HasPrefix(raw, []byte("GIF89a"))) {
		return 0
	}
	pos := 13
	packed := raw[10]
	if packed&0x80 != 0 {
		gctSize := 3 * (1 << ((packed & 0x07) + 1))
		pos += gctSize
	}
	frames := 0
	for pos < len(raw) {
		b := raw[pos]
		pos++
		switch b {
		case 0x3B: // Trailer
			return frames
		case 0x21: // Extension block
			if pos >= len(raw) {
				return frames
			}
			pos++ // skip extension label
			for pos < len(raw) {
				subLen := int(raw[pos])
				pos++
				if subLen == 0 {
					break
				}
				pos += subLen
			}
		case 0x2C: // Image descriptor
			frames++
			if frames > limit {
				return frames
			}
			if pos+9 > len(raw) {
				return frames
			}
			imgPacked := raw[pos+8]
			pos += 9
			if imgPacked&0x80 != 0 {
				lctSize := 3 * (1 << ((imgPacked & 0x07) + 1))
				pos += lctSize
			}
			if pos >= len(raw) {
				return frames
			}
			pos++ // LZW minimum code size
			for pos < len(raw) {
				subLen := int(raw[pos])
				pos++
				if subLen == 0 {
					break
				}
				pos += subLen
			}
		default:
			return frames
		}
	}
	return frames
}

// ExtractGIFFrames3 composites an animated GIF via stdlib image/gif and extracts start, middle, and end frames (up to 3).
// ExtractGIFFrames3 使用纯 Go 标准库 image/gif 正确合成逻辑画布，并抽取动图的首帧、中间帧与尾帧（最多 3 帧），解码前防 GIF 炸弹内存溢出。
func ExtractGIFFrames3(name string, raw []byte, targetSide, maxBytes int) []MediaFrame {
	cfg, err := gif.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxGIFCanvasPixels {
		return nil
	}
	// Pre-flight GIF frame & total decoded pixel budget guard before calling gif.DecodeAll.
	const maxTotalGIFDecodedPixels int64 = 128_000_000
	estFrames := countGIFFrameHeaders(raw, maxGIFDecodedFrames+1)
	if estFrames > maxGIFDecodedFrames || int64(cfg.Width)*int64(cfg.Height)*int64(max(estFrames, 1)) > maxTotalGIFDecodedPixels {
		// Fall back to safe single-frame decode so massive GIFs still send frame 1 without OOM.
		img, dErr := gif.Decode(bytes.NewReader(raw))
		if dErr != nil {
			return nil
		}
		if _, dataURL, ok := EncodeRGBAWithinBudget(img, targetSide, maxBytes); ok {
			return []MediaFrame{{Label: "Start (frame 1)", DataURL: dataURL}}
		}
		return nil
	}
	anim, err := gif.DecodeAll(bytes.NewReader(raw))
	if err != nil || len(anim.Image) == 0 {
		return nil
	}
	if len(anim.Image) > maxGIFDecodedFrames {
		anim.Image = anim.Image[:maxGIFDecodedFrames]
		if len(anim.Disposal) > maxGIFDecodedFrames {
			anim.Disposal = anim.Disposal[:maxGIFDecodedFrames]
		}
	}
	total := len(anim.Image)
	var pickIdx []int
	var labels []string
	switch {
	case total == 1:
		pickIdx = []int{0}
		labels = []string{""}
	case total == 2:
		pickIdx = []int{0, 1}
		labels = []string{"start", "end"}
	default:
		mid := total / 2
		pickIdx = []int{0, mid, total - 1}
		labels = []string{"start", "middle", "end"}
	}
	want := make(map[int]string, len(pickIdx))
	for i, idx := range pickIdx {
		want[idx] = labels[i]
	}

	w, h := anim.Config.Width, anim.Config.Height
	if w <= 0 || h <= 0 {
		b := anim.Image[0].Bounds()
		w, h = b.Dx(), b.Dy()
	}
	canvas := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)

	perFrameBudget := HardCeilingImageBytes
	if maxBytes > 0 && maxBytes < perFrameBudget {
		perFrameBudget = maxBytes
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = "animation.gif"
	}

	var out []MediaFrame
	for i, frame := range anim.Image {
		var prev *image.RGBA
		disposal := byte(0)
		if i < len(anim.Disposal) {
			disposal = anim.Disposal[i]
		}
		if disposal == gif.DisposalPrevious {
			prev = image.NewRGBA(canvas.Bounds())
			copy(prev.Pix, canvas.Pix)
		}
		draw.Draw(canvas, frame.Bounds(), frame, frame.Bounds().Min, draw.Over)

		if tag, ok := want[i]; ok {
			snap := image.NewRGBA(canvas.Bounds())
			copy(snap.Pix, canvas.Pix)
			if encoded, dataURL, okEnc := EncodeRGBAWithinBudget(snap, targetSide, perFrameBudget); okEnc {
				frameLabel := ""
				if tag != "" {
					frameLabel = fmt.Sprintf("[GIF %s frame %d/%d (%s)]", cleanName, i+1, total, tag)
				}
				out = append(out, MediaFrame{
					Label:    frameLabel,
					MimeType: "image/jpeg",
					Data:     encoded,
					DataURL:  dataURL,
				})
			}
		}

		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, frame.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			if prev != nil {
				copy(canvas.Pix, prev.Pix)
			}
		}
	}
	return out
}

//endregion -----------------------------------------------------------------
// region Video Keyframe Extraction (Optional FFmpeg) ------------------------

// LocateFFmpeg resolves ffmpeg solely from the user-configured path or system PATH (never probes <exeDir>/bin or <DataRoot>/bin).
// LocateFFmpeg 仅检查用户手动配置的 ffmpeg 路径或系统 PATH，绝不探测安装包 bin 或 DataRoot/bin。
func LocateFFmpeg(configuredPath string) string {
	if custom := strings.TrimSpace(configuredPath); custom != "" {
		if info, statErr := os.Stat(custom); statErr == nil && !info.IsDir() {
			return custom
		}
	}
	if found, err := exec.LookPath("ffmpeg"); err == nil {
		return found
	}
	return ""
}

// ComputeVideoTimestamps returns adaptive frame-extraction timestamps (<=5s -> 3 frames, 5-60s -> 5-8 frames, >60s -> 8 frames max).
// ComputeVideoTimestamps 按视频时长计算自适应抽帧时间点（<=5秒抽3帧，5-60秒抽5-8帧，超60秒硬封顶8帧）。
func ComputeVideoTimestamps(durationSec float64) []float64 {
	if durationSec <= 0 {
		return []float64{0}
	}
	count := 3
	switch {
	case durationSec <= 5:
		count = 3
	case durationSec <= 20:
		count = 5
	case durationSec <= 45:
		count = 6
	default:
		count = MaxVideoExtractedFrame
	}
	if count == 1 {
		return []float64{0}
	}
	maxT := durationSec - 0.1
	if maxT < 0 {
		maxT = 0
	}
	out := make([]float64, count)
	for i := 0; i < count; i++ {
		out[i] = (maxT * float64(i)) / float64(count-1)
	}
	return out
}

// ExtractVideoFramesFFmpeg invokes optional local ffmpeg (configured path or PATH) to extract adaptive keyframes from video bytes.
// Returns ErrFFmpegMissing when ffmpeg is unavailable so upper layers can render a localized setup guidance notice.
// ExtractVideoFramesFFmpeg 调用用户本机可选 ffmpeg 对视频字节流抽取自适应关键帧；未安装时返回 ErrFFmpegMissing 以便上层展示本地化引导文案。
func ExtractVideoFramesFFmpeg(ctx context.Context, name string, raw []byte, targetSide, maxBytes int, configuredPath string) (float64, []MediaFrame, error) {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = "video.mp4"
	}
	ffmpegBin := LocateFFmpeg(configuredPath)
	if ffmpegBin == "" {
		return 0, nil, ErrFFmpegMissing
	}

	tmpDir, err := os.MkdirTemp("", "wittycode-vid-*")
	if err != nil {
		return 0, nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	ext := filepath.Ext(cleanName)
	if ext == "" || len(ext) > 8 {
		ext = ".mp4"
	}
	inPath := filepath.Join(tmpDir, "input"+ext)
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return 0, nil, fmt.Errorf("stage video bytes: %w", err)
	}

	probeCtx, cancelProbe := context.WithTimeout(ctx, 10*time.Second)
	probeCmd := exec.CommandContext(probeCtx, ffmpegBin, "-hide_banner", "-i", inPath)
	HideConsoleWindow(probeCmd)
	probeBuf := &boundedMediaBuffer{limit: 256 * 1024}
	probeCmd.Stdout = probeBuf
	probeCmd.Stderr = probeBuf
	_ = probeCmd.Run()
	probeOut := probeBuf.buf.Bytes()
	cancelProbe()

	durationSec := 0.0
	if m := ffmpegDurationPattern.FindSubmatch(probeOut); len(m) == 4 {
		hh, _ := strconv.ParseFloat(string(m[1]), 64)
		mm, _ := strconv.ParseFloat(string(m[2]), 64)
		ss, _ := strconv.ParseFloat(string(m[3]), 64)
		durationSec = hh*3600 + mm*60 + ss
	}

	scaleSide := targetSide
	if scaleSide <= 0 || scaleSide > DefaultModelImageSide {
		scaleSide = 1280
	}
	scaleFilter := fmt.Sprintf("scale='min(%d,iw)':-2", scaleSide)

	var frameFiles []string
	var frameLabels []string

	// For 5-60s clips, try scene-change detection first; fall back to adaptive uniform timestamps if fewer than 3 frames match.
	if durationSec > 5 && durationSec <= 60 {
		sceneCtx, cancelScene := context.WithTimeout(ctx, 20*time.Second)
		scenePattern := filepath.Join(tmpDir, "scene_%02d.jpg")
		sceneCmd := exec.CommandContext(sceneCtx, ffmpegBin, "-hide_banner", "-loglevel", "error", "-y",
			"-i", inPath,
			"-vf", fmt.Sprintf("select='eq(n,0)+gt(scene,0.3)',%s", scaleFilter),
			"-vsync", "vfr",
			"-frames:v", strconv.Itoa(MaxVideoExtractedFrame),
			"-q:v", "4",
			scenePattern,
		)
		HideConsoleWindow(sceneCmd)
		_ = sceneCmd.Run()
		cancelScene()
		matches, _ := filepath.Glob(filepath.Join(tmpDir, "scene_*.jpg"))
		sort.Strings(matches)
		if len(matches) >= 3 {
			frameFiles = matches
			for i := range matches {
				frameLabels = append(frameLabels, fmt.Sprintf("scene %d/%d", i+1, len(matches)))
			}
		}
	}

	if len(frameFiles) == 0 {
		stamps := ComputeVideoTimestamps(durationSec)
		for i, ts := range stamps {
			outPath := filepath.Join(tmpDir, fmt.Sprintf("frame_%02d.jpg", i))
			fCtx, fCancel := context.WithTimeout(ctx, 10*time.Second)
			cmd := exec.CommandContext(fCtx, ffmpegBin, "-hide_banner", "-loglevel", "error", "-y",
				"-ss", fmt.Sprintf("%.2f", ts),
				"-i", inPath,
				"-frames:v", "1",
				"-vf", scaleFilter,
				"-q:v", "4",
				outPath,
			)
			HideConsoleWindow(cmd)
			runErr := cmd.Run()
			fCancel()
			if runErr == nil {
				if info, statErr := os.Stat(outPath); statErr == nil && info.Size() > 0 {
					frameFiles = append(frameFiles, outPath)
					frameLabels = append(frameLabels, fmt.Sprintf("t=%.1fs", ts))
				}
			}
		}
	}

	if len(frameFiles) == 0 {
		return durationSec, nil, errors.New("ffmpeg could not decode frames")
	}

	perFrameBudget := HardCeilingImageBytes
	if maxBytes > 0 && maxBytes < perFrameBudget {
		perFrameBudget = maxBytes
	}
	frames := make([]MediaFrame, 0, len(frameFiles))
	for i, fpath := range frameFiles {
		rawFrame, rErr := os.ReadFile(fpath)
		if rErr != nil || len(rawFrame) == 0 {
			continue
		}
		normMime, normBytes, normURL := NormalizeImageWithBudget(
			"image/jpeg",
			rawFrame,
			"data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(rawFrame),
			scaleSide,
			perFrameBudget,
		)
		frames = append(frames, MediaFrame{
			Label:    fmt.Sprintf("[%s frame %d/%d · %s]", cleanName, i+1, len(frameFiles), frameLabels[i]),
			MimeType: normMime,
			Data:     normBytes,
			DataURL:  normURL,
		})
	}
	return durationSec, frames, nil
}

//endregion -----------------------------------------------------------------
