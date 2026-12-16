/*
    WITTYCODE APPLICATION

	Lazy same-session A -> B model switching with normal-quality target compaction

    File    : core/session/switch.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:30
	Note	: Switching triggers lazily on Send: fits B -> send directly; exceeds B -> compact using B at normal quality (never EffortOff, never call A).
*/

package session

import (
	"context"
	"fmt"
	"strings"

	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/provider"
)

// region Constants & Structs -----------------------------------------------

const (
	// defaultContextWindow is used conservatively when neither caller nor builtin spec supplies a window.
	// defaultContextWindow 在外部与内置规格表均未提供窗口上限时使用的保守默认上下文窗口。
	defaultContextWindow = 128_000

	// usableWindowNumerator reserves 15% headroom for system prompt and reply output (85% trigger threshold).
	// usableWindowNumerator 为系统提示与模型输出预留 15% 上下文余量（85% 触发压缩分子）。
	usableWindowNumerator = 85

	// usableWindowDenominator is the percentage denominator paired with usableWindowNumerator.
	// usableWindowDenominator 是与 usableWindowNumerator 配套的百分比分母（100）。
	usableWindowDenominator = 100
)

// SwitchTarget identifies the destination model, origin, reasoning effort, and capabilities for a session.
// SwitchTarget 描述目标模型 ID、签名归属 Origin、推理档位、上下文窗口上限与多模态能力。
type SwitchTarget struct {
	ModelID       string
	Origin        string
	Effort        provider.Effort
	ContextWindow int
	Caps          provider.Capabilities
}

// SwitchOutcome reports the resolved target model, sanitized active history, and whether switching/compaction ran.
// SwitchOutcome 汇报发送前解析出的目标模型、清洗后的活跃历史以及是否实际执行了切换或压缩。
type SwitchOutcome struct {
	Target            SwitchTarget
	Switched          bool
	FromModel         string
	Compacted         bool
	SanitizedMessages []provider.Message
}

//endregion -----------------------------------------------------------------
// region Lazy Switch Execution ---------------------------------------------

// SelectModel queues target for lazy evaluation on the next Send (zero network or disk I/O on dropdown selection).
// SelectModel 仅记录待切换的目标模型（下拉框选中时零网络、零磁盘开销，真正发送时懒执行）。
func (s *Session) SelectModel(target SwitchTarget) {
	target.ModelID = strings.TrimSpace(target.ModelID)
	target.Origin = strings.TrimSpace(target.Origin)
	s.mu.Lock()
	cp := target
	s.pendingModel = &cp
	s.mu.Unlock()
}

// prepareModelBeforeSend resolves pending model switches lazily on Send:
// reads neutral current_context.jsonl, sanitizes for B, sends directly if it fits B, or compacts using B at normal quality.
// prepareModelBeforeSend 在发送前懒执行 A->B 切换：读中性快照并清洗；装得下 B 直发；超限则用 B 正常质量压缩（绝不调 A、绝不强行 EffortOff）。
func (s *Session) prepareModelBeforeSend(
	ctx context.Context,
	customSum capsule.Summarizer,
	bridge *StreamBridge,
) (SwitchOutcome, error) {
	s.mu.Lock()
	active := s.activeModel
	pending := s.pendingModel
	s.mu.Unlock()

	target := active
	switching := false
	fromModel := active.ModelID
	if pending != nil && pending.ModelID != "" {
		target = *pending
		if fromModel != "" && target.ModelID != fromModel {
			switching = true
		}
	}

	if target.ModelID == "" {
		return SwitchOutcome{}, nil
	}
	target = enrichSwitchTarget(target)

	rawMsgs, err := s.cap.Messages()
	if err != nil {
		return SwitchOutcome{}, err
	}
	sanitized := provider.SanitizeHistory(rawMsgs, target.Origin, target.Caps)

	usableBudget := (target.ContextWindow * usableWindowNumerator) / usableWindowDenominator
	estimated := capsule.EstimateMessagesTokens(sanitized)
	compacted := false

	if switching {
		s.setState(StateSwitching)
		_ = bridge.EmitEvent(core.KindSessionState, StatePayload{State: StateSwitching})
	}

	if usableBudget > 0 && estimated > usableBudget && len(sanitized) > 1 {
		s.setState(StateCompacting)
		_ = bridge.EmitEvent(core.KindSessionState, StatePayload{State: StateCompacting})

		compactEffort := resolveNormalCompactEffort(target)
		_ = bridge.EmitEvent(core.KindCapsuleCompactStart, CompactPayload{
			ModelID:      target.ModelID,
			Effort:       compactEffort,
			TokensBefore: estimated,
		})

		sum := customSum
		if sum == nil {
			sum = newTargetModelSummarizer(s.mgr.cfg.Switcher, s.sid, target, compactEffort)
		}

		// Adapt retained tail count when even a few large messages exceed target B's context window.
		keepRecent := 4
		if len(sanitized) <= keepRecent {
			keepRecent = max(len(sanitized)/2, 1)
		}
		compRes, cErr := s.cap.Compact(ctx, capsule.CompactRequest{
			ModelID:            target.ModelID,
			Effort:             compactEffort,
			KeepRecentMessages: keepRecent,
			TargetTokens:       usableBudget / 2,
		}, sum)
		if cErr != nil {
			return SwitchOutcome{}, fmt.Errorf("compact for %s: %w", target.ModelID, cErr)
		}
		if compRes.Compacted {
			compacted = true
			_ = bridge.EmitEvent(core.KindCapsuleCompactDone, CompactPayload{
				ModelID:      target.ModelID,
				Effort:       compactEffort,
				TokensBefore: compRes.TokensBefore,
				TokensAfter:  compRes.TokensAfter,
			})
			refreshed, rErr := s.cap.Messages()
			if rErr != nil {
				return SwitchOutcome{}, rErr
			}
			sanitized = provider.SanitizeHistory(refreshed, target.Origin, target.Caps)
		}
	}

	// Commit pending model switch into activeModel, Capsule switch record, and header.
	if pending != nil {
		s.mu.Lock()
		s.activeModel = target
		s.pendingModel = nil
		s.mu.Unlock()

		if switching {
			if _, _, err := s.cap.AppendSwitch(ctx, capsule.SwitchRecord{
				FromModel: fromModel,
				ToModel:   target.ModelID,
				ToEffort:  target.Effort,
				Compacted: compacted,
			}); err != nil {
				return SwitchOutcome{}, err
			}
			_ = bridge.EmitEvent(core.KindSessionSwitched, SwitchPayload{
				FromModel: fromModel,
				ToModel:   target.ModelID,
				ToEffort:  target.Effort,
				Compacted: compacted,
			})
		} else {
			_ = s.cap.UpdateHeader(func(h *capsule.SessionHeader) {
				h.ModelID = target.ModelID
				h.Effort = target.Effort
			})
		}
	}

	return SwitchOutcome{
		Target:            target,
		Switched:          switching,
		FromModel:         fromModel,
		Compacted:         compacted,
		SanitizedMessages: sanitized,
	}, nil
}

// setState updates the session runtime state safely unless already closed.
// setState 在未关闭前提下线程安全地更新会话状态。
func (s *Session) setState(next State) {
	s.mu.Lock()
	if s.state != StateClosed {
		s.state = next
	}
	s.mu.Unlock()
}

// enrichSwitchTarget populates missing ContextWindow and Capabilities from builtin provider specs.
// enrichSwitchTarget 当调用方未显式传入上下文窗口或能力时，从 core/provider 内置规格表自动补齐。
func enrichSwitchTarget(t SwitchTarget) SwitchTarget {
	if spec, ok := provider.LookupBuiltinSpec(t.ModelID); ok {
		if t.ContextWindow <= 0 && spec.ContextWindow > 0 {
			t.ContextWindow = spec.ContextWindow
		}
		if t.Caps.ContextWindow <= 0 {
			t.Caps.ContextWindow = spec.ContextWindow
		}
		if len(t.Caps.Efforts) == 0 && len(spec.Efforts) > 0 {
			converted := make([]provider.Effort, 0, len(spec.Efforts))
			for _, raw := range spec.Efforts {
				if eff := provider.NormalizeEffort(raw); eff != "" {
					converted = append(converted, eff)
				}
			}
			t.Caps.Efforts = converted
		}
		if t.Caps.DefaultEffort == "" && spec.DefaultEffort != "" {
			t.Caps.DefaultEffort = provider.NormalizeEffort(spec.DefaultEffort)
		}
		if !t.Caps.Images {
			t.Caps.Images = spec.Images
		}
	}
	if t.ContextWindow <= 0 {
		if t.Caps.ContextWindow > 0 {
			t.ContextWindow = t.Caps.ContextWindow
		} else {
			t.ContextWindow = defaultContextWindow
		}
	}
	return t
}

// resolveNormalCompactEffort picks Model B's normal quality reasoning effort for compaction (never forcing EffortOff).
// resolveNormalCompactEffort 为目标模型 B 选择正常推理质量档位执行压缩（严禁强行降级为 EffortOff）。
func resolveNormalCompactEffort(target SwitchTarget) provider.Effort {
	if target.Effort != "" && target.Effort != provider.EffortOff {
		return target.Effort
	}
	if target.Caps.DefaultEffort != "" && target.Caps.DefaultEffort != provider.EffortOff {
		return target.Caps.DefaultEffort
	}
	if len(target.Caps.Efforts) > 0 {
		for _, candidate := range []provider.Effort{provider.EffortMedium, provider.EffortHigh, provider.EffortLow} {
			for _, supported := range target.Caps.Efforts {
				if supported == candidate {
					return candidate
				}
			}
		}
		for _, supported := range target.Caps.Efforts {
			if supported != provider.EffortOff {
				return supported
			}
		}
	}
	return provider.EffortMedium
}

// newTargetModelSummarizer invokes target Model B via Switcher at normal quality effort (never calling Model A).
// newTargetModelSummarizer 通过 Switcher 直接调用目标模型 B 的正常质量档位生成续写摘要（绝不调用旧模型 A）。
func newTargetModelSummarizer(
	switcher *provider.Switcher,
	sid core.SessionID,
	target SwitchTarget,
	effort provider.Effort,
) capsule.Summarizer {
	return capsule.SummarizerFunc(func(ctx context.Context, req capsule.SummarizeRequest) (string, error) {
		sanitized := provider.SanitizeHistory(req.Messages, target.Origin, target.Caps)
		promptMsgs := append(sanitized, provider.Message{
			Role: provider.RoleUser,
			Parts: []provider.Part{{
				Kind: provider.PartText,
				Text: "Summarize the conversation above concisely while preserving every key requirement, architectural decision, file path, error detail, and user constraint so work can continue seamlessly.",
			}},
		})

		provReq := provider.Request{
			ModelID:      target.ModelID,
			Instructions: "You are a precise technical context compactor. Output only the structured continuation summary.",
			Messages:     promptMsgs,
			Effort:       effort,
			SessionID:    string(sid),
		}

		var out strings.Builder
		emit := func(d provider.ModelData) error {
			switch d.Kind {
			case provider.DataTextDelta:
				out.WriteString(d.Text)
			case provider.DataTextDone:
				if out.Len() == 0 && d.Text != "" {
					out.WriteString(d.Text)
				}
			}
			return nil
		}

		prefix, _ := switcher.BackendOf(target.ModelID)
		var err error
		if _, isAgent := switcher.AgentBackend(prefix); isAgent {
			err = switcher.RunAgent(ctx, provReq, emit, nil)
		} else {
			err = switcher.Stream(ctx, provReq, emit)
		}
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(out.String()), nil
	})
}

//endregion -----------------------------------------------------------------
