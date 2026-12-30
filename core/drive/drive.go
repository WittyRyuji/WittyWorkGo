// Package drive tracks project versions and reusable results without owning file data.
// Package drive 维护工程版本和可复用结果的引用，不保存文件正文。
package drive

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
)

// VersionNode identifies one physical source and an observed revision.
// VersionNode 绑定一份物理来源与已观测版本。
type VersionNode struct {
	Tree, Path, Identity, Digest string
	Revision                     int64
}

// ToolFingerprint covers every effective input to a deterministic operation.
// ToolFingerprint 覆盖确定性工具调用的全部有效输入。
type ToolFingerprint struct {
	Tool, Version, Arguments, Directory, Encoding, Environment, Scope string
	Offset                                                            int64
	Length                                                            int
}

// DependencySet records files and verified membership of directory queries.
// DependencySet 保存文件及目录查询依赖的可信成员列表。
type DependencySet []VersionNode

// ResultRef locates reusable immutable bytes without copying the project source.
// ResultRef 指向可复用不可变页，不复制工程原文。
type ResultRef struct {
	Key     string
	Length  int
	Lines   []int
	Sources DependencySet
}

// ProjectMap shares version-keyed references within an authorized host.
// ProjectMap 在授权宿主中按版本共享引用。
type ProjectMap struct {
	mu         sync.Mutex
	refs       map[string]ResultRef
	versions   map[string]VersionNode
	generation uint64
}

// NewProjectMap creates the host map without scanning a workspace.
// NewProjectMap 建立宿主地图，不主动扫描工作区。
func NewProjectMap() *ProjectMap {
	return &ProjectMap{refs: make(map[string]ResultRef), versions: make(map[string]VersionNode)}
}

// Key hashes the ordered dependencies and normalized tool parameters.
// Key 对有序依赖和规范化参数计算完整指纹。
func Key(deps DependencySet, t ToolFingerprint) string {
	raw, _ := json.Marshal(struct {
		Deps DependencySet
		Tool ToolFingerprint
	}{deps, t})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// Lookup returns a metadata copy scoped to the caller's verified dependencies.
// Lookup 仅返回与调用者已核验依赖一致的元数据副本。
func (m *ProjectMap) Lookup(deps DependencySet, t ToolFingerprint) (ResultRef, bool) {
	key := Key(deps, t)
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.refs[key]
	for _, d := range deps {
		if d.Identity == "" || d.Digest == "" || m.versions[d.Tree+"\x00"+d.Path] != d {
			return ResultRef{}, false
		}
	}
	r.Lines = slices.Clone(r.Lines)
	r.Sources = slices.Clone(r.Sources)
	return r, ok
}

// Remember publishes a bounded line index only after successful verification.
// Remember 仅在核验通过后保存有界的行偏移索引。
func (m *ProjectMap) Remember(deps DependencySet, t ToolFingerprint, data []byte) {
	if len(deps) == 0 || t.Tool != "read" && t.Tool != "list" && t.Tool != "search" {
		return
	}
	for _, d := range deps {
		if d.Identity == "" || d.Digest == "" {
			return
		}
	}
	k := Key(deps, t)
	r := ResultRef{Key: k, Length: len(data), Sources: slices.Clone(deps), Lines: []int{0}}
	for i, v := range data {
		if v == '\n' && len(r.Lines) < 1024 {
			r.Lines = append(r.Lines, i+1)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.refs) >= 1024 || len(m.versions) >= 4096 {
		clear(m.refs)
		clear(m.versions)
	}
	for _, d := range deps {
		m.versions[d.Tree+"\x00"+d.Path] = d
	}
	m.refs[k] = r
}

// Invalidate retires the entire tree on an observation gap or a specific changed path.
// Invalidate 在观测缺口时撤销工作树映射，也可按明确变更路径失效。
func (m *ProjectMap) Invalidate(tree, path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.generation++
	for k, r := range m.refs {
		for _, v := range r.Sources {
			if v.Tree == tree && (path == "" || path == v.Path) {
				delete(m.refs, k)
				break
			}
		}
	}
	for k, v := range m.versions {
		if v.Tree == tree && (path == "" || v.Path == path) {
			delete(m.versions, k)
		}
	}
}
