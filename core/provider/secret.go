/*
    WITTYCODE APPLICATION

	Single cross-platform AES-256-GCM + HKDF-SHA256 credential sealing box

    File    : core/provider/secret.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 14:48
	Note	: Pure Go stdlib implementation with zero per-OS source files and zero CGO.
*/

package provider

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// region Constants & Errors ------------------------------------------------

// Cryptographic format version, filename, and AES-256-GCM sizing constants for SecretBox.
// SecretBox 的密文版本号、主密钥文件名、HKDF 盐值与 AES-256-GCM 尺寸常量。
const (
	secretFormatVersion    byte = 0x01
	masterKeyFileName           = "master.key"
	masterKeyWrapPurpose        = "WittyCode/MasterKeyWrap/v1"
	masterKeyWrapPurposeV2      = "WittyCode/MasterKeyWrap/v2"
	masterKeyHKDFSalt           = "WittyCode.SecretBox.Salt.v1"
	aes256KeySize               = 32
	gcmNonceSize                = 12
)

// secretBoxInitMu serializes concurrent NewSecretBox initializations within the same process.
// secretBoxInitMu 串行化同进程内并发调用 NewSecretBox 时的主密钥创建与迁移流程，防止竞态覆盖。
var secretBoxInitMu sync.Mutex

// darwinPlatformUUID caches the macOS hardware IOPlatformUUID across calls to avoid repeated subprocess probes.
// darwinPlatformUUID 缓存 macOS 硬件 IOPlatformUUID，避免重复派生子进程查询。
var (
	darwinUUIDOnce sync.Once
	darwinUUIDVal  string
)

// Sentinel errors returned when local secret unsealing fails.
// 本地凭据解封失败时返回的哨兵错误。
var (
	// ErrSecretDecrypt indicates the blob cannot be decrypted on this machine/user or was tampered with.
	// ErrSecretDecrypt 表示密文无法在本机或当前用户下解密，或已遭篡改。
	ErrSecretDecrypt = errors.New("decrypt secret: invalid key, wrong host/user, or tampered ciphertext")
	// ErrInvalidSecretBlob indicates a malformed or unsupported secret format version.
	// ErrInvalidSecretBlob 表示密文格式损坏或版本号不受支持。
	ErrInvalidSecretBlob = errors.New("invalid secret blob format")
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// SecretBox seals and unseals local credentials using AES-256-GCM keyed by a random
// 256-bit master key wrapped to the local host and OS user identity.
// SecretBox 使用随机 256-bit 主密钥与 AES-256-GCM 加解密本地凭据，主密钥本身与本机及当前用户身份绑定。
type SecretBox struct {
	masterKey [aes256KeySize]byte
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// NewSecretBox loads or generates the random 256-bit master key under keyRoot.
// It uses stable host/user KEK v2 (transparently migrating legacy v1 master.key blobs) and guards creation against races.
// NewSecretBox 在 keyRoot 下加载或生成随机 256-bit 主密钥：采用稳定版 KEK v2（兼容旧版 v1 密文并自动原地升级），并以互斥+独占创建防止并发覆盖。
func NewSecretBox(keyRoot string) (*SecretBox, error) {
	absRoot, err := filepath.Abs(strings.TrimSpace(keyRoot))
	if err != nil {
		return nil, fmt.Errorf("resolve secret root: %w", err)
	}

	kekV2, err := deriveHostWrapKey(absRoot)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(kekV2[:])

	secretBoxInitMu.Lock()
	defer secretBoxInitMu.Unlock()

	keyPath := filepath.Join(absRoot, masterKeyFileName)
	if box, ok, loadErr := tryLoadMasterKey(keyPath, absRoot, kekV2); loadErr != nil {
		return nil, loadErr
	} else if ok {
		return box, nil
	}

	var master [aes256KeySize]byte
	if _, err := rand.Read(master[:]); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}

	sealed, err := sealAESGCM(kekV2, master[:], masterKeyWrapPurposeV2)
	if err != nil {
		zeroBytes(master[:])
		return nil, fmt.Errorf("wrap master key: %w", err)
	}

	if err := writeFileExclusive(keyPath, sealed, 0o600); err != nil {
		zeroBytes(master[:])
		if errors.Is(err, os.ErrExist) {
			// Another process created master.key concurrently; load and unseal the winning file instead of overwriting it.
			if box, ok, loadErr := tryLoadMasterKey(keyPath, absRoot, kekV2); loadErr != nil {
				return nil, loadErr
			} else if ok {
				return box, nil
			}
		}
		return nil, fmt.Errorf("write master key: %w", err)
	}
	return &SecretBox{masterKey: master}, nil
}

// tryLoadMasterKey reads keyPath if present, unsealing with KEK v2 first and migrating legacy KEK v1 transparently.
// tryLoadMasterKey 读取已存在的 master.key，优先使用稳定版 KEK v2 解封，失败时回退旧版 KEK v1 解封并自动重封升级为 v2。
func tryLoadMasterKey(keyPath, absRoot string, kekV2 [aes256KeySize]byte) (*SecretBox, bool, error) {
	wrapped, err := os.ReadFile(keyPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read master key: %w", err)
	}

	rawMaster, unsealErr := unsealAESGCM(kekV2, wrapped, masterKeyWrapPurposeV2)
	if unsealErr != nil && errors.Is(unsealErr, ErrSecretDecrypt) {
		if kekV1, v1Err := deriveLegacyHostWrapKey(absRoot); v1Err == nil {
			defer zeroBytes(kekV1[:])
			if legacyMaster, lErr := unsealAESGCM(kekV1, wrapped, masterKeyWrapPurpose); lErr == nil && len(legacyMaster) == aes256KeySize {
				rawMaster = legacyMaster
				unsealErr = nil
				if resealed, sErr := sealAESGCM(kekV2, rawMaster, masterKeyWrapPurposeV2); sErr == nil {
					_ = writeFileAtomic(keyPath, resealed, 0o600)
				}
			}
		}
	}
	if unsealErr != nil {
		return nil, false, fmt.Errorf("unseal master key: %w", unsealErr)
	}
	defer zeroBytes(rawMaster)
	if len(rawMaster) != aes256KeySize {
		return nil, false, ErrInvalidSecretBlob
	}
	var key [aes256KeySize]byte
	copy(key[:], rawMaster)
	return &SecretBox{masterKey: key}, true, nil
}

// NewSecretBoxWithKey constructs a SecretBox directly from an explicit 256-bit key (useful in tests).
// NewSecretBoxWithKey 使用显式传入的 256-bit 主密钥构造 SecretBox（用于确定性单元测试）。
func NewSecretBoxWithKey(masterKey [aes256KeySize]byte) *SecretBox {
	return &SecretBox{masterKey: masterKey}
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Seal encrypts plain with AES-256-GCM, binding purpose as both HKDF info and GCM AAD.
// Seal 使用 AES-256-GCM 加密明文字节，并将 purpose 同时绑定到派生密钥与 GCM 认证附加数据。
func (b *SecretBox) Seal(plain []byte, purpose string) ([]byte, error) {
	subKey := DeriveKeyHKDF(b.masterKey[:], []byte(masterKeyHKDFSalt), []byte(purpose))
	defer zeroBytes(subKey[:])
	return sealAESGCM(subKey, plain, purpose)
}

// Unseal authenticates and decrypts a blob produced by Seal with the matching purpose.
// Unseal 校验并解密由 Seal 生成的密文（purpose 不一致或密文被篡改时返回 ErrSecretDecrypt）。
func (b *SecretBox) Unseal(blob []byte, purpose string) ([]byte, error) {
	subKey := DeriveKeyHKDF(b.masterKey[:], []byte(masterKeyHKDFSalt), []byte(purpose))
	defer zeroBytes(subKey[:])
	return unsealAESGCM(subKey, blob, purpose)
}

// SealString encrypts a UTF-8 string and returns standard base64 text.
// SealString 加密 UTF-8 字符串并返回标准 base64 编码密文。
func (b *SecretBox) SealString(plain, purpose string) (string, error) {
	blob, err := b.Seal([]byte(plain), purpose)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(blob), nil
}

// UnsealString decodes base64 ciphertext produced by SealString.
// UnsealString 解码并解密由 SealString 生成的 base64 密文。
func (b *SecretBox) UnsealString(encoded, purpose string) (string, error) {
	blob, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", ErrInvalidSecretBlob
	}
	plain, err := b.Unseal(blob, purpose)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// Close wipes the in-memory master key bytes when the box is no longer needed.
// Close 清零内存中的主密钥字节。
func (b *SecretBox) Close() {
	zeroBytes(b.masterKey[:])
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// DeriveKeyHKDF implements single-block RFC 5869 HKDF-SHA256 yielding a 32-byte (256-bit) key.
// DeriveKeyHKDF 实现单块 RFC 5869 HKDF-SHA256 密钥派生，输出 32 字节（256-bit）密钥。
func DeriveKeyHKDF(ikm, salt, info []byte) [aes256KeySize]byte {
	extractMac := hmac.New(sha256.New, salt)
	extractMac.Write(ikm)
	prk := extractMac.Sum(nil)
	defer zeroBytes(prk)

	expandMac := hmac.New(sha256.New, prk)
	expandMac.Write(info)
	expandMac.Write([]byte{0x01})
	okm := expandMac.Sum(nil)
	defer zeroBytes(okm)

	var out [aes256KeySize]byte
	copy(out[:], okm)
	return out
}

// sealAESGCM encrypts plain using AES-256-GCM with a random 12-byte nonce and version prefix.
// sealAESGCM 生成随机 12 字节 nonce，使用 AES-256-GCM 加密并拼装带版本号前缀的密文。
func sealAESGCM(key [aes256KeySize]byte, plain []byte, aad string) ([]byte, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}

	nonce := make([]byte, gcmNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}

	sealed := gcm.Seal(nil, nonce, plain, []byte(aad))
	out := make([]byte, 0, 1+gcmNonceSize+len(sealed))
	out = append(out, secretFormatVersion)
	out = append(out, nonce...)
	out = append(out, sealed...)
	return out, nil
}

// unsealAESGCM verifies the version prefix and GCM authentication tag before decrypting blob.
// unsealAESGCM 校验版本号前缀与 GCM 认证标签，通过后返回明文字节。
func unsealAESGCM(key [aes256KeySize]byte, blob []byte, aad string) ([]byte, error) {
	if len(blob) < 1+gcmNonceSize+16 {
		return nil, ErrInvalidSecretBlob
	}
	if blob[0] != secretFormatVersion {
		return nil, ErrInvalidSecretBlob
	}

	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}

	nonce := blob[1 : 1+gcmNonceSize]
	ciphertext := blob[1+gcmNonceSize:]
	plain, err := gcm.Open(nil, nonce, ciphertext, []byte(aad))
	if err != nil {
		return nil, ErrSecretDecrypt
	}
	return plain, nil
}

// deriveHostWrapKey derives a stable host- and user-bound KEK v2 resilient to hostname/DHCP changes and Windows path casing.
// deriveHostWrapKey 派生抗主机名漂移与路径大小写差异的稳定版 KEK v2（Windows 仅绑定稳定 SID，Linux 绑定 machine-id，macOS 绑定 IOPlatformUUID）。
func deriveHostWrapKey(absRoot string) ([aes256KeySize]byte, error) {
	u, err := user.Current()
	if err != nil {
		return [aes256KeySize]byte{}, fmt.Errorf("read current os user: %w", err)
	}

	var parts []string
	parts = append(parts, "uid="+u.Uid)
	parts = append(parts, "root="+canonicalSecretRoot(absRoot))

	// Windows SIDs (S-1-...) already bind user + machine/domain identity without volatile COMPUTERNAME\ in Username.
	if !strings.HasPrefix(u.Uid, "S-1-") {
		if machineID := readOptionalMachineID(); machineID != "" {
			parts = append(parts, "mid="+machineID)
		} else if runtime.GOOS == "darwin" {
			if platUUID := readDarwinPlatformUUID(); platUUID != "" {
				parts = append(parts, "plat="+platUUID)
			}
		}
	}

	material := []byte(strings.Join(parts, "\x00"))
	defer zeroBytes(material)
	return DeriveKeyHKDF(material, []byte(masterKeyHKDFSalt), []byte(masterKeyWrapPurposeV2)), nil
}

// deriveLegacyHostWrapKey reproduces the legacy v1 KEK derivation strictly for transparent one-way migration to KEK v2.
// deriveLegacyHostWrapKey 复现旧版 v1 KEK 派生逻辑，仅用于存量 master.key 的无感解密并升级为 v2。
func deriveLegacyHostWrapKey(absRoot string) ([aes256KeySize]byte, error) {
	u, err := user.Current()
	if err != nil {
		return [aes256KeySize]byte{}, fmt.Errorf("read current os user: %w", err)
	}

	var parts []string
	parts = append(parts, "uid="+u.Uid)
	parts = append(parts, "user="+u.Username)
	parts = append(parts, "root="+filepath.Clean(absRoot))

	if machineID := readOptionalMachineID(); machineID != "" {
		parts = append(parts, "mid="+machineID)
	} else if !strings.HasPrefix(u.Uid, "S-1-5-21-") {
		if host, hostErr := os.Hostname(); hostErr == nil && host != "" {
			parts = append(parts, "host="+host)
		}
	}

	material := []byte(strings.Join(parts, "\x00"))
	defer zeroBytes(material)
	return DeriveKeyHKDF(material, []byte(masterKeyHKDFSalt), []byte(masterKeyWrapPurpose)), nil
}

// canonicalSecretRoot normalizes keyRoot by resolving symlinks (falling back to existing parent) and folding case on Windows/macOS.
// canonicalSecretRoot 解析符号链接并在大小写不敏感平台（Windows/macOS）归一化目录大小写，消除路径写法差异导致的 KEK 漂移。
func canonicalSecretRoot(absRoot string) string {
	clean := filepath.Clean(absRoot)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		clean = filepath.Clean(resolved)
	} else if parent := filepath.Dir(clean); parent != clean {
		if resolvedParent, pErr := filepath.EvalSymlinks(parent); pErr == nil {
			clean = filepath.Clean(filepath.Join(resolvedParent, filepath.Base(clean)))
		}
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(clean)
	}
	return clean
}

// readDarwinPlatformUUID queries macOS hardware IOPlatformUUID once via ioreg (never falls back to volatile os.Hostname).
// readDarwinPlatformUUID 在 macOS 上通过 ioreg 读取稳定的硬件 IOPlatformUUID 并进程内缓存。
func readDarwinPlatformUUID() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	darwinUUIDOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
		if err != nil {
			return
		}
		for _, line := range strings.Split(string(out), "\n") {
			if !strings.Contains(line, "IOPlatformUUID") {
				continue
			}
			parts := strings.Split(line, "\"")
			if len(parts) >= 4 {
				if id := strings.TrimSpace(parts[3]); id != "" {
					darwinUUIDVal = id
					return
				}
			}
		}
	})
	return darwinUUIDVal
}

// writeFileExclusive creates target atomically using O_CREATE|O_EXCL so concurrent processes never overwrite an existing master key.
// writeFileExclusive 使用 O_CREATE|O_EXCL 独占创建主密钥文件并执行 Sync 落盘，防止多进程并发初始化互相覆盖。
func writeFileExclusive(target string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(target)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(target)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(target)
		return err
	}
	return nil
}

// readOptionalMachineID reads /etc/machine-id or /var/lib/dbus/machine-id when available on Unix hosts.
// readOptionalMachineID 在 Linux/Unix 主机上尝试读取系统 machine-id，不可用时返回空字符串。
func readOptionalMachineID() string {
	for _, candidate := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		data, err := os.ReadFile(candidate)
		if err != nil {
			continue
		}
		if id := strings.TrimSpace(string(data)); id != "" {
			return id
		}
	}
	return ""
}

// writeFileAtomic writes data to a temporary sibling file and atomically renames it onto target.
// writeFileAtomic 先写入同目录临时文件再原子重命名，避免中断导致截断损坏。
func writeFileAtomic(target string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".secret-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()

	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Never pre-remove target (e.g. master.key) on transient Windows AV/indexer locks; retry atomic Rename safely instead.
	var renameErr error
	for attempt := 0; attempt < 3; attempt++ {
		if renameErr = os.Rename(tmpPath, target); renameErr == nil {
			cleanup = false
			return nil
		}
		if attempt < 2 {
			time.Sleep(time.Duration(attempt+1) * 15 * time.Millisecond)
		}
	}
	return renameErr
}

// zeroBytes overwrites a byte slice with zeros to limit in-memory secret lifetime.
// zeroBytes 将敏感字节切片清零以缩短密钥在内存中的滞留时间。
func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

//endregion -----------------------------------------------------------------
