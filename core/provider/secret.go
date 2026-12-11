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
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

// region Constants & Errors ------------------------------------------------

// Cryptographic format version, filename, and AES-256-GCM sizing constants for SecretBox.
// SecretBox 的密文版本号、主密钥文件名、HKDF 盐值与 AES-256-GCM 尺寸常量。
const (
	secretFormatVersion  byte = 0x01
	masterKeyFileName         = "master.key"
	masterKeyWrapPurpose      = "WittyCode/MasterKeyWrap/v1"
	masterKeyHKDFSalt         = "WittyCode.SecretBox.Salt.v1"
	aes256KeySize             = 32
	gcmNonceSize              = 12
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
// NewSecretBox 在 keyRoot 下加载或生成随机 256-bit 主密钥，并以 0600 权限原子落盘。
func NewSecretBox(keyRoot string) (*SecretBox, error) {
	absRoot, err := filepath.Abs(strings.TrimSpace(keyRoot))
	if err != nil {
		return nil, fmt.Errorf("resolve secret root: %w", err)
	}

	kek, err := deriveHostWrapKey(absRoot)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(kek[:])

	keyPath := filepath.Join(absRoot, masterKeyFileName)
	wrapped, err := os.ReadFile(keyPath)
	if err == nil {
		rawMaster, unsealErr := unsealAESGCM(kek, wrapped, masterKeyWrapPurpose)
		if unsealErr != nil {
			return nil, fmt.Errorf("unseal master key: %w", unsealErr)
		}
		defer zeroBytes(rawMaster)
		if len(rawMaster) != aes256KeySize {
			return nil, ErrInvalidSecretBlob
		}
		var key [aes256KeySize]byte
		copy(key[:], rawMaster)
		return &SecretBox{masterKey: key}, nil
	}

	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read master key: %w", err)
	}

	var master [aes256KeySize]byte
	if _, err := rand.Read(master[:]); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}

	sealed, err := sealAESGCM(kek, master[:], masterKeyWrapPurpose)
	if err != nil {
		zeroBytes(master[:])
		return nil, fmt.Errorf("wrap master key: %w", err)
	}

	if err := writeFileAtomic(keyPath, sealed, 0o600); err != nil {
		zeroBytes(master[:])
		return nil, fmt.Errorf("write master key: %w", err)
	}
	return &SecretBox{masterKey: master}, nil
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

// deriveHostWrapKey derives a host- and user-bound key-encryption key using only Go stdlib.
// deriveHostWrapKey 仅用 Go 标准库收集本机用户 SID（Windows）/ machine-id（Linux）/ 主机名，派生包装密钥。
func deriveHostWrapKey(absRoot string) ([aes256KeySize]byte, error) {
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
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// zeroBytes overwrites a byte slice with zeros to limit in-memory secret lifetime.
// zeroBytes 将敏感字节切片清零以缩短密钥在内存中的滞留时间。
func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

//endregion -----------------------------------------------------------------
