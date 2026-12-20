/*
    WITTYCODE APPLICATION

	Desktop composer multimodal attachment adapter bridging AttachmentDTO onto Layer 1 core/tool media pipelines

    File    : desktop/service/attachment_prep.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/20 - 04:40
	Note	: Delegates image resizing, 3-frame GIF compositing, and optional ffmpeg keyframe extraction to Layer 1 core/tool.
*/

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/tool"
)

// region Media Budget Aliases ------------------------------------------------

// hardCeilingImageBytes mirrors Layer 1 tool.HardCeilingImageBytes for desktop attachment tests and guards.
// hardCeilingImageBytes 镜像 Layer 1 tool.HardCeilingImageBytes 供桌面端附件上限与单测复用。
const hardCeilingImageBytes = tool.HardCeilingImageBytes

// resolveImageBudget delegates pixel-side budget resolution to Layer 1 core/tool.ResolveImageBudget.
// resolveImageBudget 委托 Layer 1 core/tool.ResolveImageBudget 解析图片缩放像素与字节预算。
func resolveImageBudget(maxImageSide int) (int, int) {
	return tool.ResolveImageBudget(maxImageSide)
}

// locateFFmpeg delegates optional ffmpeg lookup to Layer 1 core/tool.LocateFFmpeg.
// locateFFmpeg 委托 Layer 1 core/tool.LocateFFmpeg 仅从用户设置或系统 PATH 查找 ffmpeg。
func locateFFmpeg(configuredPath string) string {
	return tool.LocateFFmpeg(configuredPath)
}

// computeVideoTimestamps delegates adaptive video timestamp selection to Layer 1 core/tool.ComputeVideoTimestamps.
// computeVideoTimestamps 委托 Layer 1 core/tool.ComputeVideoTimestamps 计算视频自适应抽帧时间点。
func computeVideoTimestamps(durationSec float64) []float64 {
	return tool.ComputeVideoTimestamps(durationSec)
}

//endregion -----------------------------------------------------------------
// region Composer Attachment Adapter ----------------------------------------

// loadConfiguredFFmpegPath reads the optional user-configured ffmpeg binary path from settings.json (never probes <DataRoot>/bin).
// loadConfiguredFFmpegPath 从 settings.json 读取用户在「设置 → 外部程序」手动填写的可选 ffmpeg 路径（绝不探测 DataRoot/bin）。
func (s *Session) loadConfiguredFFmpegPath() string {
	if s.local == nil {
		return ""
	}
	var sec struct {
		Prefs struct {
			FFmpegPath string `json:"ffmpegPath"`
		} `json:"prefs"`
	}
	if ok, err := core.LoadSettingsSection(s.local.SettingsFile(), DesktopSettingsSectionKey, &sec); err == nil && ok {
		return strings.TrimSpace(sec.Prefs.FFmpegPath)
	}
	return ""
}

// buildSendTurnParts converts user text and desktop composer attachments into multimodal provider.Part slices using default config.
// buildSendTurnParts 将用户文本与桌面端全类型附件统一转换为多模态 provider.Part。
func buildSendTurnParts(ctx context.Context, text string, attachments []AttachmentDTO, maxImageSide int) []provider.Part {
	return buildSendTurnPartsWithConfig(ctx, text, attachments, maxImageSide, "", nil)
}

// buildSendTurnPartsWithConfig converts attachments into provider.Part slices, preferring browser-extracted video frames and optional user ffmpeg fallback.
// buildSendTurnPartsWithConfig 将多模态附件转换为 provider.Part，优先使用前端 WebView 原生抽帧，仅在缺解码器时回落用户本机可选 ffmpeg。
func buildSendTurnPartsWithConfig(ctx context.Context, text string, attachments []AttachmentDTO, maxImageSide int, ffmpegPath string, router *locale.Router) []provider.Part {
	if len(attachments) == 0 {
		return nil
	}
	targetSide, maxBytes := tool.ResolveImageBudget(maxImageSide)
	var parts []provider.Part
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		parts = append(parts, provider.Part{Kind: provider.PartText, Text: trimmed})
	}
	for _, att := range attachments {
		if len(att.Frames) > 0 {
			cleanName := strings.TrimSpace(att.Name)
			if cleanName == "" {
				cleanName = "video.mp4"
			}
			validCount := 0
			var frameParts []provider.Part
			for i, fr := range att.Frames {
				if validCount >= tool.MaxVideoExtractedFrame {
					break
				}
				rawURL := strings.TrimSpace(fr.DataURL)
				if rawURL == "" {
					continue
				}
				parsedMime, rawBytes, ok := provider.ParseDataURL(rawURL)
				if !ok || len(rawBytes) == 0 {
					continue
				}
				normMime, normBytes, normURL := tool.NormalizeImageWithBudget(parsedMime, rawBytes, rawURL, targetSide, maxBytes)
				label := strings.TrimSpace(fr.Label)
				if label == "" {
					label = fmt.Sprintf("frame %d", i+1)
				}
				validCount++
				frameParts = append(frameParts,
					provider.Part{Kind: provider.PartText, Text: fmt.Sprintf("[%s %s]", cleanName, label)},
					provider.Part{Kind: provider.PartImage, Image: &provider.ImagePart{DataURL: normURL, MimeType: normMime, Data: normBytes}},
				)
			}
			if validCount > 0 {
				parts = append(parts, provider.Part{
					Kind: provider.PartText,
					Text: fmt.Sprintf("[Attached video: %s · %d keyframes extracted]", cleanName, validCount),
				})
				parts = append(parts, frameParts...)
				continue
			}
		}
		if rawURL := strings.TrimSpace(att.DataURL); rawURL != "" {
			if parsedMime, rawBytes, ok := provider.ParseDataURL(rawURL); ok && len(rawBytes) > 0 {
				mime := strings.TrimSpace(att.MimeType)
				if mime == "" {
					mime = parsedMime
				}
				lowerMime := strings.ToLower(mime)
				if lowerMime == "image/gif" {
					gifFrames := tool.ExtractGIFFrames3(att.Name, rawBytes, targetSide, maxBytes)
					if len(gifFrames) > 0 {
						for _, fr := range gifFrames {
							if fr.Label != "" {
								parts = append(parts, provider.Part{Kind: provider.PartText, Text: fr.Label})
							}
							parts = append(parts, provider.Part{
								Kind: provider.PartImage,
								Image: &provider.ImagePart{
									DataURL:  fr.DataURL,
									MimeType: fr.MimeType,
									Data:     fr.Data,
								},
							})
						}
						continue
					}
				}
				if strings.HasPrefix(lowerMime, "image/") {
					normMime, normBytes, normURL := tool.NormalizeImageWithBudget(lowerMime, rawBytes, rawURL, targetSide, maxBytes)
					parts = append(parts, provider.Part{
						Kind: provider.PartImage,
						Image: &provider.ImagePart{
							DataURL:  normURL,
							MimeType: normMime,
							Data:     normBytes,
						},
					})
					if content := strings.TrimSpace(att.TextContent); content != "" {
						parts = append(parts, provider.Part{Kind: provider.PartText, Text: content})
					}
					continue
				}
				if strings.HasPrefix(lowerMime, "video/") {
					vidParts := extractVideoFramesFFmpeg(ctx, att.Name, rawBytes, targetSide, maxBytes, ffmpegPath, router)
					parts = append(parts, vidParts...)
					continue
				}
			}
		}
		if content := strings.TrimSpace(att.TextContent); content != "" {
			name := strings.TrimSpace(att.Name)
			if name == "" {
				name = "attachment"
			}
			parts = append(parts, provider.Part{
				Kind: provider.PartText,
				Text: fmt.Sprintf("[Attached file: %s]\n%s", name, content),
			})
		}
	}
	return parts
}

// extractVideoFramesFFmpeg bridges Layer 1 tool.ExtractVideoFramesFFmpeg into provider.Part slices with localized missing-ffmpeg notices.
// extractVideoFramesFFmpeg 调用 Layer 1 tool.ExtractVideoFramesFFmpeg 提取视频关键帧并封装为 provider.Part，缺少 ffmpeg 时返回本地化下载提示。
func extractVideoFramesFFmpeg(ctx context.Context, name string, raw []byte, targetSide, maxBytes int, configuredPath string, router *locale.Router) []provider.Part {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = "video.mp4"
	}
	durationSec, frames, err := tool.ExtractVideoFramesFFmpeg(ctx, cleanName, raw, targetSide, maxBytes, configuredPath)
	if err != nil {
		if errors.Is(err, tool.ErrFFmpegMissing) {
			notice := formatLocalizedString(router, "desktop.err.ffmpeg_missing")
			if strings.TrimSpace(notice) == "" || notice == "desktop.err.ffmpeg_missing" {
				notice = "Browser could not decode this video and local ffmpeg was not found. Install ffmpeg from https://ffmpeg.org/download.html (or set its path in Settings -> External Programs), or convert the video to H.264 MP4."
			}
			return []provider.Part{{
				Kind: provider.PartText,
				Text: fmt.Sprintf("[Video attachment %s] %s", cleanName, notice),
			}}
		}
		return []provider.Part{{
			Kind: provider.PartText,
			Text: fmt.Sprintf("[Video attachment %s: %v]", cleanName, err),
		}}
	}
	parts := []provider.Part{{
		Kind: provider.PartText,
		Text: fmt.Sprintf("[Attached video: %s · duration %.1fs · %d keyframes extracted]", cleanName, durationSec, len(frames)),
	}}
	for _, fr := range frames {
		parts = append(parts,
			provider.Part{Kind: provider.PartText, Text: fr.Label},
			provider.Part{
				Kind: provider.PartImage,
				Image: &provider.ImagePart{
					DataURL:  fr.DataURL,
					MimeType: fr.MimeType,
					Data:     fr.Data,
				},
			},
		)
	}
	return parts
}

//endregion -----------------------------------------------------------------
