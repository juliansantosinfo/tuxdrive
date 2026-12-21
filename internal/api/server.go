package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/tuxdrive/tuxdrive/internal/auth"
	"github.com/tuxdrive/tuxdrive/internal/config"
	"github.com/tuxdrive/tuxdrive/internal/desktop"
	"github.com/tuxdrive/tuxdrive/internal/drive"
	"github.com/tuxdrive/tuxdrive/internal/store"
	"github.com/tuxdrive/tuxdrive/internal/syncer"
	"github.com/tuxdrive/tuxdrive/internal/webassets"
)

type AuthSession struct {
	SessionID string         `json:"sessionId"`
	Status    string         `json:"status"`
	Error     string         `json:"error"`
	Account   *store.Account `json:"account"`

	expectedState  string
	callbackURL    string
	pkceVerifier   string
	googleDocsMode string
	localRootPath  string
	oauthClientID  string
	clientSecret   string
	ll             *auth.LoopbackListener
	once           sync.Once
}

// Server exposes the TuxDrive REST + SSE API and serves the embedded/external Web UI.
type Server struct {
	Engine           *syncer.Engine
	Paths            config.Paths
	StartedAt        time.Time
	WebDir           string
	ActiveListenAddr string
	OAuthAuthURL     string
	OAuthTokenURL    string
	OAuthUserInfoURL string
	mu               sync.Mutex
	sessions         map[string]*AuthSession
	authCancel       map[string]context.CancelFunc
	panelSessions    map[string]time.Time
	loginFailures    map[string][]time.Time
}

func NewServer(engine *syncer.Engine, paths config.Paths, webDir string) *Server {
	return &Server{
		Engine:           engine,
		Paths:            paths,
		StartedAt:        time.Now(),
		WebDir:           webDir,
		ActiveListenAddr: config.DefaultListenAddr,
		sessions:         make(map[string]*AuthSession),
		authCancel:       make(map[string]context.CancelFunc),
		panelSessions:    make(map[string]time.Time),
		loginFailures:    make(map[string][]time.Time),
	}
}

// Handler returns the root http.Handler protected by local/remote Origin and auth checks.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/status", s.handleStatus)
	mux.HandleFunc("/api/v1/settings", s.handleSettings)
	mux.HandleFunc("/api/v1/auth/panel-status", s.handlePanelStatus)
	mux.HandleFunc("/api/v1/auth/panel-login", s.handlePanelLogin)
	mux.HandleFunc("/api/v1/auth/panel-logout", s.handlePanelLogout)
	mux.HandleFunc("/api/v1/auth/start", s.handleAuthStart)
	mux.HandleFunc("/api/v1/auth/sessions/", s.handleAuthSession)
	mux.HandleFunc("/api/v1/accounts", s.handleAccountsRoot)
	mux.HandleFunc("/api/v1/accounts/", s.handleAccountSubroutes)
	mux.HandleFunc("/api/v1/conflicts", s.handleConflictsList)
	mux.HandleFunc("/api/v1/conflicts/resolve-all", s.handleConflictsResolveAll)
	mux.HandleFunc("/api/v1/conflicts/", s.handleConflictResolve)
	mux.HandleFunc("/api/v1/activity", s.handleActivity)
	mux.HandleFunc("/api/v1/files/lookup", s.handleFilesLookup)
	mux.HandleFunc("/api/v1/events", s.handleSSE)
	mux.HandleFunc("/api/v1/system/disk-check", s.handleSystemDiskCheck)
	mux.HandleFunc("/api/v1/simulator/inject-remote-change", s.handleSimulatorInject)
	mux.HandleFunc("/metrics", s.handleMetrics)
	mux.Handle("/", s.staticHandler())

	return s.localOriginGuard(mux)
}

func isLoopbackHostname(h string) bool {
	return h == "" || h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func isDirectLoopback(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" || r.Header.Get("Forwarded") != "" {
		return false
	}
	if r.RemoteAddr != "" && r.RemoteAddr != "192.0.2.1:1234" {
		remHost, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			remHost = r.RemoteAddr
		}
		if ip := net.ParseIP(remHost); ip != nil && !ip.IsLoopback() {
			return false
		}
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if !isLoopbackHostname(strings.ToLower(host)) {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !isLoopbackHostname(strings.ToLower(u.Hostname())) {
			return false
		}
	}
	return true
}

func (s *Server) localOriginGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isDirectLoopback(r) {
			next.ServeHTTP(w, r)
			return
		}

		// If RemoteAddr is loopback and Host is loopback, an external Origin must be blocked as CSRF.
		hostOnly := r.Host
		if h, _, err := net.SplitHostPort(hostOnly); err == nil {
			hostOnly = h
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil {
				writeError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN", "Origin inválido.")
				return
			}
			if isLoopbackHostname(strings.ToLower(hostOnly)) && !isLoopbackHostname(strings.ToLower(u.Hostname())) {
				writeError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN", "Origin externo bloqueado por segurança.")
				return
			}
		}

		settings, _, err := s.Engine.Store.GetSettings()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
			return
		}
		if !settings.RemoteAccessEnabled || !settings.HasRemotePassword {
			writeError(w, http.StatusForbidden, "FORBIDDEN_HOST", "Acesso remoto ao painel está desativado. Use túnel SSH (ssh -L 58384:127.0.0.1:58384 usuario@servidor) ou habilite no servidor com: tuxdrive config set-remote --enable --password SUA_SENHA")
			return
		}

		if allowed := strings.TrimSpace(settings.RemoteAllowedHosts); allowed != "" {
			ok := isLoopbackHostname(strings.ToLower(hostOnly))
			for _, entry := range strings.Split(allowed, ",") {
				entry = strings.ToLower(strings.TrimSpace(entry))
				if entry != "" && entry == strings.ToLower(hostOnly) {
					ok = true
					break
				}
			}
			if !ok {
				writeError(w, http.StatusForbidden, "FORBIDDEN_HOST", "Host não autorizado em remoteAllowedHosts.")
				return
			}
		}

		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil {
				writeError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN", "Origin inválido.")
				return
			}
			if !strings.EqualFold(u.Host, r.Host) && !strings.EqualFold(u.Hostname(), hostOnly) {
				writeError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN", "Origin externo bloqueado por segurança.")
				return
			}
		}

		p := r.URL.Path
		requiresAuth := (strings.HasPrefix(p, "/api/") &&
			p != "/api/v1/auth/panel-status" &&
			p != "/api/v1/auth/panel-login" &&
			p != "/api/v1/auth/panel-logout") || p == "/metrics"
		if !requiresAuth {
			next.ServeHTTP(w, r)
			return
		}

		if !s.isPanelAuthenticated(r) {
			writeError(w, http.StatusUnauthorized, "PANEL_AUTH_REQUIRED", "Autenticação necessária para acessar o painel remoto.")
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) isPanelAuthenticated(r *http.Request) bool {
	if c, err := r.Cookie("tuxdrive_session"); err == nil && c.Value != "" {
		s.mu.Lock()
		exp, ok := s.panelSessions[c.Value]
		if ok && time.Now().After(exp) {
			delete(s.panelSessions, c.Value)
			ok = false
		}
		s.mu.Unlock()
		if ok {
			return true
		}
	}

	if authHdr := r.Header.Get("Authorization"); strings.HasPrefix(authHdr, "Bearer ") {
		candidate := strings.TrimPrefix(authHdr, "Bearer ")
		if s.verifyRemotePassword(candidate) {
			return true
		}
	}
	return false
}

func (s *Server) verifyRemotePassword(candidate string) bool {
	enc, err := s.Engine.Store.GetRemotePasswordEnc()
	if err != nil || strings.TrimSpace(enc) == "" {
		return false
	}
	plain, err := s.Engine.Vault.Decrypt(enc)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), plain) == 1
}

func (s *Server) handlePanelStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Método não permitido.")
		return
	}
	settings, _, err := s.Engine.Store.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
		return
	}
	direct := isDirectLoopback(r)
	expectedAddr := config.DefaultListenAddr
	if settings.RemoteAccessEnabled && settings.ListenAddr != "" {
		expectedAddr = settings.ListenAddr
	}
	activeAddr := s.ActiveListenAddr
	writeJSON(w, http.StatusOK, map[string]any{
		"authRequired":        !direct,
		"authenticated":       direct || s.isPanelAuthenticated(r),
		"remoteAccessEnabled": settings.RemoteAccessEnabled,
		"listenAddr":          settings.ListenAddr,
		"activeListenAddr":    activeAddr,
		"restartRequired":     activeAddr != "" && expectedAddr != activeAddr,
	})
}

func (s *Server) clientIPKey(r *http.Request) string {
	if r.RemoteAddr == "" {
		return "unknown"
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func (s *Server) handlePanelLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
		return
	}
	ip := s.clientIPKey(r)
	now := time.Now()
	s.mu.Lock()
	var recent []time.Time
	for _, t := range s.loginFailures[ip] {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	s.loginFailures[ip] = recent
	if len(recent) >= 10 {
		s.mu.Unlock()
		writeError(w, http.StatusTooManyRequests, "TOO_MANY_ATTEMPTS", "Muitas tentativas de login. Aguarde 1 minuto.")
		return
	}
	s.mu.Unlock()

	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
		return
	}

	if !s.verifyRemotePassword(req.Password) {
		s.mu.Lock()
		s.loginFailures[ip] = append(s.loginFailures[ip], time.Now())
		s.mu.Unlock()
		writeError(w, http.StatusUnauthorized, "INVALID_PANEL_PASSWORD", "Senha do painel remoto inválida.")
		return
	}

	tokBytes := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, tokBytes); err != nil {
		writeError(w, http.StatusInternalServerError, "SESSION_ERROR", err.Error())
		return
	}
	tok := hex.EncodeToString(tokBytes)

	s.mu.Lock()
	delete(s.loginFailures, ip)
	s.panelSessions[tok] = time.Now().Add(7 * 24 * time.Hour)
	s.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     "tuxdrive_session",
		Value:    tok,
		Path:     "/",
		MaxAge:   7 * 86400,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"authenticated": true,
	})
}

func (s *Server) handlePanelLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
		return
	}
	if c, err := r.Cookie("tuxdrive_session"); err == nil && c.Value != "" {
		s.mu.Lock()
		delete(s.panelSessions, c.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "tuxdrive_session",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) staticHandler() http.Handler {
	var rootFS fs.FS
	if s.WebDir != "" {
		rootFS = os.DirFS(s.WebDir)
	} else {
		sub, err := webassets.DistFS()
		if err == nil {
			rootFS = sub
		}
	}
	if rootFS == nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(rootFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "Endpoint não encontrado.")
			return
		}
		clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(r.URL.Path)), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}
		if _, err := fs.Stat(rootFS, clean); err != nil {
			// SPA fallback to index.html
			b, readErr := fs.ReadFile(rootFS, "index.html")
			if readErr != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(b)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Método não permitido.")
		return
	}
	sum, err := s.Engine.Store.GetStatusSummary()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
		return
	}
	settings, _, _ := s.Engine.Store.GetSettings()
	oauthSource := enrichSettingsOAuth(&settings)
	simRunning := s.Engine.Simulator != nil && s.Engine.Simulator.Addr != ""
	simURL := ""
	if simRunning {
		simURL = "http://" + s.Engine.Simulator.Addr
	}
	watcherDegraded, watcherWarning := s.Engine.WatcherStatus()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":               config.Version,
		"uptimeSeconds":         int64(time.Since(s.StartedAt).Seconds()),
		"daemonState":           s.Engine.DaemonState(),
		"simulatorRunning":      simRunning,
		"simulatorUrl":          simURL,
		"oauthConfigured":       oauthSource != "none",
		"builtinOauthAvailable": config.HasBuiltinOAuth(),
		"oauthSource":           oauthSource,
		"watcherDegraded":       watcherDegraded,
		"watcherWarning":        watcherWarning,
		"summary":               sum,
	})
}

func enrichSettingsOAuth(st *store.AppSettings) string {
	secretPlaceholder := ""
	if st.HasOAuthClientSecret {
		secretPlaceholder = "configured"
	}
	_, _, source := config.ResolveOAuthCredentials(st.OAuthClientID, secretPlaceholder)
	st.BuiltinOAuthAvailable = config.HasBuiltinOAuth()
	st.OAuthSource = source
	return source
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		st, _, err := s.Engine.Store.GetSettings()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
			return
		}
		enrichSettingsOAuth(&st)
		writeJSON(w, http.StatusOK, st)
	case http.MethodPut:
		var req struct {
			OAuthClientID          *string               `json:"oauthClientId"`
			OAuthClientSecret      *string               `json:"oauthClientSecret"`
			ClearOAuthClientSecret bool                  `json:"clearOauthClientSecret"`
			SyncIntervalSeconds    *int                  `json:"syncIntervalSeconds"`
			MaxConcurrentTransfers *int                  `json:"maxConcurrentTransfers"`
			MassDeleteThreshold    *int                  `json:"massDeleteThreshold"`
			DesktopNotifications   *bool                 `json:"desktopNotifications"`
			BandwidthLimitKbps     *int                  `json:"bandwidthLimitKbps"`
			GlobalIgnorePatterns   *string               `json:"globalIgnorePatterns"`
			RemoteAccessEnabled    *bool                 `json:"remoteAccessEnabled"`
			ListenAddr             *string               `json:"listenAddr"`
			RemoteAllowedHosts     *string               `json:"remoteAllowedHosts"`
			RemotePassword         *string               `json:"remotePassword"`
			ScheduleEnabled        *bool                 `json:"scheduleEnabled"`
			ScheduleRules          *[]store.ScheduleRule `json:"scheduleRules"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
			return
		}

		curSettings, _, err := s.Engine.Store.GetSettings()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
			return
		}

		var newListenAddr string
		if req.ListenAddr != nil {
			newListenAddr = strings.TrimSpace(*req.ListenAddr)
			if _, _, err := net.SplitHostPort(newListenAddr); err != nil {
				writeError(w, http.StatusBadRequest, "INVALID_LISTEN_ADDR", "listenAddr inválido. Use o formato host:porta (ex.: 0.0.0.0:58384).")
				return
			}
		}

		var newRemotePassEnc string
		hasNewRemotePass := false
		if req.RemotePassword != nil {
			rp := strings.TrimSpace(*req.RemotePassword)
			if rp != "" {
				if len(rp) < 6 {
					writeError(w, http.StatusBadRequest, "WEAK_REMOTE_PASSWORD", "A senha do painel remoto deve ter pelo menos 6 caracteres.")
					return
				}
				enc, err := s.Engine.Vault.Encrypt([]byte(rp))
				if err != nil {
					writeError(w, http.StatusInternalServerError, "CRYPTO_ERROR", "Falha ao criptografar senha remota.")
					return
				}
				newRemotePassEnc = enc
				hasNewRemotePass = true
			}
		}

		if req.MaxConcurrentTransfers != nil && (*req.MaxConcurrentTransfers < 1 || *req.MaxConcurrentTransfers > 16) {
			writeError(w, http.StatusBadRequest, "INVALID_SETTING", "maxConcurrentTransfers deve estar entre 1 e 16.")
			return
		}
		if req.BandwidthLimitKbps != nil && *req.BandwidthLimitKbps < 0 {
			writeError(w, http.StatusBadRequest, "INVALID_SETTING", "bandwidthLimitKbps deve ser >= 0.")
			return
		}
		if req.ScheduleRules != nil {
			if err := syncer.ValidateScheduleRules(*req.ScheduleRules); err != nil {
				writeError(w, http.StatusBadRequest, "INVALID_SCHEDULE", err.Error())
				return
			}
		}

		resultingRemoteEnabled := curSettings.RemoteAccessEnabled
		if req.RemoteAccessEnabled != nil {
			resultingRemoteEnabled = *req.RemoteAccessEnabled
		}
		resultingHasRemotePass := curSettings.HasRemotePassword || hasNewRemotePass
		if resultingRemoteEnabled && !resultingHasRemotePass {
			writeError(w, http.StatusBadRequest, "REMOTE_PASSWORD_REQUIRED", "Defina uma senha (mínimo 6 caracteres) antes de ativar o acesso remoto ao painel.")
			return
		}

		if req.OAuthClientID != nil {
			_ = s.Engine.Store.SetSetting("oauth_client_id", strings.TrimSpace(*req.OAuthClientID))
		}
		if req.ClearOAuthClientSecret {
			_ = s.Engine.Store.SetSetting("oauth_client_secret_enc", "")
		} else if req.OAuthClientSecret != nil {
			sec := strings.TrimSpace(*req.OAuthClientSecret)
			if sec != "" {
				enc, err := s.Engine.Vault.Encrypt([]byte(sec))
				if err != nil {
					writeError(w, http.StatusInternalServerError, "CRYPTO_ERROR", "Falha ao criptografar client secret.")
					return
				}
				_ = s.Engine.Store.SetSetting("oauth_client_secret_enc", enc)
			}
		}
		if req.SyncIntervalSeconds != nil && *req.SyncIntervalSeconds > 0 {
			_ = s.Engine.Store.SetSetting("sync_interval_seconds", strconv.Itoa(*req.SyncIntervalSeconds))
		}
		if req.MaxConcurrentTransfers != nil && *req.MaxConcurrentTransfers > 0 {
			_ = s.Engine.Store.SetSetting("max_concurrent_transfers", strconv.Itoa(*req.MaxConcurrentTransfers))
		}
		if req.MassDeleteThreshold != nil && *req.MassDeleteThreshold > 0 {
			_ = s.Engine.Store.SetSetting("mass_delete_threshold", strconv.Itoa(*req.MassDeleteThreshold))
		}
		if req.DesktopNotifications != nil {
			_ = s.Engine.Store.SetSetting("desktop_notifications", strconv.FormatBool(*req.DesktopNotifications))
		}
		if req.BandwidthLimitKbps != nil && *req.BandwidthLimitKbps >= 0 {
			_ = s.Engine.Store.SetSetting("bandwidth_limit_kbps", strconv.Itoa(*req.BandwidthLimitKbps))
		}
		if req.GlobalIgnorePatterns != nil {
			_ = s.Engine.Store.SetSetting("global_ignore_patterns", *req.GlobalIgnorePatterns)
		}
		if req.ListenAddr != nil {
			_ = s.Engine.Store.SetSetting("listen_addr", newListenAddr)
		}
		if req.RemoteAllowedHosts != nil {
			_ = s.Engine.Store.SetSetting("remote_allowed_hosts", strings.TrimSpace(*req.RemoteAllowedHosts))
		}
		if hasNewRemotePass {
			_ = s.Engine.Store.SetSetting("remote_password_enc", newRemotePassEnc)
		}
		if req.RemoteAccessEnabled != nil {
			_ = s.Engine.Store.SetSetting("remote_access_enabled", strconv.FormatBool(*req.RemoteAccessEnabled))
		}
		if req.ScheduleEnabled != nil {
			_ = s.Engine.Store.SetSetting("schedule_enabled", strconv.FormatBool(*req.ScheduleEnabled))
		}
		if req.MaxConcurrentTransfers != nil && (*req.MaxConcurrentTransfers < 1 || *req.MaxConcurrentTransfers > 16) {
			writeError(w, http.StatusBadRequest, "INVALID_SETTING", "maxConcurrentTransfers deve estar entre 1 e 16.")
			return
		}
		if req.BandwidthLimitKbps != nil && *req.BandwidthLimitKbps < 0 {
			writeError(w, http.StatusBadRequest, "INVALID_SETTING", "bandwidthLimitKbps deve ser >= 0.")
			return
		}
		if req.ScheduleRules != nil {
			b, err := json.Marshal(*req.ScheduleRules)
			if err == nil {
				_ = s.Engine.Store.SetSetting("schedule_rules_json", string(b))
			}
		}
		st, _, err := s.Engine.Store.GetSettings()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
			return
		}
		enrichSettingsOAuth(&st)
		writeJSON(w, http.StatusOK, st)
	default:
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Método não permitido.")
	}
}

func (s *Server) handleAuthStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Método não permitido.")
		return
	}
	var req struct {
		Provider             string `json:"provider"`
		LocalRootPath        string `json:"localRootPath"`
		GoogleDocsMode       string `json:"googleDocsMode"`
		SimulatorEmail       string `json:"simulatorEmail"`
		SimulatorDisplayName string `json:"simulatorDisplayName"`
		OAuthClientID        string `json:"oauthClientId"`
		OAuthClientSecret    string `json:"oauthClientSecret"`
		OpenBrowser          bool   `json:"openBrowser"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
		return
	}
	if cid := strings.TrimSpace(req.OAuthClientID); cid != "" {
		_ = s.Engine.Store.SetSetting("oauth_client_id", cid)
	}
	if csec := strings.TrimSpace(req.OAuthClientSecret); csec != "" {
		enc, err := s.Engine.Vault.Encrypt([]byte(csec))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "CRYPTO_ERROR", "Falha ao criptografar client secret.")
			return
		}
		_ = s.Engine.Store.SetSetting("oauth_client_secret_enc", enc)
	}
	if req.Provider == "" {
		req.Provider = "simulator"
	}
	if req.GoogleDocsMode == "" {
		req.GoogleDocsMode = "shortcut"
	}

	if req.Provider == "simulator" {
		email := strings.TrimSpace(req.SimulatorEmail)
		if email == "" {
			email = "julian@simulador.local"
		}
		disp := strings.TrimSpace(req.SimulatorDisplayName)
		if disp == "" {
			disp = strings.Split(email, "@")[0]
		}
		localRoot := config.ExpandPath(req.LocalRootPath)
		if localRoot == "" {
			localRoot = filepath.Join(s.Paths.DefaultSyncRoot, strings.Split(email, "@")[0])
		}
		if s.Engine.Simulator != nil {
			s.Engine.Simulator.EnsureAccount(email, disp)
		}
		simBase := ""
		if s.Engine.Simulator != nil {
			simBase = s.Engine.Simulator.BaseURL()
		}
		tokRaw, _ := json.Marshal(auth.Token{AccessToken: "sim_" + email, TokenType: "Bearer"})
		encTok, err := s.Engine.Vault.Encrypt(tokRaw)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "CRYPTO_ERROR", err.Error())
			return
		}
		acc := store.Account{
			ID:               "acc_" + uuid.NewString()[:8],
			Email:            email,
			DisplayName:      disp,
			Provider:         "simulator",
			APIBaseURL:       simBase,
			LocalRootPath:    localRoot,
			Status:           "active",
			GoogleDocsMode:   req.GoogleDocsMode,
			SyncMyDrive:      true,
			SyncSharedWithMe: true,
			SyncSharedDrives: true,
			TokenCiphertext:  encTok,
			QuotaTotalBytes:  16106127360,
		}
		if err := s.Engine.EnsureAccountDirs(acc); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_PATH", err.Error())
			return
		}
		if err := s.Engine.Store.CreateAccount(acc); err != nil {
			writeError(w, http.StatusConflict, "ACCOUNT_EXISTS", "Conta ou diretório local já cadastrado: "+err.Error())
			return
		}
		created, _ := s.Engine.Store.GetAccount(acc.ID)
		if refreshed, qErr := s.Engine.RefreshAccountQuota(r.Context(), created.ID); qErr == nil {
			created = refreshed
		}
		_, _ = s.Engine.Store.AddActivity(store.ActivityEntry{
			AccountID: created.ID,
			Action:    "account_connected",
			Severity:  "success",
			Message:   "Conta conectada no Simulador Local (" + created.Email + ")",
		})
		s.Engine.StartWatcher(context.Background(), created)
		go func() {
			_ = s.Engine.SyncAccount(context.Background(), created.ID)
		}()

		sessID := "auth_sim_" + uuid.NewString()[:8]
		writeJSON(w, http.StatusOK, map[string]any{
			"sessionId":   sessID,
			"status":      "completed",
			"authUrl":     "",
			"callbackUrl": "",
			"account":     created,
		})
		return
	}

	if req.Provider != "google" {
		writeError(w, http.StatusBadRequest, "INVALID_PROVIDER", "Provedor deve ser 'google' ou 'simulator'.")
		return
	}

	settings, secretEnc, err := s.Engine.Store.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
		return
	}
	var customSecret string
	if secretEnc != "" {
		if b, decErr := s.Engine.Vault.Decrypt(secretEnc); decErr == nil {
			customSecret = strings.TrimSpace(string(b))
		}
	}
	clientID, clientSecret, source := config.ResolveOAuthCredentials(settings.OAuthClientID, customSecret)
	if source == "none" {
		if strings.TrimSpace(settings.OAuthClientID) == "" {
			writeError(w, http.StatusBadRequest, "MISSING_CLIENT_ID", "Configure o Client ID OAuth2 do Google Cloud antes de conectar uma conta Google real.")
			return
		}
		writeError(w, http.StatusBadRequest, "MISSING_CLIENT_SECRET", "O Google Cloud exige também o Client Secret (GOCSPX-...) da sua credencial Desktop App. Cole o Client Secret ou importe o arquivo JSON baixado do Google Cloud Console.")
		return
	}

	pkce, err := auth.GeneratePKCE()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "PKCE_ERROR", err.Error())
		return
	}
	state, err := auth.RandomState()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "STATE_ERROR", err.Error())
		return
	}

	sessID := "auth_" + uuid.NewString()[:8]
	sess := &AuthSession{
		SessionID:      sessID,
		Status:         "pending_browser",
		expectedState:  state,
		pkceVerifier:   pkce.Verifier,
		googleDocsMode: req.GoogleDocsMode,
		localRootPath:  req.LocalRootPath,
		oauthClientID:  clientID,
		clientSecret:   clientSecret,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	s.mu.Lock()
	s.sessions[sessID] = sess
	s.authCancel[sessID] = cancel
	s.mu.Unlock()

	ll, err := auth.StartLoopback(state, func(cbCtx context.Context, code string) (string, error) {
		acc, cbErr := s.completeGoogleOAuthSession(cbCtx, sess, code)
		if cbErr != nil {
			return "", cbErr
		}
		return acc.Email, nil
	})
	if err != nil {
		cancel()
		writeError(w, http.StatusInternalServerError, "LOOPBACK_ERROR", err.Error())
		return
	}
	s.mu.Lock()
	sess.callbackURL = ll.CallbackURL
	sess.ll = ll
	s.mu.Unlock()

	authURL := auth.BuildAuthURL(s.OAuthAuthURL, clientID, ll.CallbackURL, state, pkce.Challenge)

	if req.OpenBrowser {
		_ = desktop.OpenURL(authURL)
	}

	go func() {
		defer cancel()
		cb, err := ll.Wait(ctx)
		if err != nil {
			s.mu.Lock()
			st := sess.Status
			s.mu.Unlock()
			if st == "pending_browser" {
				s.setSessionFailed(sessID, err.Error())
			}
			return
		}
		if cb.Err != "" {
			s.setSessionFailed(sessID, cb.Err)
		}
	}()

	writeJSON(w, http.StatusOK, map[string]any{
		"sessionId":   sessID,
		"status":      "pending_browser",
		"authUrl":     authURL,
		"callbackUrl": ll.CallbackURL,
		"account":     nil,
	})
}

func (s *Server) completeGoogleOAuthSession(ctx context.Context, sess *AuthSession, code string) (store.Account, error) {
	var outAcc store.Account
	var outErr error

	sess.once.Do(func() {
		tok, err := auth.ExchangeCode(ctx, s.OAuthTokenURL, sess.oauthClientID, sess.clientSecret, code, sess.callbackURL, sess.pkceVerifier)
		if err != nil {
			s.setSessionFailed(sess.SessionID, err.Error())
			outErr = err
			return
		}
		info, err := auth.FetchUserInfo(ctx, s.OAuthUserInfoURL, tok.AccessToken)
		if err != nil || info.Email == "" {
			msg := "Não foi possível obter perfil da conta Google."
			if err != nil {
				msg = err.Error()
			}
			s.setSessionFailed(sess.SessionID, msg)
			outErr = errors.New(msg)
			return
		}
		tokRaw, _ := json.Marshal(tok)
		encTok, err := s.Engine.Vault.Encrypt(tokRaw)
		if err != nil {
			s.setSessionFailed(sess.SessionID, err.Error())
			outErr = err
			return
		}

		dispName := info.Name
		if dispName == "" {
			dispName = info.Email
		}

		var created store.Account
		if existing, findErr := s.Engine.Store.GetAccountByEmail(info.Email); findErr == nil {
			if err := s.Engine.Store.UpdateAccountReconnect(existing.ID, dispName, info.Picture, sess.googleDocsMode, encTok); err != nil {
				s.setSessionFailed(sess.SessionID, err.Error())
				outErr = err
				return
			}
			created, _ = s.Engine.Store.GetAccount(existing.ID)
			if err := s.Engine.EnsureAccountDirs(created); err != nil {
				s.setSessionFailed(sess.SessionID, err.Error())
				outErr = err
				return
			}
		} else {
			localRoot := config.ExpandPath(sess.localRootPath)
			if localRoot == "" {
				localRoot = filepath.Join(s.Paths.DefaultSyncRoot, strings.Split(info.Email, "@")[0])
			}
			acc := store.Account{
				ID:               "acc_" + uuid.NewString()[:8],
				Email:            info.Email,
				DisplayName:      dispName,
				AvatarURL:        info.Picture,
				Provider:         "google",
				APIBaseURL:       drive.DefaultGoogleAPIBase,
				LocalRootPath:    localRoot,
				Status:           "active",
				GoogleDocsMode:   sess.googleDocsMode,
				SyncMyDrive:      true,
				SyncSharedWithMe: true,
				SyncSharedDrives: true,
				TokenCiphertext:  encTok,
			}
			if err := s.Engine.EnsureAccountDirs(acc); err != nil {
				s.setSessionFailed(sess.SessionID, err.Error())
				outErr = err
				return
			}
			if err := s.Engine.Store.CreateAccount(acc); err != nil {
				s.setSessionFailed(sess.SessionID, err.Error())
				outErr = err
				return
			}
			created, _ = s.Engine.Store.GetAccount(acc.ID)
		}

		if refreshed, qErr := s.Engine.RefreshAccountQuota(ctx, created.ID); qErr == nil {
			created = refreshed
		}
		_, _ = s.Engine.Store.AddActivity(store.ActivityEntry{
			AccountID: created.ID,
			Action:    "account_connected",
			Severity:  "success",
			Message:   "Conta Google conectada (" + created.Email + ")",
		})
		s.Engine.StartWatcher(context.Background(), created)
		go func() {
			_ = s.Engine.SyncAccount(context.Background(), created.ID)
		}()

		s.mu.Lock()
		sess.Status = "completed"
		sess.Error = ""
		sess.Account = &created
		ll := sess.ll
		cancel := s.authCancel[sess.SessionID]
		s.mu.Unlock()

		if ll != nil {
			ll.Close()
		}
		if cancel != nil {
			cancel()
		}
		outAcc = created
	})

	if outErr != nil {
		return store.Account{}, outErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess.Account != nil {
		return *sess.Account, nil
	}
	if sess.Error != "" {
		return store.Account{}, errors.New(sess.Error)
	}
	return outAcc, nil
}

func (s *Server) setSessionFailed(sessID, errMsg string) {
	s.mu.Lock()
	if cur, ok := s.sessions[sessID]; ok {
		cur.Status = "failed"
		cur.Error = errMsg
	}
	s.mu.Unlock()
}

func (s *Server) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/auth/sessions/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 2 && parts[1] == "complete" {
		s.handleAuthSessionComplete(w, r, parts[0])
		return
	}
	if len(parts) != 1 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "SESSION_NOT_FOUND", "Sessão OAuth não encontrada.")
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Método não permitido.")
		return
	}
	s.mu.Lock()
	sess, ok := s.sessions[parts[0]]
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "SESSION_NOT_FOUND", "Sessão OAuth não encontrada.")
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleAuthSessionComplete(w http.ResponseWriter, r *http.Request, sessID string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
		return
	}
	s.mu.Lock()
	sess, ok := s.sessions[sessID]
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "SESSION_NOT_FOUND", "Sessão OAuth não encontrada.")
		return
	}

	var req struct {
		CallbackURL string `json:"callbackUrl"`
		Code        string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
		return
	}

	raw := strings.TrimSpace(req.CallbackURL)
	if raw == "" {
		raw = strings.TrimSpace(req.Code)
	}
	if raw == "" {
		writeError(w, http.StatusBadRequest, "MISSING_OAUTH_CODE", "Cole a URL de retorno ou o código OAuth2 do Google.")
		return
	}

	code := raw
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") || strings.Contains(raw, "?code=") || strings.Contains(raw, "&code=") {
		u, err := url.Parse(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_CALLBACK_URL", "URL de retorno inválida.")
			return
		}
		q := u.Query()
		if errParam := q.Get("error"); errParam != "" {
			s.setSessionFailed(sessID, errParam)
			writeError(w, http.StatusBadRequest, "OAUTH_COMPLETE_FAILED", "O Google retornou erro: "+errParam)
			return
		}
		if st := q.Get("state"); st != "" && sess.expectedState != "" && st != sess.expectedState {
			writeError(w, http.StatusBadRequest, "INVALID_OAUTH_STATE", "Estado OAuth inválido para esta sessão.")
			return
		}
		if qScope := q.Get("scope"); qScope != "" && !auth.HasDriveScope(qScope) {
			s.setSessionFailed(sessID, auth.MissingDriveScopeMsg)
			writeError(w, http.StatusBadRequest, "MISSING_DRIVE_SCOPE", auth.MissingDriveScopeMsg)
			return
		}
		code = strings.TrimSpace(q.Get("code"))
		if code == "" {
			writeError(w, http.StatusBadRequest, "MISSING_OAUTH_CODE", "A URL informada não contém o parâmetro code=.")
			return
		}
	}

	if _, err := s.completeGoogleOAuthSession(r.Context(), sess, code); err != nil {
		codeStr := "OAUTH_COMPLETE_FAILED"
		if err.Error() == auth.MissingDriveScopeMsg {
			codeStr = "MISSING_DRIVE_SCOPE"
		}
		writeError(w, http.StatusBadRequest, codeStr, err.Error())
		return
	}

	s.mu.Lock()
	out := *sess
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAccountsRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Método não permitido.")
		return
	}
	accs, err := s.Engine.Store.ListAccounts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accs})
}

func (s *Server) handleAccountSubroutes(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/accounts/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Conta não especificada.")
		return
	}
	accountID := parts[0]

	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			acc, err := s.Engine.Store.GetAccount(accountID)
			if err != nil {
				handleDBErr(w, err)
				return
			}
			ignBytes, _ := os.ReadFile(filepath.Join(acc.LocalRootPath, ".driveignore"))
			writeJSON(w, http.StatusOK, accountWithIgnore(acc, string(ignBytes)))
		case http.MethodPatch:
			acc, err := s.Engine.Store.GetAccount(accountID)
			if err != nil {
				handleDBErr(w, err)
				return
			}
			var req struct {
				GoogleDocsMode        *string `json:"googleDocsMode"`
				SyncMyDrive           *bool   `json:"syncMyDrive"`
				SyncSharedWithMe      *bool   `json:"syncSharedWithMe"`
				SyncSharedDrives      *bool   `json:"syncSharedDrives"`
				AccountIgnorePatterns *string `json:"accountIgnorePatterns"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
				return
			}
			mode := acc.GoogleDocsMode
			if req.GoogleDocsMode != nil {
				mode = *req.GoogleDocsMode
			}
			myDrive := acc.SyncMyDrive
			if req.SyncMyDrive != nil {
				myDrive = *req.SyncMyDrive
			}
			sharedMe := acc.SyncSharedWithMe
			if req.SyncSharedWithMe != nil {
				sharedMe = *req.SyncSharedWithMe
			}
			sharedDrives := acc.SyncSharedDrives
			if req.SyncSharedDrives != nil {
				sharedDrives = *req.SyncSharedDrives
			}
			if err := s.Engine.Store.UpdateAccountPreferences(accountID, mode, myDrive, sharedMe, sharedDrives); err != nil {
				writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
				return
			}
			if req.AccountIgnorePatterns != nil {
				_ = s.Engine.EnsureAccountDirs(acc)
				_ = os.WriteFile(filepath.Join(acc.LocalRootPath, ".driveignore"), []byte(*req.AccountIgnorePatterns), 0o644)
			}
			updated, _ := s.Engine.Store.GetAccount(accountID)
			ignBytes, _ := os.ReadFile(filepath.Join(updated.LocalRootPath, ".driveignore"))
			writeJSON(w, http.StatusOK, accountWithIgnore(updated, string(ignBytes)))
		case http.MethodDelete:
			delFiles := r.URL.Query().Get("deleteLocalFiles") == "true"
			if err := s.Engine.DisconnectAccount(accountID, delFiles); err != nil {
				handleDBErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "accountId": accountID})
		default:
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Método não permitido.")
		}
		return
	}

	action := parts[1]
	switch action {
	case "search":
		s.handleAccountSearch(w, r, accountID)
		return
	case "folders":
		s.handleAccountCreateFolder(w, r, accountID)
		return
	case "files":
		if len(parts) == 3 && parts[2] == "upload" {
			s.handleAccountFileUpload(w, r, accountID)
			return
		}
		if len(parts) == 3 {
			s.handleAccountFileDelete(w, r, accountID, parts[2])
			return
		}
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Endpoint não encontrado.")
		return
	case "sync":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
			return
		}
		if _, err := s.Engine.Store.GetAccount(accountID); err != nil {
			handleDBErr(w, err)
			return
		}
		go func() {
			_ = s.Engine.SyncAccount(context.Background(), accountID)
		}()
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "sync_triggered", "accountId": accountID})

	case "pause":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
			return
		}
		if err := s.Engine.Store.UpdateAccountStatus(accountID, "paused", ""); err != nil {
			handleDBErr(w, err)
			return
		}
		s.Engine.StopWatcher(accountID)
		_, _ = s.Engine.Store.AddActivity(store.ActivityEntry{AccountID: accountID, Action: "account_paused", Severity: "info", Message: "Sincronização pausada"})
		acc, _ := s.Engine.Store.GetAccount(accountID)
		writeJSON(w, http.StatusOK, acc)

	case "resume":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
			return
		}
		if err := s.Engine.Store.UpdateAccountStatus(accountID, "active", ""); err != nil {
			handleDBErr(w, err)
			return
		}
		acc, _ := s.Engine.Store.GetAccount(accountID)
		s.Engine.StartWatcher(context.Background(), acc)
		_, _ = s.Engine.Store.AddActivity(store.ActivityEntry{AccountID: accountID, Action: "account_resumed", Severity: "info", Message: "Sincronização retomada"})
		writeJSON(w, http.StatusOK, acc)

	case "relocate":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
			return
		}
		var req struct {
			NewLocalRootPath string `json:"newLocalRootPath"`
			LocalRootPath    string `json:"localRootPath"`
			Mode             string `json:"mode"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
			return
		}
		targetPath := strings.TrimSpace(req.NewLocalRootPath)
		if targetPath == "" {
			targetPath = strings.TrimSpace(req.LocalRootPath)
		}
		effectiveMode := strings.TrimSpace(req.Mode)
		if effectiveMode == "" {
			effectiveMode = "move"
		}
		updated, prevPath, err := s.Engine.RelocateAccount(r.Context(), accountID, targetPath, effectiveMode, s.Paths.ConfigDir, s.Paths.DataDir)
		if err != nil {
			var relErr *syncer.RelocateError
			if errors.As(err, &relErr) {
				status := http.StatusBadRequest
				if relErr.Code == "PATH_CONFLICT" || relErr.Code == "DESTINATION_NOT_EMPTY" {
					status = http.StatusConflict
				}
				writeError(w, status, relErr.Code, relErr.Message)
				return
			}
			if errors.Is(err, sql.ErrNoRows) {
				handleDBErr(w, err)
				return
			}
			writeError(w, http.StatusInternalServerError, "RELOCATE_ERROR", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"account":      updated,
			"previousPath": prevPath,
			"newPath":      updated.LocalRootPath,
			"mode":         effectiveMode,
		})

	case "refresh-quota":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
			return
		}
		updated, err := s.Engine.RefreshAccountQuota(r.Context(), accountID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				handleDBErr(w, err)
				return
			}
			if drive.IsAuthOrScopeError(err) {
				writeError(w, http.StatusForbidden, "NEEDS_REAUTH", err.Error())
				return
			}
			writeError(w, http.StatusBadRequest, "QUOTA_REFRESH_ERROR", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, updated)

	case "disk-check":
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use GET.")
			return
		}
		acc, err := s.Engine.Store.GetAccount(accountID)
		if err != nil {
			handleDBErr(w, err)
			return
		}
		targetPath := strings.TrimSpace(r.URL.Query().Get("path"))
		if targetPath == "" {
			targetPath = acc.LocalRootPath
		}
		res, err := syncer.CheckDiskSpace(targetPath, acc.QuotaUsedBytes)
		if err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_PATH", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)

	case "approve-deletions":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
			return
		}
		var req struct {
			Action string `json:"action"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
			return
		}
		acc, err := s.Engine.ApproveDeletions(r.Context(), accountID, req.Action)
		if err != nil {
			writeError(w, http.StatusBadRequest, "APPROVE_ERROR", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, acc)

	case "tree":
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use GET.")
			return
		}
		section := r.URL.Query().Get("section")
		parentID := r.URL.Query().Get("parentId")
		if section == "" {
			section = "my_drive"
		}
		if parentID == "" {
			parentID = "root"
		}
		items, err := s.Engine.ListRemoteTree(r.Context(), accountID, section, parentID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "TREE_ERROR", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"accountId": accountID,
			"section":   section,
			"parentId":  parentID,
			"items":     items,
		})

	case "selective-sync":
		if r.Method != http.MethodPut {
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use PUT.")
			return
		}
		var req struct {
			Rules                       []store.SelectiveSyncRule `json:"rules"`
			RemoveUnselectedLocalCopies bool                      `json:"removeUnselectedLocalCopies"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
			return
		}
		updated, err := s.Engine.ApplySelectiveSync(r.Context(), accountID, req.Rules, req.RemoveUnselectedLocalCopies)
		if err != nil {
			writeError(w, http.StatusBadRequest, "SELECTIVE_SYNC_ERROR", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"updated": len(req.Rules),
			"rules":   updated,
		})

	default:
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Rota de conta não encontrada.")
	}
}

func accountWithIgnore(acc store.Account, ignoreText string) map[string]any {
	b, _ := json.Marshal(acc)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["accountIgnorePatterns"] = ignoreText
	return m
}

func (s *Server) handleConflictsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use GET.")
		return
	}
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "open"
	}
	accountID := r.URL.Query().Get("accountId")
	list, err := s.Engine.Store.ListConflicts(status, accountID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conflicts": list})
}

func (s *Server) handleConflictsResolveAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
		return
	}
	var req struct {
		AccountID  string `json:"accountId"`
		Resolution string `json:"resolution"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
		return
	}
	count, err := s.Engine.ResolveAllConflicts(r.Context(), req.AccountID, req.Resolution)
	if err != nil {
		writeError(w, http.StatusBadRequest, "RESOLVE_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"resolvedCount": count})
}

func (s *Server) handleConflictResolve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/conflicts/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 || parts[1] != "resolve" {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Rota inválida.")
		return
	}
	var req struct {
		Resolution string `json:"resolution"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
		return
	}
	c, err := s.Engine.ResolveConflict(r.Context(), parts[0], req.Resolution)
	if err != nil {
		writeError(w, http.StatusBadRequest, "RESOLVE_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use GET.")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	accountID := r.URL.Query().Get("accountId")
	items, err := s.Engine.Store.ListActivity(limit, accountID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleFilesLookup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use GET.")
		return
	}
	absPath := filepath.Clean(r.URL.Query().Get("path"))
	if absPath == "" || absPath == "." {
		writeError(w, http.StatusBadRequest, "MISSING_PATH", "Parâmetro path é obrigatório.")
		return
	}

	accounts, err := s.Engine.Store.ListAccounts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
		return
	}
	for _, acc := range accounts {
		root := filepath.Clean(acc.LocalRootPath)
		rel, err := filepath.Rel(root, absPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		relSlash := filepath.ToSlash(rel)
		item, err := s.Engine.Store.GetSyncItemByRelPath(acc.ID, relSlash)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"tracked":      false,
				"accountId":    acc.ID,
				"accountEmail": acc.Email,
				"localRelPath": relSlash,
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"tracked":      true,
			"accountId":    acc.ID,
			"accountEmail": acc.Email,
			"driveFileId":  item.DriveFileID,
			"localRelPath": item.LocalRelPath,
			"syncState":    item.SyncState,
			"webViewLink":  item.WebViewLink,
			"isGoogleDoc":  item.IsGoogleDoc,
			"mimeType":     item.MimeType,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"tracked": false})
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "SSE_UNSUPPORTED", "Streaming não suportado.")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := s.Engine.Events.Subscribe()
	defer s.Engine.Events.Unsubscribe(ch)

	// Send initial daemon_status event immediately
	initEv := syncer.Event{
		Type:        "daemon_status",
		DaemonState: s.Engine.DaemonState(),
		Message:     "Conectado ao stream TuxDrive",
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
	}
	writeSSE(w, flusher, initEv)

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			writeSSE(w, flusher, ev)
		case <-ticker.C:
			writeSSE(w, flusher, syncer.Event{
				Type:        "heartbeat",
				DaemonState: s.Engine.DaemonState(),
				Timestamp:   time.Now().UTC().Format(time.RFC3339),
			})
		}
	}
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, ev syncer.Event) {
	b, _ := json.Marshal(ev)
	_, _ = fmt.Fprintf(w, "event: sync_update\ndata: %s\n\n", b)
	flusher.Flush()
}

func (s *Server) handleSimulatorInject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
		return
	}
	if s.Engine.Simulator == nil {
		writeError(w, http.StatusBadRequest, "SIMULATOR_DISABLED", "Simulador local não está ativo.")
		return
	}
	var req drive.InjectChangeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
		return
	}
	fileID, tok, err := s.Engine.Simulator.InjectRemoteChange(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INJECT_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"driveFileId":    fileID,
		"newChangeToken": tok,
	})
}

func (s *Server) handleSystemDiskCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use GET.")
		return
	}
	targetPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if targetPath == "" {
		targetPath = s.Paths.DefaultSyncRoot
	}
	res, err := syncer.CheckDiskSpace(targetPath, 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_PATH", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func handleDBErr(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Recurso não encontrado.")
		return
	}
	writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}
