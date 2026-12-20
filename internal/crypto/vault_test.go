package crypto

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVaultEncryptDecryptAndPermissions(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "master.key")

	v, err := OpenVault(keyPath)
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}

	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat key: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 key permissions, got %o", perm)
	}

	secret := []byte(`{"access_token":"ya29.secret","refresh_token":"1//refresh"}`)
	enc, err := v.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if enc == string(secret) {
		t.Fatalf("ciphertext must not equal plaintext")
	}

	// Re-open vault from disk to verify persistence
	v2, err := OpenVault(keyPath)
	if err != nil {
		t.Fatalf("reopen OpenVault: %v", err)
	}
	dec, err := v2.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if string(dec) != string(secret) {
		t.Fatalf("mismatch: got %q want %q", dec, secret)
	}

	if _, err := v2.Decrypt("invalid-base64!!!"); err == nil {
		t.Fatalf("expected error on invalid ciphertext")
	}
}
