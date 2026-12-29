package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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

// resolve canonicalizes existing ancestors before accepting a new leaf.
// resolve 先核实已有父目录，再接纳尚未创建的路径。
func resolve(root string, a ResourceAccess) (target, error) {
	if !filepath.IsAbs(root) || !filepath.IsLocal(a.Path) {
		return target{}, ErrScope
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return target{}, err
	}
	path := filepath.Join(root, a.Path)
	real, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, e := os.Lstat(path); !errors.Is(e, fs.ErrNotExist) {
			return target{}, ErrScope
		}
		parent, e := filepath.EvalSymlinks(filepath.Dir(path))
		if e != nil {
			return target{}, e
		}
		real = filepath.Join(parent, filepath.Base(path))
	} else if err != nil {
		return target{}, err
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || !filepath.IsLocal(rel) {
		return target{}, ErrScope
	}
	a.Path = rel
	t := target{ResourceAccess: a, root: root, key: pathKey(real)}
	info, err := os.Lstat(real)
	if err == nil {
		if info.IsDir() != a.Tree || !info.IsDir() && !info.Mode().IsRegular() {
			return target{}, ErrScope
		}
		t.identity, err = fileIdentity(real, info)
	} else if errors.Is(err, fs.ErrNotExist) && !a.Tree {
		return t, nil
	}
	return t, err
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

// Version reads a consistent content digest without following an escaping link.
// Version 在工作树内读取一致的内容摘要。
func Version(root, path string) (FileVersion, error) {
	t, err := resolve(root, ResourceAccess{Path: path})
	if err != nil {
		return FileVersion{}, err
	}
	return inspect(t)
}

// inspect refuses a replacement or concurrent modification during hashing.
// inspect 拒绝在读取摘要期间被替换或改写的文件。
func inspect(t target) (FileVersion, error) {
	if t.identity == "" {
		return FileVersion{}, nil
	}
	name := filepath.Join(t.root, t.Path)
	f, err := os.Open(name)
	if err != nil {
		return FileVersion{}, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return FileVersion{}, err
	}
	id, err := fileIdentity(name, before)
	if err != nil || id != t.identity {
		return FileVersion{}, ErrConflict
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, f); err != nil {
		return FileVersion{}, err
	}
	after, err := os.Lstat(name)
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || before.ModTime() != after.ModTime() || before.Mode() != after.Mode() {
		return FileVersion{}, ErrConflict
	}
	return FileVersion{Exists: true, Identity: id, Digest: hex.EncodeToString(hash.Sum(nil)), Mode: uint32(after.Mode()), Revision: after.ModTime().UnixNano()}, nil
}

// scan inventories mutation scopes only. A partial walk cannot justify releasing a tree.
// scan 只枚举修改范围，未完成的遍历不能作为释放整棵工作树的依据。
func scan(ctx context.Context, targets []target) (map[string]FileVersion, error) {
	out := make(map[string]FileVersion)
	for _, t := range targets {
		if !t.Write {
			continue
		}
		if !t.Tree {
			v, err := Version(t.root, t.Path)
			if err != nil {
				return nil, err
			}
			out[t.Path] = v
			continue
		}
		err := filepath.WalkDir(filepath.Join(t.root, t.Path), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return ErrScope
			}
			rel, err := filepath.Rel(t.root, path)
			if err != nil {
				return err
			}
			out[rel], err = Version(t.root, rel)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
