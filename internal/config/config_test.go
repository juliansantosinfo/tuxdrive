package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionAndDefaults(t *testing.T) {
	if Version != "1.4.4" {
		t.Fatalf("Version = %q, want 1.4.4", Version)
	}
	if !strings.HasSuffix(DefaultListenAddr, ":58384") {
		t.Fatalf("DefaultListenAddr = %q, want :58384", DefaultListenAddr)
	}
}

func TestResolveOAuthCredentials(t *testing.T) {
	origID, origSec := BuiltinOAuthClientID, BuiltinOAuthClientSecret
	t.Cleanup(func() {
		BuiltinOAuthClientID, BuiltinOAuthClientSecret = origID, origSec
	})

	BuiltinOAuthClientID, BuiltinOAuthClientSecret = "", ""
	if HasBuiltinOAuth() {
		t.Fatal("expected HasBuiltinOAuth() == false")
	}
	if id, sec, src := ResolveOAuthCredentials("", ""); src != "none" || id != "" || sec != "" {
		t.Fatalf("got (%q, %q, %q), want none", id, sec, src)
	}

	BuiltinOAuthClientID, BuiltinOAuthClientSecret = "built-id", "built-sec"
	if !HasBuiltinOAuth() {
		t.Fatal("expected HasBuiltinOAuth() == true")
	}
	if id, sec, src := ResolveOAuthCredentials("", ""); src != "builtin" || id != "built-id" || sec != "built-sec" {
		t.Fatalf("got (%q, %q, %q), want builtin", id, sec, src)
	}

	if id, sec, src := ResolveOAuthCredentials("cust-id", "cust-sec"); src != "custom" || id != "cust-id" || sec != "cust-sec" {
		t.Fatalf("got (%q, %q, %q), want custom", id, sec, src)
	}
}

func TestExpandPathAndResolvePaths(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	if got := ExpandPath("~/Documents"); got != filepath.Join(home, "Documents") {
		t.Fatalf("ExpandPath = %q", got)
	}
	if got := ExpandPath(""); got != "" {
		t.Fatalf("ExpandPath empty = %q", got)
	}

	tmp := t.TempDir()
	p, err := ResolvePaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if !strings.HasSuffix(p.DBPath, "state.db") {
		t.Fatalf("unexpected DBPath: %q", p.DBPath)
	}
}
