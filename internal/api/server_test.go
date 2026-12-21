package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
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
	req.Host = "127.0.0.1:58384"
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for external Origin, got %d", rec.Code)
	}

	// 2. GET /api/v1/status
	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status expected 200, got %d", rec.Code)
	}

	// 3. PUT /api/v1/settings encrypts secret and never returns it in GET
	body := `{"oauthClientId":"cid-123","oauthClientSecret":"super-secret","syncIntervalSeconds":45}`
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(body))
	req.Host = "127.0.0.1:58384"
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
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth/start simulator expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. POST /api/v1/simulator/inject-remote-change
	injPayload := `{"accountEmail":"api@simulador.local","section":"my_drive","remoteRelPath":"Demo/teste.txt","operation":"upsert","mimeType":"text/plain","content":"ola"}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/simulator/inject-remote-change", strings.NewReader(injPayload))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("inject-remote-change expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 6. Embedded fallback HTML at /
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "127.0.0.1:58384"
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
	req.Host = "127.0.0.1:58384"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings put: %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"oauthConfigured":false`) {
		t.Fatalf("expected oauthConfigured:false when secret is missing, got %s", rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", strings.NewReader(`{"provider":"google"}`))
	req.Host = "127.0.0.1:58384"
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
	req.Host = "127.0.0.1:58384"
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
	req.Host = "127.0.0.1:58384"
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
	req.Host = "127.0.0.1:58384"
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
		req.Host = "127.0.0.1:58384"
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

func TestRemotePanelAuthAndSettings(t *testing.T) {
	h, _ := setupTestServer(t)

	// 1. Remote access blocked by default (403 FORBIDDEN_HOST)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "192.168.1.50:58384"
	req.RemoteAddr = "192.168.1.100:55123"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "FORBIDDEN_HOST") {
		t.Fatalf("expected 403 FORBIDDEN_HOST, got %d: %s", rec.Code, rec.Body.String())
	}

	// Also blocked when X-Forwarded-For is present even with localhost Host
	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "127.0.0.1:58384"
	req.Header.Set("X-Forwarded-For", "203.0.113.5")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when X-Forwarded-For present with remote disabled, got %d", rec.Code)
	}

	// 2. Enabling remoteAccessEnabled without password must fail with 400 REMOTE_PASSWORD_REQUIRED
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"remoteAccessEnabled":true,"listenAddr":"0.0.0.0:58384"}`))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "REMOTE_PASSWORD_REQUIRED") {
		t.Fatalf("expected 400 REMOTE_PASSWORD_REQUIRED, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Enable remote access with password
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"remoteAccessEnabled":true,"listenAddr":"0.0.0.0:58384","remotePassword":"MinhaSenhaForte123"}`))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"hasRemotePassword":true`) {
		t.Fatalf("expected 200 with hasRemotePassword:true, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Direct loopback still works without password
	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected direct loopback 200 without auth, got %d", rec.Code)
	}

	// 5. Remote access requires auth -> panel-status shows authRequired:true, /status returns 401 PANEL_AUTH_REQUIRED
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/panel-status", nil)
	req.Host = "192.168.1.50:58384"
	req.RemoteAddr = "192.168.1.100:55123"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"authRequired":true`) {
		t.Fatalf("expected panel-status 200 authRequired:true, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "192.168.1.50:58384"
	req.RemoteAddr = "192.168.1.100:55123"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "PANEL_AUTH_REQUIRED") {
		t.Fatalf("expected 401 PANEL_AUTH_REQUIRED, got %d: %s", rec.Code, rec.Body.String())
	}

	// 6. Login via panel-login sets tuxdrive_session cookie
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/panel-login", strings.NewReader(`{"password":"MinhaSenhaForte123"}`))
	req.Host = "192.168.1.50:58384"
	req.RemoteAddr = "192.168.1.100:55123"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("panel-login expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != "tuxdrive_session" {
		t.Fatalf("expected tuxdrive_session cookie, got %+v", cookies)
	}
	sessionCookie := cookies[0]

	// Access with cookie succeeds
	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "192.168.1.50:58384"
	req.RemoteAddr = "192.168.1.100:55123"
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with session cookie, got %d: %s", rec.Code, rec.Body.String())
	}

	// Access with Authorization: Bearer succeeds
	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "192.168.1.50:58384"
	req.RemoteAddr = "192.168.1.100:55123"
	req.Header.Set("Authorization", "Bearer MinhaSenhaForte123")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with Bearer password, got %d: %s", rec.Code, rec.Body.String())
	}

	// Logout invalidates cookie
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/panel-logout", nil)
	req.Host = "192.168.1.50:58384"
	req.RemoteAddr = "192.168.1.100:55123"
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("panel-logout expected 200, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "192.168.1.50:58384"
	req.RemoteAddr = "192.168.1.100:55123"
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", rec.Code)
	}
}

func TestManualOAuthSessionComplete(t *testing.T) {
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	vault, _ := crypto.OpenVault(paths.MasterKeyPath)
	st, _ := store.Open(paths.DBPath)
	defer st.Close()

	oauthMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "ya29.manual",
				"refresh_token": "1//manual",
				"token_type":    "Bearer",
				"scope":         "https://www.googleapis.com/auth/drive openid email profile",
				"expires_in":    3600,
			})
		case "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"email": "headless@gmail.com",
				"name":  "Headless User",
			})
		}
	}))
	defer oauthMock.Close()

	eng := syncer.NewEngine(st, vault, nil)
	srv := NewServer(eng, paths, "")
	srv.OAuthTokenURL = oauthMock.URL + "/token"
	srv.OAuthUserInfoURL = oauthMock.URL + "/userinfo"
	h := srv.Handler()

	startBody, _ := json.Marshal(map[string]any{
		"provider":          "google",
		"oauthClientId":     "cid-headless",
		"oauthClientSecret": "GOCSPX-headless",
		"localRootPath":     filepath.Join(tmp, "headless-drive"),
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", bytes.NewReader(startBody))
	req.Host = "127.0.0.1:58384"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth/start failed: %d %s", rec.Code, rec.Body.String())
	}
	var startResp struct {
		SessionID   string `json:"sessionId"`
		AuthURL     string `json:"authUrl"`
		CallbackURL string `json:"callbackUrl"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &startResp)
	au, _ := url.Parse(startResp.AuthURL)
	state := au.Query().Get("state")

	// 1. Invalid state rejected
	badStatePayload, _ := json.Marshal(map[string]string{
		"callbackUrl": startResp.CallbackURL + "?code=abc&state=wrongstate",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/sessions/"+startResp.SessionID+"/complete", bytes.NewReader(badStatePayload))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "INVALID_OAUTH_STATE") {
		t.Fatalf("expected INVALID_OAUTH_STATE, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Missing drive scope in callback URL rejected
	noScopePayload, _ := json.Marshal(map[string]string{
		"callbackUrl": startResp.CallbackURL + "?code=abc&state=" + url.QueryEscape(state) + "&scope=openid+email",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/sessions/"+startResp.SessionID+"/complete", bytes.NewReader(noScopePayload))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "MISSING_DRIVE_SCOPE") {
		t.Fatalf("expected MISSING_DRIVE_SCOPE, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Valid callback URL completes session and creates account
	goodPayload, _ := json.Marshal(map[string]string{
		"callbackUrl": startResp.CallbackURL + "?code=goodcode&state=" + url.QueryEscape(state) + "&scope=https://www.googleapis.com/auth/drive+openid",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/sessions/"+startResp.SessionID+"/complete", bytes.NewReader(goodPayload))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "headless@gmail.com") {
		t.Fatalf("expected 200 completed session with headless@gmail.com, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestRelocateEndpointContract(t *testing.T) {
	h, tmp := setupTestServer(t)

	// Connect simulator account
	oldRoot := filepath.Join(tmp, "drive-old")
	startBody, _ := json.Marshal(map[string]any{
		"provider":      "simulator",
		"email":         "relocate@example.com",
		"localRootPath": oldRoot,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", bytes.NewReader(startBody))
	req.Host = "127.0.0.1:58384"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth/start simulator failed: %d %s", rec.Code, rec.Body.String())
	}
	var startOut struct {
		Account store.Account `json:"account"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &startOut); err != nil {
		t.Fatal(err)
	}
	if startOut.Account.ID == "" {
		t.Fatalf("expected account ID in auth/start response: %s", rec.Body.String())
	}

	// Relocate using canonical frontend payload {"newLocalRootPath": "...", "mode": "move"}
	newRoot := filepath.Join(tmp, "drive-new")
	relocateBody, _ := json.Marshal(map[string]string{
		"newLocalRootPath": newRoot,
		"mode":             "move",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/accounts/"+startOut.Account.ID+"/relocate", bytes.NewReader(relocateBody))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from relocate, got %d: %s", rec.Code, rec.Body.String())
	}
	var relOut struct {
		Account      store.Account `json:"account"`
		PreviousPath string        `json:"previousPath"`
		NewPath      string        `json:"newPath"`
		Mode         string        `json:"mode"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &relOut); err != nil {
		t.Fatal(err)
	}
	if relOut.NewPath != newRoot || relOut.PreviousPath != oldRoot || relOut.Mode != "move" || relOut.Account.LocalRootPath != newRoot {
		t.Fatalf("unexpected relocate response: %+v", relOut)
	}
}

func TestHybridBuiltinAndCustomOAuth(t *testing.T) {
	origID, origSecret := config.BuiltinOAuthClientID, config.BuiltinOAuthClientSecret
	t.Cleanup(func() {
		config.BuiltinOAuthClientID = origID
		config.BuiltinOAuthClientSecret = origSecret
	})

	h, tmp := setupTestServer(t)

	// 1. Neither built-in nor custom configured -> oauthConfigured: false, builtinOauthAvailable: false, oauthSource: "none"
	config.BuiltinOAuthClientID = ""
	config.BuiltinOAuthClientSecret = ""
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "127.0.0.1:58384"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status failed: %d %s", rec.Code, rec.Body.String())
	}
	var statusOut struct {
		OAuthConfigured       bool   `json:"oauthConfigured"`
		BuiltinOAuthAvailable bool   `json:"builtinOauthAvailable"`
		OAuthSource           string `json:"oauthSource"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &statusOut)
	if statusOut.OAuthConfigured || statusOut.BuiltinOAuthAvailable || statusOut.OAuthSource != "none" {
		t.Fatalf("expected none OAuth state, got %+v", statusOut)
	}

	// 2. Built-in configured, no custom -> oauthConfigured: true, builtinOauthAvailable: true, oauthSource: "builtin"
	config.BuiltinOAuthClientID = "builtin-client-id.apps.googleusercontent.com"
	config.BuiltinOAuthClientSecret = "GOCSPX-builtin-super-secret"

	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &statusOut)
	if !statusOut.OAuthConfigured || !statusOut.BuiltinOAuthAvailable || statusOut.OAuthSource != "builtin" {
		t.Fatalf("expected builtin OAuth state, got %+v", statusOut)
	}

	// GET /api/v1/settings must report builtinOauthAvailable/oauthSource and never leak built-in secret
	req = httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), config.BuiltinOAuthClientSecret) {
		t.Fatalf("settings leaked BuiltinOAuthClientSecret!")
	}
	var settingsOut store.AppSettings
	_ = json.Unmarshal(rec.Body.Bytes(), &settingsOut)
	if !settingsOut.BuiltinOAuthAvailable || settingsOut.OAuthSource != "builtin" {
		t.Fatalf("expected builtin settings metadata, got %+v", settingsOut)
	}

	// POST /api/v1/auth/start with provider=google uses built-in client_id in authUrl
	startBody, _ := json.Marshal(map[string]any{
		"provider":      "google",
		"localRootPath": filepath.Join(tmp, "builtin-drive"),
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", bytes.NewReader(startBody))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth/start with builtin failed: %d %s", rec.Code, rec.Body.String())
	}
	var startResp struct {
		Status  string `json:"status"`
		AuthURL string `json:"authUrl"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &startResp)
	if startResp.Status != "pending_browser" || !strings.Contains(startResp.AuthURL, "client_id="+url.QueryEscape(config.BuiltinOAuthClientID)) {
		t.Fatalf("expected pending_browser with built-in client_id, got %+v", startResp)
	}

	// 3. Save custom OAuth credentials -> oauthSource: "custom" and authUrl uses custom client_id
	customID := "custom-client-id.apps.googleusercontent.com"
	putBody, _ := json.Marshal(map[string]any{
		"oauthClientId":     customID,
		"oauthClientSecret": "GOCSPX-custom-secret",
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewReader(putBody))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT settings failed: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &settingsOut)
	if settingsOut.OAuthSource != "custom" || !settingsOut.BuiltinOAuthAvailable {
		t.Fatalf("expected custom OAuth source, got %+v", settingsOut)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", bytes.NewReader(startBody))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth/start with custom failed: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &startResp)
	if !strings.Contains(startResp.AuthURL, "client_id="+url.QueryEscape(customID)) {
		t.Fatalf("expected authUrl to use custom client_id, got %s", startResp.AuthURL)
	}

	// 4. Clear custom credentials -> reverts automatically to oauthSource: "builtin"
	clearBody, _ := json.Marshal(map[string]any{
		"oauthClientId":          "",
		"clearOauthClientSecret": true,
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewReader(clearBody))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT settings clear failed: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &settingsOut)
	if settingsOut.OAuthSource != "builtin" || !settingsOut.BuiltinOAuthAvailable {
		t.Fatalf("expected revert to builtin OAuth source, got %+v", settingsOut)
	}
}

func TestQuotaRefreshAndDiskCheckEndpoints(t *testing.T) {
	h, tmp := setupTestServer(t)

	// 1. GET /api/v1/system/disk-check for a non-existent child path
	targetPath := filepath.Join(tmp, "new-folder", "MyDrive")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/disk-check?path="+url.QueryEscape(targetPath), nil)
	req.Host = "127.0.0.1:58384"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("system/disk-check failed: %d %s", rec.Code, rec.Body.String())
	}
	var sysDisk syncer.DiskCheckResult
	if err := json.Unmarshal(rec.Body.Bytes(), &sysDisk); err != nil {
		t.Fatal(err)
	}
	if sysDisk.CheckedPath != tmp || sysDisk.FreeBytes <= 0 || sysDisk.DriveRequiredBytes != 0 || !sysDisk.Sufficient {
		t.Fatalf("unexpected system/disk-check result: %+v", sysDisk)
	}

	// 2. Connect simulator account -> quota should already be populated immediately
	startBody, _ := json.Marshal(map[string]any{
		"provider":      "simulator",
		"email":         "quotacheck@sim.local",
		"localRootPath": filepath.Join(tmp, "quota-drive"),
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", bytes.NewReader(startBody))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth/start simulator failed: %d %s", rec.Code, rec.Body.String())
	}
	var startOut struct {
		Account store.Account `json:"account"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &startOut)
	if startOut.Account.QuotaUsedBytes <= 0 || startOut.Account.QuotaTotalBytes <= 0 {
		t.Fatalf("expected immediate quota after auth/start, got used=%d total=%d", startOut.Account.QuotaUsedBytes, startOut.Account.QuotaTotalBytes)
	}

	// 3. POST /api/v1/accounts/{id}/refresh-quota returns 200 with updated account
	req = httptest.NewRequest(http.MethodPost, "/api/v1/accounts/"+startOut.Account.ID+"/refresh-quota", nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh-quota failed: %d %s", rec.Code, rec.Body.String())
	}
	var refreshed store.Account
	_ = json.Unmarshal(rec.Body.Bytes(), &refreshed)
	if refreshed.QuotaUsedBytes <= 0 || refreshed.QuotaTotalBytes <= 0 {
		t.Fatalf("expected positive quota from refresh-quota, got %+v", refreshed)
	}

	// 4. GET /api/v1/accounts/{id}/disk-check compares against account.QuotaUsedBytes
	req = httptest.NewRequest(http.MethodGet, "/api/v1/accounts/"+startOut.Account.ID+"/disk-check?path="+url.QueryEscape(targetPath), nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("account disk-check failed: %d %s", rec.Code, rec.Body.String())
	}
	var accDisk syncer.DiskCheckResult
	_ = json.Unmarshal(rec.Body.Bytes(), &accDisk)
	if accDisk.DriveRequiredBytes != refreshed.QuotaUsedBytes || accDisk.CheckedPath != tmp {
		t.Fatalf("expected driveRequiredBytes=%d and checkedPath=%s, got %+v", refreshed.QuotaUsedBytes, tmp, accDisk)
	}
}

func TestScheduleValidationAndPrometheusMetrics(t *testing.T) {
	h, _ := setupTestServer(t)

	// 1. Invalid schedule rule returns 400 INVALID_SCHEDULE
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"scheduleEnabled":true,"scheduleRules":[{"id":"bad","enabled":true,"days":[9],"startTime":"09:00","endTime":"18:00","action":"pause","bandwidthLimitKbps":0}]}`))
	req.Host = "127.0.0.1:58384"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "INVALID_SCHEDULE") {
		t.Fatalf("expected 400 INVALID_SCHEDULE, got %d %s", rec.Code, rec.Body.String())
	}

	// 2. Valid schedule persists
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"scheduleEnabled":true,"scheduleRules":[{"id":"night","enabled":true,"days":[1,2],"startTime":"22:00","endTime":"06:00","action":"limit_bandwidth","bandwidthLimitKbps":256}]}`))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for valid schedule, got %d %s", rec.Code, rec.Body.String())
	}

	// 3. GET /metrics on loopback -> 200 OK with Prometheus metrics
	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics loopback failed: %d %s", rec.Code, rec.Body.String())
	}
	ct := rec.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	body := rec.Body.String()
	for _, metricName := range []string{
		"tuxdrive_up 1",
		"tuxdrive_uptime_seconds",
		"tuxdrive_accounts_total",
		"tuxdrive_open_conflicts_total",
		"tuxdrive_pending_delete_approvals_total",
		"tuxdrive_tracked_files_total",
		"tuxdrive_sync_cycles_total",
		"tuxdrive_last_sync_duration_seconds",
		"tuxdrive_transfer_bytes_total",
		"tuxdrive_transfer_errors_total",
		"tuxdrive_bandwidth_limit_kbps",
		"tuxdrive_schedule_paused",
	} {
		if !strings.Contains(body, metricName) {
			t.Fatalf("missing metric %q in /metrics output", metricName)
		}
	}

	// 4. Enable remote mode and verify /metrics requires auth (401 -> 200 with Bearer)
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"remoteAccessEnabled":true,"remotePassword":"MinhaSenhaForte123"}`))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable remote failed: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Host = "192.168.1.50:58384"
	req.RemoteAddr = "192.168.1.99:55555"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on remote /metrics without auth, got %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Host = "192.168.1.50:58384"
	req.RemoteAddr = "192.168.1.99:55555"
	req.Header.Set("Authorization", "Bearer MinhaSenhaForte123")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on remote /metrics with Bearer, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestExplorerSearchFoldersUploadAndDelete(t *testing.T) {
	h, _ := setupTestServer(t)

	// Connect simulator account
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/start", strings.NewReader(`{"provider":"simulator","email":"explorer@sim.local"}`))
	req.Host = "127.0.0.1:58384"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth/start failed: %d %s", rec.Code, rec.Body.String())
	}
	var startOut struct {
		Account store.Account `json:"account"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &startOut)
	accID := startOut.Account.ID

	// 1. Create folder with invalid name -> 400 INVALID_NAME
	req = httptest.NewRequest(http.MethodPost, "/api/v1/accounts/"+accID+"/folders", strings.NewReader(`{"section":"my_drive","parentId":"root","name":"../evil"}`))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid folder name, got %d %s", rec.Code, rec.Body.String())
	}

	// 2. Create valid folder -> 201 Created
	req = httptest.NewRequest(http.MethodPost, "/api/v1/accounts/"+accID+"/folders", strings.NewReader(`{"section":"my_drive","parentId":"root","name":"Projetos"}`))
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create folder failed: %d %s", rec.Code, rec.Body.String())
	}
	var folderResp struct {
		Item syncer.TreeItem `json:"item"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &folderResp)
	if folderResp.Item.Name != "Projetos" || !folderResp.Item.IsFolder || folderResp.Item.Section != "my_drive" {
		t.Fatalf("unexpected folder item: %+v", folderResp.Item)
	}

	// 3. Streaming multipart upload into the new folder -> 201 Created
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("section", "my_drive")
	_ = mw.WriteField("parentId", folderResp.Item.DriveFileID)
	fw, _ := mw.CreateFormFile("file", "notas_100%.txt")
	_, _ = fw.Write([]byte("conteudo streaming"))
	_ = mw.Close()

	req = httptest.NewRequest(http.MethodPost, "/api/v1/accounts/"+accID+"/files/upload", &body)
	req.Host = "127.0.0.1:58384"
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("file upload failed: %d %s", rec.Code, rec.Body.String())
	}
	var uploadResp struct {
		Item syncer.TreeItem `json:"item"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &uploadResp)
	if uploadResp.Item.Name != "notas_100%.txt" || uploadResp.Item.DriveFileID == "" {
		t.Fatalf("unexpected upload item: %+v", uploadResp.Item)
	}

	// 4. Global search finds uploaded file
	req = httptest.NewRequest(http.MethodGet, "/api/v1/accounts/"+accID+"/search?q=100%25&section=my_drive&limit=10", nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("search failed: %d %s", rec.Code, rec.Body.String())
	}
	var searchResp struct {
		Query     string            `json:"query"`
		Items     []syncer.TreeItem `json:"items"`
		Truncated bool              `json:"truncated"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &searchResp)
	if len(searchResp.Items) != 1 || searchResp.Items[0].DriveFileID != uploadResp.Item.DriveFileID {
		t.Fatalf("unexpected search results: %+v", searchResp)
	}

	// 5. Reject deleting "root" -> 400
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/"+accID+"/files/root", nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting root, got %d", rec.Code)
	}

	// 6. Delete uploaded file -> 200 and removed from sync_items
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/"+accID+"/files/"+uploadResp.Item.DriveFileID, nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete file failed: %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/accounts/"+accID+"/search?q=notas_100%25", nil)
	req.Host = "127.0.0.1:58384"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("search after delete failed: %d %s", rec.Code, rec.Body.String())
	}
	var afterDel struct {
		Items []syncer.TreeItem `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &afterDel)
	if len(afterDel.Items) != 0 {
		t.Fatalf("expected deleted file to be removed from sync_items, got %+v", afterDel.Items)
	}
}
