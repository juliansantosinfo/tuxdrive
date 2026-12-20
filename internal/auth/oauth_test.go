package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPKCEStateAndBuildAuthURL(t *testing.T) {
	pkce, err := GeneratePKCE()
	if err != nil || pkce.Verifier == "" || pkce.Challenge == "" {
		t.Fatalf("GeneratePKCE failed: %+v, err=%v", pkce, err)
	}
	state, err := RandomState()
	if err != nil || len(state) < 10 {
		t.Fatalf("RandomState failed: %q, err=%v", state, err)
	}

	u := BuildAuthURL("", "cid-1", "http://127.0.0.1:9999/cb", state, pkce.Challenge)
	if !strings.Contains(u, "client_id=cid-1") || !strings.Contains(u, "code_challenge_method=S256") {
		t.Fatalf("unexpected BuildAuthURL: %q", u)
	}
}

func TestHasDriveScopeAndTokenExpiry(t *testing.T) {
	if !HasDriveScope("") || !HasDriveScope("openid https://www.googleapis.com/auth/drive email") {
		t.Fatal("expected HasDriveScope to return true")
	}
	if HasDriveScope("openid email profile") {
		t.Fatal("expected HasDriveScope to return false when drive scope missing")
	}

	if !(Token{}).IsExpired() {
		t.Fatal("empty token must be expired")
	}
	if (Token{AccessToken: "ok", Expiry: time.Now().Add(time.Hour)}).IsExpired() {
		t.Fatal("future token should not be expired")
	}
	if !(Token{AccessToken: "soon", Expiry: time.Now().Add(10 * time.Second)}).IsExpired() {
		t.Fatal("token within 60s should be treated as expired")
	}
}

func TestExchangeCodeAndFetchUserInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","token_type":"Bearer","expires_in":3600,"scope":"https://www.googleapis.com/auth/drive"}`))
		case "/userinfo":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"email":"tester@example.com","name":"Tester","picture":"https://example.com/p.png"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	tok, err := ExchangeCode(context.Background(), srv.URL+"/token", "cid", "csec", "code123", "http://127.0.0.1/cb", "verif")
	if err != nil {
		t.Fatalf("ExchangeCode: %v", err)
	}
	if tok.AccessToken != "at-1" || tok.RefreshToken != "rt-1" {
		t.Fatalf("unexpected token: %+v", tok)
	}

	ui, err := FetchUserInfo(context.Background(), srv.URL+"/userinfo", tok.AccessToken)
	if err != nil {
		t.Fatalf("FetchUserInfo: %v", err)
	}
	if ui.Email != "tester@example.com" || ui.Name != "Tester" {
		t.Fatalf("unexpected userinfo: %+v", ui)
	}
}
