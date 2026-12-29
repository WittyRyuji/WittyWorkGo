package tool

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
)

// AccessValidate rejects incomplete or ambiguous access declarations.
// AccessValidate 拒绝不完整或含糊的资源访问声明。
func AccessValidate(list []Access) error {
	if len(list) == 0 {
		return errors.New("missing resource declaration")
	}
	for _, a := range list {
		if a.Mode != AccessRead && a.Mode != AccessModify {
			return errors.New("unknown access mode")
		}
		if a.Scope == ScopeWorktree && len(a.Paths) == 0 {
			continue
		}
		if a.Scope != ScopeFile && a.Scope != ScopeDirectory || len(a.Paths) == 0 {
			return errors.New("invalid access scope")
		}
		for _, p := range a.Paths {
			if !filepath.IsLocal(p) || strings.TrimSpace(p) == "" {
				return errors.New("nonlocal resource name")
			}
		}
	}
	return nil
}

// Written captures bytes supplied by the executor, independently of the final disk scan.
// Written 使用执行器实际写入的字节生成依据，独立于最终磁盘核查。
func Written(path string, data []byte, mode uint32) ChangeEvidence {
	digest := sha256.Sum256(data)
	return ChangeEvidence{Path: path, Exists: true, Digest: hex.EncodeToString(digest[:]), Mode: mode}
}

// ExactPatch replaces exactly one occurrence of the complete original context.
// ExactPatch 仅在完整原文上下文唯一精确匹配时生成新内容。
func ExactPatch(content, original, replacement []byte) ([]byte, error) {
	if len(original) == 0 {
		return nil, errors.New("empty patch context")
	}
	at := bytes.Index(content, original)
	if at < 0 || bytes.Contains(content[at+1:], original) {
		return nil, errors.New("missing or ambiguous patch context")
	}
	return bytes.Replace(content, original, replacement, 1), nil
}
