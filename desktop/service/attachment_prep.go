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
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/harness"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/session"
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

// preparedTurnUserParts holds P4.1-ordered user message parts (attachments -> quote snippets -> user's words),
// the largest attachment summary for oversize prompts, per-turn added attachments, and updated session dedup state.
// preparedTurnUserParts 保存按 P4.1 顺序（附件 → 引用片段 → 用户原话）拼好的用户内容块、最大附件估算、本轮新增附件增量及更新后的去重表。
type preparedTurnUserParts struct {
	parts             []provider.Part
	largestAttachment string
	largestTokens     int
	attachmentState   *capsule.PromptState
	addedAttachments  map[string]capsule.SeenAttachment
	attachmentRefs    []session.PendingAttachmentRef
}

// isExtractedDocumentExt reports whether filename uses browser-side text extraction (Office/PDF) rather than raw text decoding.
// isExtractedDocumentExt 判断文件后缀是否为前端已提取纯文本的 Office/PDF 文档（防止对 ZIP/PDF 原始字节误做文本解码）。
func isExtractedDocumentExt(filename string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	switch ext {
	case ".docx", ".xlsx", ".xls", ".pptx", ".pdf":
		return true
	default:
		return false
	}
}

// buildSendTurnPartsForHarness constructs P4.1-ordered multimodal and hash-tagged user parts (attachments -> quote snippets -> user's words)
// without mutating priorPrompt in place, returning cache I/O failures honestly instead of faking readable cache paths.
// buildSendTurnPartsForHarness 按「附件 → 引用片段 → 用户原话」顺序构建用户内容块，透传缓存写盘失败，不原地修改 priorPrompt。
func buildSendTurnPartsForHarness(
	ctx context.Context,
	local *core.DataLocal,
	text string,
	attachments []AttachmentDTO,
	chips []ContextChipDTO,
	maxImageSide int,
	ffmpegPath string,
	router *locale.Router,
	priorPrompt *capsule.PromptState,
	reuseCtx harness.AttachmentReuseContext,
) (preparedTurnUserParts, error) {
	res := preparedTurnUserParts{
		attachmentState: capsule.ClonePromptState(priorPrompt),
	}
	if res.attachmentState == nil {
		res.attachmentState = &capsule.PromptState{}
	}
	if len(attachments) == 0 && len(chips) == 0 {
		return res, nil
	}

	// S2: Track digests whose inline body has already been added during this turn so duplicate attachments
	// within the same message share the same ID and emit a reused tag instead of sending the body twice.
	inTurnVisible := make(map[string]bool, len(attachments))
	for k, v := range reuseCtx.VisibleDigests {
		if v {
			inTurnVisible[k] = true
		}
	}
	reuseCtx.VisibleDigests = inTurnVisible

	targetSide, maxBytes := tool.ResolveImageBudget(maxImageSide)
	var parts []provider.Part
	recordAttachment := func(name string, estTok int) {
		if estTok > res.largestTokens {
			res.largestTokens = estTok
			res.largestAttachment = name
		}
	}

	// 1. Attachments first (materials before question per Section 3.6).
	for _, att := range attachments {
		cleanName := strings.TrimSpace(att.Name)
		if cleanName == "" {
			cleanName = "attachment"
		}
		// PDF text may also come from a client that did not run the desktop extractor.
		// 直调服务的客户端可能未经过桌面提取器，须在摘要登记前拒绝无效 PDF 正文。
		if strings.EqualFold(filepath.Ext(cleanName), ".pdf") && att.TextContent != "" {
			control := strings.IndexFunc(att.TextContent, func(r rune) bool {
				return r != '\t' && r != '\r' && r != '\n' && unicode.IsControl(r)
			})
			if control >= 0 || strings.TrimSpace(att.TextContent) == "" {
				return preparedTurnUserParts{}, fmt.Errorf("%w: %s", harness.ErrBinaryAttachment, cleanName)
			}
		}
		if len(att.Frames) > 0 {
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
				recordAttachment(cleanName, validCount*512)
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
						recordAttachment(cleanName, len(gifFrames)*512)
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
					recordAttachment(cleanName, 512)
					if content := strings.TrimSpace(att.TextContent); content != "" {
						parts = append(parts, provider.Part{Kind: provider.PartText, Text: content})
					}
					continue
				}
				if strings.HasPrefix(lowerMime, "video/") {
					vidParts := extractVideoFramesFFmpeg(ctx, att.Name, rawBytes, targetSide, maxBytes, ffmpegPath, router)
					parts = append(parts, vidParts...)
					imgCount := 0
					for _, vp := range vidParts {
						if vp.Kind == provider.PartImage {
							imgCount++
						}
					}
					recordAttachment(cleanName, max(imgCount, 1)*512)
					continue
				}
			}
		}

		// Text, code, or extracted Office/PDF document -> backend DetectAndDecode + atomic cache + brief + C2 reuse policy.
		var rawBytes []byte
		if b64 := strings.TrimSpace(att.RawBase64); b64 != "" && !isExtractedDocumentExt(cleanName) {
			if decoded, err := base64.StdEncoding.DecodeString(b64); err == nil && len(decoded) > 0 {
				rawBytes = decoded
			}
		}
		if len(rawBytes) > 0 || att.TextContent != "" || strings.TrimSpace(att.SHA256) != "" {
			prep, err := harness.PrepareTextAttachmentWithContext(local, harness.AttachmentInput{
				Name:          cleanName,
				SourcePath:    strings.TrimSpace(att.SourcePath),
				RawBytes:      rawBytes,
				ExtractedText: att.TextContent,
				OrigBytes:     att.OrigBytes,
				SHA256:        strings.TrimSpace(att.SHA256),
				Partial:       att.Partial,
				PartialReason: strings.TrimSpace(att.PartialReason),
			}, res.attachmentState, reuseCtx)
			if err != nil {
				if errors.Is(err, harness.ErrAttachmentCacheWrite) ||
					errors.Is(err, harness.ErrAttachmentDigestMismatch) ||
					errors.Is(err, harness.ErrAttachmentUnavailable) {
					return preparedTurnUserParts{}, err
				}
				parts = append(parts, provider.Part{
					Kind: provider.PartText,
					Text: fmt.Sprintf("[Attached file %s skipped: %v]", cleanName, err),
				})
				continue
			}
			if !prep.Reused && !prep.Unavailable && prep.SHA256 != "" && !att.Partial {
				inTurnVisible[prep.SHA256] = true
			}
			if prep.AddedEntry != nil {
				if res.addedAttachments == nil {
					res.addedAttachments = make(map[string]capsule.SeenAttachment, 2)
				}
				res.addedAttachments[prep.SHA256] = *prep.AddedEntry
			}
			partIdx := len(parts)
			parts = append(parts, provider.Part{
				Kind: provider.PartText,
				Text: prep.WireText,
			})
			if prep.FileID > 0 {
				isCached := false
				if !att.Partial {
					if prep.AddedEntry != nil {
						isCached = prep.AddedEntry.IsCached
					} else if res.attachmentState != nil && prep.SHA256 != "" {
						if seen, ok := res.attachmentState.SeenAttachments[prep.SHA256]; ok {
							isCached = seen.IsCached
						}
					}
				}
				cachePath := ""
				srcPath := strings.TrimSpace(att.SourcePath)
				if !att.Partial {
					if isCached {
						cachePath = prep.LocalPath
					} else if srcPath == "" {
						srcPath = prep.LocalPath
					}
				}
				res.attachmentRefs = append(res.attachmentRefs, session.PendingAttachmentRef{
					PartIndex:   partIdx,
					ID:          prep.FileID,
					Name:        cleanName,
					SHA256:      prep.SHA256,
					CacheSHA256: prep.CacheSHA256,
					SourcePath:  srcPath,
					CachePath:   cachePath,
					IsCached:    isCached,
					Partial:     att.Partial,
					OrigBytes:   prep.OrigBytes,
					Lines:       prep.Lines,
					Brief:       prep.Brief,
				})
			}
			recordAttachment(cleanName, capsule.EstimateTokens(prep.WireText))
		}
	}

	// 2. Quote snippets second (dynamic backtick fences).
	for _, chip := range chips {
		formatted := harness.FormatQuoteSnippet(harness.QuoteSnippet{
			Kind:      chip.Kind,
			FilePath:  chip.FilePath,
			StartLine: chip.StartLine,
			EndLine:   chip.EndLine,
			Lang:      chip.Lang,
			Snippet:   chip.Snippet,
		})
		if strings.TrimSpace(formatted) != "" {
			parts = append(parts, provider.Part{Kind: provider.PartText, Text: formatted})
		}
	}

	// 3. User's own words last.
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		parts = append(parts, provider.Part{Kind: provider.PartText, Text: trimmed})
	}
	res.parts = parts
	return res, nil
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
