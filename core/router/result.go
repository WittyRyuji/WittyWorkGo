package router

import (
	"context"
	"encoding/json"
	"path/filepath"
	"unicode/utf8"
	"wittycode/core"
	"wittycode/core/capsule"
	"wittycode/core/drive"
	"wittycode/core/filesystem"
	"wittycode/core/lattice"
	"wittycode/core/library"
	"wittycode/core/provider"
	"wittycode/core/tool"
)

// ReadPort opts a trusted range read into reuse without making arbitrary shell commands cacheable.
// ReadPort 仅允许受控范围读取复用，禁止缓存任意 Shell 结果。
type ReadPort interface {
	ReadRange() (string, drive.ToolFingerprint)
}

// CachePorts keeps ownership of the two peer modules in the host.
// CachePorts 由宿主持有两个相互独立的模块。
type CachePorts struct {
	Map   *drive.ProjectMap
	Pages *lattice.Pool
}

// read verifies scope and revision under a live grant before returning any local bytes.
// read 在有效借用内复核范围和版本，之后才交付本地内容。
func (d *Router) read(ctx context.Context, p ReadPort, g library.BorrowGrant, access []tool.Access, write func(string, []byte) error, visible []provider.Message, response *readResult) (tool.Result, error) {
	path, q := p.ReadRange()
	root := d.cfg.Root
	var result tool.Result
	if len(access) != 1 || access[0].Scope != tool.ScopeFile || len(access[0].Paths) != 1 || filepath.Clean(access[0].Paths[0]) != filepath.Clean(path) || q.Tool != "read" || q.Scope == "" {
		return result, library.ErrScope
	}
	v, e := filesystem.Stamp(root, path)
	if e != nil || !v.Exists {
		return result, library.ErrConflict
	}
	deps := drive.DependencySet{{Tree: root, Path: path, Identity: v.Identity, Digest: v.Digest, Revision: v.Revision}}
	cache := d.cfg.Cache
	var data []byte
	var hit bool
	if cache.Map != nil && cache.Pages != nil {
		if ref, ok := cache.Map.Lookup(deps, q); ok {
			if h, ok := cache.Pages.Borrow(ref.Key); ok {
				data, e = h.ReadAt(0, ref.Length)
				h.Release()
				hit = e == nil
			}
		}
	}
	if !hit {
		data, e = filesystem.ReadRange(filesystem.ReadRequest{Root: root, Path: path, Offset: q.Offset, Length: q.Length})
		if e != nil {
			return result, e
		}
	}
	if e = d.cfg.Session.Resources().Validate(ctx, g); e != nil {
		return result, e
	}
	now, e := filesystem.Stamp(root, path)
	if e != nil || v != now {
		return result, library.ErrConflict
	}
	if !hit && cache.Map != nil && cache.Pages != nil && cache.Pages.Store(drive.Key(deps, q), data) {
		cache.Map.Remember(deps, q, data)
	}
	if hit {
		_ = d.cfg.Session.Publish(d.cfg.Emit, core.KindDriveReused, Transition{Agent: d.State().Agent, Step: d.State().Step})
	}
	response.Version = drive.Key(deps, q)
	for _, m := range visible {
		for _, part := range m.Parts {
			tr := part.ToolResult
			if tr == nil || tr.Name != "read" || tr.IsError {
				continue
			}
			var prior readReceipt
			if json.Unmarshal([]byte(tr.Output), &prior) == nil && prior.Version == response.Version && prior.Content != "" && prior.Index != "" && prior.Content == string(data) {
				response.SourceIndex = prior.Index
			}
		}
	}
	if response.SourceIndex == "" && utf8.Valid(data) && len(data) <= 16<<10 {
		response.Content = string(data)
	}
	zero := 0
	result.ExitCode = &zero
	return result, write("stdout", data)
}

// readResult carries either visible content or a reference scoped to the effective model input.
// readResult 仅携带必要内容或有效模型输入中可见的既有引用。
type readResult struct {
	Version     string `json:"version,omitempty"`
	Content     string `json:"content,omitempty"`
	SourceIndex string `json:"sourceIndex,omitempty"`
}

// readReceipt keeps the current call identity independent of the source invocation.
// readReceipt 保留本次调用的独立身份及原始调用位置。
type readReceipt struct {
	capsule.ToolOutcome
	readResult
}

// enrichRead caps the complete model-visible envelope while leaving raw output in the runtime log.
// enrichRead 对整个模型回执计量，原始输出保留在本地日志。
func enrichRead(receipt *provider.ToolResult, v readResult) {
	if v.Version == "" || receipt.IsError {
		return
	}
	var rr readReceipt
	if json.Unmarshal([]byte(receipt.Output), &rr) != nil {
		return
	}
	rr.readResult = v
	b, e := json.Marshal(rr)
	if e == nil && capsule.EstimateTokens(string(b)) <= 4096 {
		receipt.Output = string(b)
	}
}
