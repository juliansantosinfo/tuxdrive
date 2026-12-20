package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tuxdrive/tuxdrive/internal/config"
	"github.com/tuxdrive/tuxdrive/internal/crypto"
	"github.com/tuxdrive/tuxdrive/internal/drive"
	"github.com/tuxdrive/tuxdrive/internal/store"
	"github.com/tuxdrive/tuxdrive/internal/syncer"
)

func setupTestServer(t *testing.T) (http.Handler, string) {
	t.Helper()
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	vault, err := crypto.OpenVault(paths.MasterKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sim := drive.NewSimulator()
	if err := sim.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sim.Close() })

	eng := syncer.NewEngine(st, vault, sim)
	srv := NewServer(eng, paths, "")
	return srv.Handler(), tmp
}

func TestRESTEndpointsAndOriginGuard(t *testing.T) {
	h, tmp := setupTestServer(t)

	// 1. Origin guard blocks external origins
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "127.0.0.1:8384"
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for external Origin, got %d", rec.Code)
	}

	// 2. GET /api/v1/status
	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "127.0.0.1:8384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status expected 200, got %d", rec.Code)
	}

	// 3. PUT /api/v1/settings encrypts secret and never returns it in GET
	body := `{"oauthClientId":"cid-123","oauthClientSecret":"super-secret","syncIntervalSeconds":45}`
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(body))
	req.Host = "127.0.0.1:8384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings PUT expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "super-secret") {
		t.Fatalf("secret leaked in settings response")
	}

	// 4. POST /api/v1/auth/start simulator
	authPayload, _ := json.Marshal(map[string]any{
		"provider":             "simulator",
		"localRootPath":        filepath.Join(tmp, "simroot"),
		"googleDocsMode":       "shortcut",
		"simulatorEmail":       "api@simulador.local",
		"simulatorDisplayName": "API User",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", bytes.NewReader(authPayload))
	req.Host = "127.0.0.1:8384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth/start simulator expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. POST /api/v1/simulator/inject-remote-change
	injPayload := `{"accountEmail":"api@simulador.local","section":"my_drive","remoteRelPath":"Demo/teste.txt","operation":"upsert","mimeType":"text/plain","content":"ola"}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/simulator/inject-remote-change", strings.NewReader(injPayload))
	req.Host = "127.0.0.1:8384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("inject-remote-change expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 6. Embedded fallback HTML at /
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "127.0.0.1:8384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "TuxDrive") {
		t.Fatalf("expected embedded HTML at /, got %d", rec.Code)
	}
}
