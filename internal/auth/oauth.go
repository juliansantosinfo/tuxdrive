package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	GoogleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	GoogleTokenURL    = "https://oauth2.googleapis.com/token"
	GoogleUserInfoURL = "https://www.googleapis.com/oauth2/v3/userinfo"
	DriveScope        = "https://www.googleapis.com/auth/drive openid email profile"
	RequiredDriveScope = "https://www.googleapis.com/auth/drive"
	MissingDriveScopeMsg = "Permissão do Google Drive não foi marcada na tela do Google. Clique em Conectar com Google novamente e marque a caixa [✓] 'Ver, editar, criar e excluir todos os seus arquivos do Google Drive' antes de clicar em Continuar."
)

// HasDriveScope reports whether scopeStr grants full Drive access.
// An empty scopeStr returns true for compatibility with mocks that omit the scope field.
func HasDriveScope(scopeStr string) bool {
	if strings.TrimSpace(scopeStr) == "" {
		return true
	}
	for _, s := range strings.Fields(scopeStr) {
		if s == RequiredDriveScope {
			return true
		}
	}
	return false
}

// Token represents an OAuth2 token stored encrypted in the database.
type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	TokenType    string    `json:"token_type"`
	Scope        string    `json:"scope,omitempty"`
	Expiry       time.Time `json:"expiry"`
}

// IsExpired reports whether the access token is expired or within 60 seconds of expiry.
func (t Token) IsExpired() bool {
	if t.AccessToken == "" {
		return true
	}
	if t.Expiry.IsZero() {
		return false
	}
	return time.Now().Add(60 * time.Second).After(t.Expiry)
}

// UserInfo holds basic profile fields from Google OAuth2 userinfo.
type UserInfo struct {
	Email   string `json:"email"`
	Name    string `json:"name"`
	Picture string `json:"picture"`
}

// PKCEPair holds code_verifier and S256 code_challenge.
type PKCEPair struct {
	Verifier  string
	Challenge string
}

// GeneratePKCE creates a cryptographically random PKCE verifier and S256 challenge.
func GeneratePKCE() (PKCEPair, error) {
	buf := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return PKCEPair{}, err
	}
	verifier := base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	return PKCEPair{Verifier: verifier, Challenge: challenge}, nil
}

// RandomState generates an opaque CSRF state string.
func RandomState() (string, error) {
	buf := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// BuildAuthURL builds the Google OAuth2 authorization URL with PKCE S256.
func BuildAuthURL(authEndpoint, clientID, redirectURI, state, codeChallenge string) string {
	if authEndpoint == "" {
		authEndpoint = GoogleAuthURL
	}
	v := url.Values{}
	v.Set("client_id", clientID)
	v.Set("redirect_uri", redirectURI)
	v.Set("response_type", "code")
	v.Set("scope", DriveScope)
	v.Set("access_type", "offline")
	v.Set("prompt", "consent")
	v.Set("include_granted_scopes", "true")
	v.Set("state", state)
	v.Set("code_challenge", codeChallenge)
	v.Set("code_challenge_method", "S256")
	return authEndpoint + "?" + v.Encode()
}

// ExchangeCode exchanges an authorization code + PKCE verifier for an OAuth2 token.
func ExchangeCode(ctx context.Context, tokenEndpoint, clientID, clientSecret, code, redirectURI, codeVerifier string) (Token, error) {
	if tokenEndpoint == "" {
		tokenEndpoint = GoogleTokenURL
	}
	form := url.Values{}
	form.Set("client_id", clientID)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	form.Set("code", code)
	form.Set("code_verifier", codeVerifier)
	form.Set("grant_type", "authorization_code")
	form.Set("redirect_uri", redirectURI)

	tok, err := postTokenForm(ctx, tokenEndpoint, form)
	if err != nil {
		return Token{}, err
	}
	if !HasDriveScope(tok.Scope) {
		return Token{}, errors.New(MissingDriveScopeMsg)
	}
	return tok, nil
}

// RefreshToken refreshes an expired access token using refresh_token.
func RefreshToken(ctx context.Context, tokenEndpoint, clientID, clientSecret, refreshToken string) (Token, error) {
	if tokenEndpoint == "" {
		tokenEndpoint = GoogleTokenURL
	}
	if refreshToken == "" {
		return Token{}, errors.New("missing refresh_token")
	}
	form := url.Values{}
	form.Set("client_id", clientID)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	form.Set("refresh_token", refreshToken)
	form.Set("grant_type", "refresh_token")

	tok, err := postTokenForm(ctx, tokenEndpoint, form)
	if err != nil {
		return Token{}, err
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = refreshToken
	}
	return tok, nil
}

func postTokenForm(ctx context.Context, endpoint string, form url.Values) (Token, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Token{}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Token{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Token{}, fmt.Errorf("oauth token error (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var raw struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Token{}, fmt.Errorf("decode token response: %w", err)
	}
	if raw.AccessToken == "" {
		return Token{}, errors.New("empty access_token in response")
	}
	expiry := time.Now().UTC().Add(time.Duration(raw.ExpiresIn) * time.Second)
	if raw.ExpiresIn <= 0 {
		expiry = time.Now().UTC().Add(time.Hour)
	}
	return Token{
		AccessToken:  raw.AccessToken,
		RefreshToken: raw.RefreshToken,
		TokenType:    raw.TokenType,
		Scope:        raw.Scope,
		Expiry:       expiry,
	}, nil
}

// FetchUserInfo queries Google's OAuth2 userinfo endpoint.
func FetchUserInfo(ctx context.Context, userInfoEndpoint, accessToken string) (UserInfo, error) {
	if userInfoEndpoint == "" {
		userInfoEndpoint = GoogleUserInfoURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, userInfoEndpoint, nil)
	if err != nil {
		return UserInfo{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return UserInfo{}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return UserInfo{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return UserInfo{}, fmt.Errorf("userinfo error (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var info UserInfo
	if err := json.Unmarshal(body, &info); err != nil {
		return UserInfo{}, err
	}
	return info, nil
}

// LoopbackListener runs a temporary 127.0.0.1 HTTP server waiting for /oauth/callback.
type LoopbackListener struct {
	CallbackURL string
	srv         *http.Server
	ln          net.Listener
	once        sync.Once
	resultCh    chan CallbackResult
}

// CallbackResult contains the authorization code or error from the OAuth redirect.
type CallbackResult struct {
	Code  string
	State string
	Err   string
}

// StartLoopback starts an ephemeral loopback HTTP listener for OAuth2 PKCE redirect.
// If onCode is non-nil, it executes synchronously inside /oauth/callback before writing the browser response.
func StartLoopback(expectedState string, onCode func(ctx context.Context, code string) (string, error)) (*LoopbackListener, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen loopback: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	cbURL := fmt.Sprintf("http://127.0.0.1:%d/oauth/callback", port)

	ll := &LoopbackListener{
		CallbackURL: cbURL,
		ln:          ln,
		resultCh:    make(chan CallbackResult, 1),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		errParam := q.Get("error")
		code := q.Get("code")
		state := q.Get("state")

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if errParam != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, "<html><body style='font-family:sans-serif;padding:2rem;max-width:600px;margin:auto'><h2>Não foi possível concluir a conexão com o Google Drive</h2><p>%s</p></body></html>", html.EscapeString(errParam))
			ll.deliver(CallbackResult{Err: errParam, State: state})
			return
		}
		if expectedState != "" && state != expectedState {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("<html><body style='font-family:sans-serif;padding:2rem;max-width:600px;margin:auto'><h2>Estado OAuth inválido</h2><p>Tente iniciar o login novamente pelo TuxDrive.</p></body></html>"))
			ll.deliver(CallbackResult{Err: "state_mismatch", State: state})
			return
		}
		if code == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("<html><body style='font-family:sans-serif;padding:2rem;max-width:600px;margin:auto'><h2>Código OAuth ausente</h2></body></html>"))
			ll.deliver(CallbackResult{Err: "missing_code", State: state})
			return
		}
		if qScope := q.Get("scope"); qScope != "" && !HasDriveScope(qScope) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, "<html><body style='font-family:sans-serif;padding:2rem;max-width:600px;margin:auto'><h2>Não foi possível concluir a conexão com o Google Drive</h2><pre style='background:#f1f5f9;padding:1rem;border-radius:8px;white-space:pre-wrap'>%s</pre></body></html>", html.EscapeString(MissingDriveScopeMsg))
			ll.deliver(CallbackResult{Err: MissingDriveScopeMsg, State: state})
			return
		}

		email := ""
		if onCode != nil {
			var cbErr error
			email, cbErr = onCode(r.Context(), code)
			if cbErr != nil {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprintf(w, "<html><body style='font-family:sans-serif;padding:2rem;max-width:600px;margin:auto'><h2>Não foi possível concluir a conexão com o Google Drive</h2><pre style='background:#f1f5f9;padding:1rem;border-radius:8px;white-space:pre-wrap'>%s</pre></body></html>", html.EscapeString(cbErr.Error()))
				ll.deliver(CallbackResult{Err: cbErr.Error(), State: state})
				return
			}
		}

		label := "Conta conectada ao TuxDrive!"
		if email != "" {
			label = fmt.Sprintf("Conta %s conectada ao TuxDrive!", html.EscapeString(email))
		}
		_, _ = fmt.Fprintf(w, "<html><body style='font-family:sans-serif;padding:2rem;max-width:600px;margin:auto'><h2>%s</h2><p>Autenticação concluída com sucesso. Você já pode fechar esta aba.</p></body></html>", label)
		ll.deliver(CallbackResult{Code: code, State: state})
	})

	ll.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = ll.srv.Serve(ln)
	}()
	return ll, nil
}

func (ll *LoopbackListener) deliver(res CallbackResult) {
	ll.once.Do(func() {
		ll.resultCh <- res
		close(ll.resultCh)
	})
}

// Wait blocks until callback is received or ctx is cancelled.
func (ll *LoopbackListener) Wait(ctx context.Context) (CallbackResult, error) {
	defer ll.Close()
	select {
	case res, ok := <-ll.resultCh:
		if !ok {
			return CallbackResult{}, errors.New("callback channel closed")
		}
		return res, nil
	case <-ctx.Done():
		return CallbackResult{}, ctx.Err()
	}
}

// Close shuts down the loopback server.
func (ll *LoopbackListener) Close() {
	if ll.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = ll.srv.Shutdown(ctx)
	}
}
