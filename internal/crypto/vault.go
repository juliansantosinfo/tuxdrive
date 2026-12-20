package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const keySize = 32 // AES-256

// Vault encrypts and decrypts sensitive strings (OAuth tokens, client secrets) using AES-256-GCM.
type Vault struct {
	key []byte
}

// OpenVault loads or creates a 256-bit master key at keyPath with 0600 permissions.
func OpenVault(keyPath string) (*Vault, error) {
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		return nil, fmt.Errorf("create key dir: %w", err)
	}

	raw, err := os.ReadFile(keyPath)
	if err == nil {
		trimmed := strings.TrimSpace(string(raw))
		key, decErr := base64.StdEncoding.DecodeString(trimmed)
		if decErr == nil && len(key) == keySize {
			_ = os.Chmod(keyPath, 0o600)
			return &Vault{key: key}, nil
		}
		if len(raw) == keySize {
			_ = os.Chmod(keyPath, 0o600)
			return &Vault{key: raw}, nil
		}
		return nil, errors.New("invalid master key format")
	}
	if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read master key: %w", err)
	}

	key := make([]byte, keySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(key) + "\n"
	if err := os.WriteFile(keyPath, []byte(encoded), 0o600); err != nil {
		return nil, fmt.Errorf("write master key: %w", err)
	}
	_ = os.Chmod(keyPath, 0o600)
	return &Vault{key: key}, nil
}

// Encrypt encrypts plaintext and returns a base64-encoded nonce+ciphertext string.
func (v *Vault) Encrypt(plaintext []byte) (string, error) {
	block, err := aes.NewCipher(v.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt decrypts a base64-encoded nonce+ciphertext string produced by Encrypt.
func (v *Vault) Decrypt(encoded string) ([]byte, error) {
	if strings.TrimSpace(encoded) == "" {
		return nil, errors.New("empty ciphertext")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, fmt.Errorf("decode ciphertext: %w", err)
	}
	block, err := aes.NewCipher(v.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return nil, errors.New("ciphertext too short")
	}
	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	return plaintext, nil
}
