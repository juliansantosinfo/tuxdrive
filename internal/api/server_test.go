package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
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

func TestOAuthSecretValidationInlineAndSyncCallback(t *testing.T) {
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

	// Fake Google OAuth2 + userinfo server
	failExchange := true
	returnedScope := "https://www.googleapis.com/auth/drive openid email profile"
	oauthMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if failExchange {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"Unauthorized"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "ya29.mock-access",
				"refresh_token": "1//mock-refresh",
				"token_type":    "Bearer",
				"scope":         returnedScope,
				"expires_in":    3600,
			})
		case "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"email": "julian.real@gmail.com",
				"name":  "Julian Real",
			})
		}
	}))
	defer oauthMock.Close()

	eng := syncer.NewEngine(st, vault, nil)
	srv := NewServer(eng, paths, "")
	srv.OAuthTokenURL = oauthMock.URL + "/token"
	srv.OAuthUserInfoURL = oauthMock.URL + "/userinfo"
	h := srv.Handler()

	// 1. Only clientId set -> oauthConfigured must be false, auth/start google -> MISSING_CLIENT_SECRET
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"oauthClientId":"cid-only"}`))
	req.Host = "127.0.0.1:8384"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings put: %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "127.0.0.1:8384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"oauthConfigured":false`) {
		t.Fatalf("expected oauthConfigured:false when secret is missing, got %s", rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", strings.NewReader(`{"provider":"google"}`))
	req.Host = "127.0.0.1:8384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "MISSING_CLIENT_SECRET") {
		t.Fatalf("expected 400 MISSING_CLIENT_SECRET, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Inline oauthClientId + oauthClientSecret in auth/start + test synchronous failure callback
	inlineBody, _ := json.Marshal(map[string]any{
		"provider":          "google",
		"oauthClientId":     "cid-inline",
		"oauthClientSecret": "GOCSPX-inline-secret",
		"localRootPath":     filepath.Join(tmp, "google-root"),
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", bytes.NewReader(inlineBody))
	req.Host = "127.0.0.1:8384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth/start inline expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var startResp struct {
		SessionID   string `json:"sessionId"`
		AuthURL     string `json:"authUrl"`
		CallbackURL string `json:"callbackUrl"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &startResp)

	// Verify PUT /settings with empty oauthClientSecret does NOT wipe saved secret
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"oauthClientSecret":"","syncIntervalSeconds":60}`))
	req.Host = "127.0.0.1:8384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"hasOauthClientSecret":true`) {
		t.Fatalf("expected hasOauthClientSecret:true to be preserved, got %s", rec.Body.String())
	}

	// Hit callback while token exchange fails -> browser must receive HTTP 400 synchronously
	au, _ := url.Parse(startResp.AuthURL)
	state := au.Query().Get("state")
	cbResp, err := http.Get(startResp.CallbackURL + "?code=badcode&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatalf("callback get: %v", err)
	}
	cbBody, _ := io.ReadAll(cbResp.Body)
	_ = cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusBadRequest || !strings.Contains(string(cbBody), "invalid_client") {
		t.Fatalf("expected synchronous 400 HTML with error, got %d: %s", cbResp.StatusCode, string(cbBody))
	}

	// 3. Token without Drive scope must be rejected synchronously in /oauth/callback
	failExchange = false
	returnedScope = "openid email profile"
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", bytes.NewReader(inlineBody))
	req.Host = "127.0.0.1:8384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &startResp)
	au, _ = url.Parse(startResp.AuthURL)
	if au.Query().Get("include_granted_scopes") != "true" {
		t.Fatalf("expected include_granted_scopes=true in authUrl, got %s", startResp.AuthURL)
	}
	state = au.Query().Get("state")
	cbResp, err = http.Get(startResp.CallbackURL + "?code=noscope&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatalf("noscope callback: %v", err)
	}
	cbBody, _ = io.ReadAll(cbResp.Body)
	_ = cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusBadRequest || !strings.Contains(string(cbBody), "Permissão do Google Drive não foi marcada") {
		t.Fatalf("expected 400 missing drive scope HTML, got %d: %s", cbResp.StatusCode, string(cbBody))
	}

	// 4. Now succeed token exchange with full Drive scope and test reconnection of same email
	returnedScope = "https://www.googleapis.com/auth/drive openid email profile"
	for attempt := 1; attempt <= 2; attempt++ {
		req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", bytes.NewReader(inlineBody))
		req.Host = "127.0.0.1:8384"
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("attempt %d auth/start failed: %d %s", attempt, rec.Code, rec.Body.String())
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &startResp)
		au, _ = url.Parse(startResp.AuthURL)
		state = au.Query().Get("state")
		cbResp, err = http.Get(startResp.CallbackURL + "?code=goodcode&state=" + url.QueryEscape(state))
		if err != nil {
			t.Fatalf("attempt %d callback: %v", attempt, err)
		}
		cbBody, _ = io.ReadAll(cbResp.Body)
		_ = cbResp.Body.Close()
		if cbResp.StatusCode != http.StatusOK || !strings.Contains(string(cbBody), "julian.real@gmail.com") {
			t.Fatalf("attempt %d expected 200 HTML with email, got %d: %s", attempt, cbResp.StatusCode, string(cbBody))
		}
	}

	accs, _ := st.ListAccounts()
	if len(accs) != 1 || accs[0].Email != "julian.real@gmail.com" {
		t.Fatalf("expected 1 reconnected account, got %+v", accs)
	}

	// 4. ExpandPath ~/ check
	home, _ := os.UserHomeDir()
	if got := config.ExpandPath("~/TuxDrive/test"); got != filepath.Join(home, "TuxDrive", "test") {
		t.Fatalf("ExpandPath mismatch: got %s", got)
	}
}
