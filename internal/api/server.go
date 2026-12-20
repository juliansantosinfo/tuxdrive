package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
}

// Server exposes the TuxDrive REST + SSE API and serves the embedded/external Web UI.
type Server struct {
	Engine           *syncer.Engine
	Paths            config.Paths
	StartedAt        time.Time
	WebDir           string
	OAuthAuthURL     string
	OAuthTokenURL    string
	OAuthUserInfoURL string
	mu               sync.Mutex
	sessions         map[string]*AuthSession
	authCancel       map[string]context.CancelFunc
}

func NewServer(engine *syncer.Engine, paths config.Paths, webDir string) *Server {
	return &Server{
		Engine:     engine,
		Paths:      paths,
		StartedAt:  time.Now(),
		WebDir:     webDir,
		sessions:   make(map[string]*AuthSession),
		authCancel: make(map[string]context.CancelFunc),
	}
}

// Handler returns the root http.Handler protected by local Host/Origin checks.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/status", s.handleStatus)
	mux.HandleFunc("/api/v1/settings", s.handleSettings)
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
	mux.HandleFunc("/api/v1/simulator/inject-remote-change", s.handleSimulatorInject)
	mux.Handle("/", s.staticHandler())

	return s.localOriginGuard(mux)
}

func (s *Server) localOriginGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "" && host != "127.0.0.1" && host != "localhost" && host != "::1" {
			writeError(w, http.StatusForbidden, "FORBIDDEN_HOST", "Acesso permitido apenas via localhost/127.0.0.1.")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil {
				writeError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN", "Origin inválido.")
				return
			}
			oh := u.Hostname()
			if oh != "127.0.0.1" && oh != "localhost" && oh != "::1" {
				writeError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN", "Origin externo bloqueado por segurança.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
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
	simRunning := s.Engine.Simulator != nil && s.Engine.Simulator.Addr != ""
	simURL := ""
	if simRunning {
		simURL = "http://" + s.Engine.Simulator.Addr
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":          config.Version,
		"uptimeSeconds":    int64(time.Since(s.StartedAt).Seconds()),
		"daemonState":      s.Engine.DaemonState(),
		"simulatorRunning": simRunning,
		"simulatorUrl":     simURL,
		"oauthConfigured":  strings.TrimSpace(settings.OAuthClientID) != "" && settings.HasOAuthClientSecret,
		"summary":          sum,
	})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		st, _, err := s.Engine.Store.GetSettings()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, st)
	case http.MethodPut:
		var req struct {
			OAuthClientID          *string `json:"oauthClientId"`
			OAuthClientSecret      *string `json:"oauthClientSecret"`
			ClearOAuthClientSecret bool    `json:"clearOauthClientSecret"`
			SyncIntervalSeconds    *int    `json:"syncIntervalSeconds"`
			MaxConcurrentTransfers *int    `json:"maxConcurrentTransfers"`
			MassDeleteThreshold    *int    `json:"massDeleteThreshold"`
			DesktopNotifications   *bool   `json:"desktopNotifications"`
			BandwidthLimitKbps     *int    `json:"bandwidthLimitKbps"`
			GlobalIgnorePatterns   *string `json:"globalIgnorePatterns"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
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
		st, _, err := s.Engine.Store.GetSettings()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
			return
		}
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
	if strings.TrimSpace(settings.OAuthClientID) == "" {
		writeError(w, http.StatusBadRequest, "MISSING_CLIENT_ID", "Configure o Client ID OAuth2 do Google Cloud antes de conectar uma conta Google real.")
		return
	}
	var clientSecret string
	if secretEnc != "" {
		if b, decErr := s.Engine.Vault.Decrypt(secretEnc); decErr == nil {
			clientSecret = strings.TrimSpace(string(b))
		}
	}
	if clientSecret == "" {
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
		SessionID: sessID,
		Status:    "pending_browser",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	s.mu.Lock()
	s.sessions[sessID] = sess
	s.authCancel[sessID] = cancel
	s.mu.Unlock()

	var callbackURL string
	ll, err := auth.StartLoopback(state, func(cbCtx context.Context, code string) (string, error) {
		tok, err := auth.ExchangeCode(cbCtx, s.OAuthTokenURL, settings.OAuthClientID, clientSecret, code, callbackURL, pkce.Verifier)
		if err != nil {
			s.setSessionFailed(sessID, err.Error())
			return "", err
		}
		info, err := auth.FetchUserInfo(cbCtx, s.OAuthUserInfoURL, tok.AccessToken)
		if err != nil || info.Email == "" {
			msg := "Não foi possível obter perfil da conta Google."
			if err != nil {
				msg = err.Error()
			}
			s.setSessionFailed(sessID, msg)
			return "", errors.New(msg)
		}
		tokRaw, _ := json.Marshal(tok)
		encTok, err := s.Engine.Vault.Encrypt(tokRaw)
		if err != nil {
			s.setSessionFailed(sessID, err.Error())
			return "", err
		}

		dispName := info.Name
		if dispName == "" {
			dispName = info.Email
		}

		var created store.Account
		if existing, findErr := s.Engine.Store.GetAccountByEmail(info.Email); findErr == nil {
			if err := s.Engine.Store.UpdateAccountReconnect(existing.ID, dispName, info.Picture, req.GoogleDocsMode, encTok); err != nil {
				s.setSessionFailed(sessID, err.Error())
				return "", err
			}
			created, _ = s.Engine.Store.GetAccount(existing.ID)
			if err := s.Engine.EnsureAccountDirs(created); err != nil {
				s.setSessionFailed(sessID, err.Error())
				return "", err
			}
		} else {
			localRoot := config.ExpandPath(req.LocalRootPath)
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
				GoogleDocsMode:   req.GoogleDocsMode,
				SyncMyDrive:      true,
				SyncSharedWithMe: true,
				SyncSharedDrives: true,
				TokenCiphertext:  encTok,
			}
			if err := s.Engine.EnsureAccountDirs(acc); err != nil {
				s.setSessionFailed(sessID, err.Error())
				return "", err
			}
			if err := s.Engine.Store.CreateAccount(acc); err != nil {
				s.setSessionFailed(sessID, err.Error())
				return "", err
			}
			created, _ = s.Engine.Store.GetAccount(acc.ID)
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
		if cur, ok := s.sessions[sessID]; ok {
			cur.Status = "completed"
			cur.Account = &created
		}
		s.mu.Unlock()
		return created.Email, nil
	})
	if err != nil {
		cancel()
		writeError(w, http.StatusInternalServerError, "LOOPBACK_ERROR", err.Error())
		return
	}
	callbackURL = ll.CallbackURL

	authURL := auth.BuildAuthURL(s.OAuthAuthURL, settings.OAuthClientID, ll.CallbackURL, state, pkce.Challenge)

	if req.OpenBrowser {
		_ = desktop.OpenURL(authURL)
	}

	go func() {
		defer cancel()
		cb, err := ll.Wait(ctx)
		if err != nil {
			s.setSessionFailed(sessID, err.Error())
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

func (s *Server) setSessionFailed(sessID, errMsg string) {
	s.mu.Lock()
	if cur, ok := s.sessions[sessID]; ok {
		cur.Status = "failed"
		cur.Error = errMsg
	}
	s.mu.Unlock()
}

func (s *Server) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Método não permitido.")
		return
	}
	sessID := strings.TrimPrefix(r.URL.Path, "/api/v1/auth/sessions/")
	s.mu.Lock()
	sess, ok := s.sessions[sessID]
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "SESSION_NOT_FOUND", "Sessão OAuth não encontrada.")
		return
	}
	writeJSON(w, http.StatusOK, sess)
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

	case "approve-deletions":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
			return
		}
		var req struct {
			Action string `json:"action"`
		}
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
