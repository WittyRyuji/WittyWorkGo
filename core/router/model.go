package router

import (
	"context"
	"wittycode/core/provider"
)

// Stream dispatches only a currently authorized model request.
// Stream 仅派发当前状态允许的模型请求。
func (d *Router) Stream(ctx context.Context, r provider.Request, emit provider.EmitFunc, send func(context.Context, provider.Request, provider.EmitFunc) error) error {
	state := d.State()
	if state.Phase != Requesting && state.Phase != Finalizing {
		return ErrTransition
	}
	if state.Phase == Finalizing {
		r.Shape.ToolChoice = provider.ToolChoiceNone
	}
	return send(ctx, r, emit)
}
