package library

import (
	"context"
	"path/filepath"
	"strings"
	"wittycode/core/filesystem"
)

// target joins canonical location and file identity to protect names and hard links.
// target 同时使用规范路径和文件身份保护路径及硬链接。
type target struct {
	ResourceAccess
	root, key, identity string
}

// resource returns a portable path relative to the resolved root.
// resource 返回相对实际工作根的跨平台路径。
func (t target) resource() ResourceID {
	return ResourceID{WorktreeID: t.root, Path: filepath.ToSlash(t.Path)}
}

// resolve translates a filesystem observation to the private arbitration key.
// resolve 将文件系统观测转换为私有仲裁键。
func resolve(root string, a ResourceAccess) (target, error) {
	v, err := filesystem.Resolve(root, filesystem.FileIdentity{Path: a.Path, Tree: a.Tree, Write: a.Write})
	a.Path = v.Path
	return target{ResourceAccess: a, root: v.Root, key: v.Key, identity: v.Identity}, err
}

// observation uses a resolved identity without granting new access.
// observation 传递已解析的文件身份，不附加权限。
func (t target) observation() filesystem.FileIdentity {
	return filesystem.FileIdentity{Root: t.root, Path: t.Path, Key: t.key, Identity: t.identity, Tree: t.Tree, Write: t.Write}
}

// overlaps matches ancestors, resolved aliases, and physical hard links.
// overlaps 匹配祖先范围、已解析的别名和物理硬链接。
func overlaps(a, b target) bool {
	if a.key == b.key || a.identity != "" && a.identity == b.identity {
		return true
	}
	return a.Tree && strings.HasPrefix(b.key, strings.TrimSuffix(a.key, string(filepath.Separator))+string(filepath.Separator)) ||
		b.Tree && strings.HasPrefix(a.key, strings.TrimSuffix(b.key, string(filepath.Separator))+string(filepath.Separator))
}

// observed leaves the reconciliation fence under Library control.
// observed 将核对屏障保留在资源管理器内。
func observed(v filesystem.FileObservation) FileVersion {
	return FileVersion{Exists: v.Exists, Identity: v.Identity, Digest: v.Digest, Mode: v.Mode, Revision: v.Revision}
}

// Version reports a filesystem version without a review grant.
// Version 返回文件观测版本，不附带核对许可。
func Version(root, path string) (FileVersion, error) {
	v, e := filesystem.Version(root, path)
	return observed(v), e
}

// inspect checks a previously resolved identity.
// inspect 核对先前解析的资源身份。
func inspect(t target) (FileVersion, error) {
	v, e := filesystem.Inspect(t.observation())
	return observed(v), e
}

// scan converts a complete mutation inventory to version evidence.
// scan 将完整修改范围的观测转换为版本证据。
func scan(ctx context.Context, targets []target) (map[string]FileVersion, error) {
	a := make([]filesystem.FileIdentity, 0, len(targets))
	for _, t := range targets {
		a = append(a, t.observation())
	}
	v, e := filesystem.Scan(ctx, a)
	if e != nil {
		return nil, e
	}
	out := make(map[string]FileVersion, len(v))
	for p, x := range v {
		out[p] = observed(x)
	}
	return out, nil
}
