package filesystem

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrScope rejects ambiguous or nonlocal file names.
// ErrScope 拒绝不明确的文件名和工作区外路径。
var ErrScope = errors.New("invalid resource scope")

// ErrConflict rejects observations which changed while reading.
// ErrConflict 拒绝读取过程中出现变化的文件。
var ErrConflict = errors.New("file version changed")

// FileIdentity joins the canonical name with the physical volume and file identity.
// FileIdentity 将规范路径与卷和物理文件身份绑定。
type FileIdentity struct {
	Root, Path, Key, Identity string
	Tree, Write               bool
}

// FileObservation captures a verified version without granting access.
// FileObservation 只记录已核验版本，不授予访问权。
type FileObservation struct {
	Exists           bool
	Identity, Digest string
	Mode             uint32
	Revision         int64
}

// Resolve canonicalizes existing ancestors before accepting a new leaf.
// Resolve 先核实已有父目录，再接纳尚未创建的路径。
func Resolve(root string, a FileIdentity) (FileIdentity, error) {
	if !filepath.IsAbs(root) || !filepath.IsLocal(a.Path) {
		return FileIdentity{}, ErrScope
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return FileIdentity{}, err
	}
	path := filepath.Join(root, a.Path)
	real, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, e := os.Lstat(path); !errors.Is(e, fs.ErrNotExist) {
			return FileIdentity{}, ErrScope
		}
		parent, e := filepath.EvalSymlinks(filepath.Dir(path))
		if e != nil {
			return FileIdentity{}, e
		}
		real = filepath.Join(parent, filepath.Base(path))
	} else if err != nil {
		return FileIdentity{}, err
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || !filepath.IsLocal(rel) {
		return FileIdentity{}, ErrScope
	}
	a.Path = rel
	t := FileIdentity{Path: a.Path, Write: a.Write, Tree: a.Tree, Root: root, Key: pathKey(real)}
	info, err := os.Lstat(real)
	if err == nil {
		if info.IsDir() != a.Tree || !info.IsDir() && !info.Mode().IsRegular() {
			return FileIdentity{}, ErrScope
		}
		t.Identity, err = fileIdentity(real, info)
	} else if errors.Is(err, fs.ErrNotExist) && !a.Tree {
		return t, nil
	}
	return t, err
}

// Version reads a consistent content digest without following an escaping link.
// Version 在工作树内读取一致的内容摘要。
func Version(root, path string) (FileObservation, error) {
	t, err := Resolve(root, FileIdentity{Path: path})
	if err != nil {
		return FileObservation{}, err
	}
	return Inspect(t)
}

// Inspect refuses a replacement or concurrent modification during hashing.
// Inspect 拒绝在读取摘要期间被替换或改写的文件。
func Inspect(t FileIdentity) (FileObservation, error) {
	if t.Identity == "" {
		return FileObservation{}, nil
	}
	name := filepath.Join(t.Root, t.Path)
	f, err := os.Open(name)
	if err != nil {
		return FileObservation{}, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return FileObservation{}, err
	}
	id, err := fileIdentity(name, before)
	if err != nil || id != t.Identity {
		return FileObservation{}, ErrConflict
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, f); err != nil {
		return FileObservation{}, err
	}
	after, err := os.Lstat(name)
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || before.ModTime() != after.ModTime() || before.Mode() != after.Mode() {
		return FileObservation{}, ErrConflict
	}
	return FileObservation{Exists: true, Identity: id, Digest: hex.EncodeToString(hash.Sum(nil)), Mode: uint32(after.Mode()), Revision: after.ModTime().UnixNano()}, nil
}

// Scan inventories mutation scopes only. A partial walk cannot justify releasing a tree.
// Scan 只枚举修改范围，未完成的遍历不能作为释放整棵工作树的依据。
func Scan(ctx context.Context, targets []FileIdentity) (map[string]FileObservation, error) {
	out := make(map[string]FileObservation)
	for _, t := range targets {
		if !t.Write {
			continue
		}
		if !t.Tree {
			v, err := Version(t.Root, t.Path)
			if err != nil {
				return nil, err
			}
			out[t.Path] = v
			continue
		}
		err := filepath.WalkDir(filepath.Join(t.Root, t.Path), func(path string, d fs.DirEntry, err error) error {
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
			rel, err := filepath.Rel(t.Root, path)
			if err != nil {
				return err
			}
			out[rel], err = Version(t.Root, rel)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ReadRequest binds a bounded range to a verified file version.
// ReadRequest 将有界读取范围绑定至已核验的文件版本。
type ReadRequest struct {
	Root, Path string
	Offset     int64
	Length     int
	Expected   FileObservation
}

// ReadRange reads through a rooted handle and rejects a concurrent replacement.
// ReadRange 通过受限根目录句柄读取，拒绝并发替换。
func ReadRange(r ReadRequest) ([]byte, error) {
	if !filepath.IsLocal(r.Path) || r.Offset < 0 || r.Length < 0 || r.Length > 16<<20 {
		return nil, ErrScope
	}
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(r.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, ErrScope
	}
	raw, err := io.ReadAll(io.NewSectionReader(f, r.Offset, int64(r.Length)))
	if err != nil {
		return nil, err
	}
	now, err := root.Stat(r.Path)
	if err != nil || !os.SameFile(st, now) || st.Size() != now.Size() || !st.ModTime().Equal(now.ModTime()) {
		return nil, ErrConflict
	}
	if r.Expected.Exists {
		v, err := Version(r.Root, r.Path)
		if err != nil || v != r.Expected {
			return nil, ErrConflict
		}
	}
	return raw, nil
}

// Stamp checks identity, length, mode, modification and change time without reading file content.
// Stamp 无需读取正文即可核对身份、长度、权限、修改时间及变更时间。
func Stamp(root, path string) (FileObservation, error) {
	t, e := Resolve(root, FileIdentity{Path: path})
	if e != nil {
		return FileObservation{}, e
	}
	if t.Identity == "" {
		return FileObservation{}, nil
	}
	handle, e := os.OpenRoot(t.Root)
	if e != nil {
		return FileObservation{}, e
	}
	defer handle.Close()
	f, e := handle.Open(t.Path)
	if e != nil {
		return FileObservation{}, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return FileObservation{}, e
	}
	stamp := changeStamp(f, st)
	if stamp == 0 {
		return Inspect(t)
	}
	return FileObservation{Exists: true, Identity: t.Identity, Digest: fmt.Sprintf("%d:%d:%d", stamp, st.Size(), st.Mode()), Mode: uint32(st.Mode()), Revision: st.ModTime().UnixNano()}, nil
}

// PatchSource rejects an oversized patch baseline rather than matching a partial file.
// PatchSource 拒绝超大基线，避免仅在截断前缀匹配补丁。
func PatchSource(root, path string) ([]byte, error) {
	v, e := ReadRange(ReadRequest{Root: root, Path: path, Length: 16 << 20})
	if e == nil && len(v) == 16<<20 {
		return nil, ErrConflict
	}
	return v, e
}
