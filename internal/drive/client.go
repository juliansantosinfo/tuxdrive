package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultGoogleAPIBase    = "https://www.googleapis.com/drive/v3"
	DefaultGoogleUploadBase = "https://www.googleapis.com/upload/drive/v3"
	DefaultUploadChunkSize  = int64(8 * 1024 * 1024)  // 8 MiB (multiple of 256 KiB)
	MaxUploadChunkSize      = int64(64 * 1024 * 1024) // 64 MiB cap
	defaultFileFields       = "id,name,mimeType,parents,md5Checksum,size,version,modifiedTime,trashed,shared,sharedWithMeTime,driveId,webViewLink"
)

// TokenProvider returns a valid Bearer access token (refreshing if needed).
type TokenProvider func(ctx context.Context) (string, error)

// HTTPClient implements Client against Google Drive REST API v3 or the Local Simulator.
type HTTPClient struct {
	apiBase         string
	uploadBase      string
	httpClient      *http.Client
	getToken        TokenProvider
	uploadChunkSize int64
}

// NewHTTPClient creates a Drive v3 client. For Google, pass DefaultGoogleAPIBase;
// for the local simulator, pass e.g. "http://127.0.0.1:8385/drive/v3".
func NewHTTPClient(apiBase string, tokenProvider TokenProvider) *HTTPClient {
	apiBase = strings.TrimRight(apiBase, "/")
	if apiBase == "" {
		apiBase = DefaultGoogleAPIBase
	}
	uploadBase := DefaultGoogleUploadBase
	if strings.HasPrefix(apiBase, "http://") || !strings.Contains(apiBase, "googleapis.com") {
		// Simulator or custom base: replace trailing /drive/v3 with /upload/drive/v3
		if strings.HasSuffix(apiBase, "/drive/v3") {
			uploadBase = strings.TrimSuffix(apiBase, "/drive/v3") + "/upload/drive/v3"
		} else {
			uploadBase = apiBase + "/upload"
		}
	}

	tr := &http.Transport{
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        20,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}

	httpClient := &http.Client{
		Transport: tr,
		Timeout:   60 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			if len(via) > 0 {
				prev := via[len(via)-1]
				if err := validateTargetURL(prev.URL, req.URL); err != nil {
					return err
				}
				if !strings.EqualFold(req.URL.Host, prev.URL.Host) {
					req.Header.Del("Authorization")
				}
			}
			return nil
		},
	}

	return &HTTPClient{
		apiBase:         apiBase,
		uploadBase:      uploadBase,
		httpClient:      httpClient,
		getToken:        tokenProvider,
		uploadChunkSize: DefaultUploadChunkSize,
	}
}

// SetUploadChunkSize overrides the resumable upload chunk size in bytes (capped at MaxUploadChunkSize).
func (c *HTTPClient) SetUploadChunkSize(n int64) {
	if n <= 0 {
		return
	}
	if n > MaxUploadChunkSize {
		n = MaxUploadChunkSize
	}
	c.uploadChunkSize = n
}

func (c *HTTPClient) doWithRetry(ctx context.Context, buildReq func() (*http.Request, error)) (*http.Response, error) {
	backoff := 500 * time.Millisecond
	const maxAttempts = 5

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		req, err := buildReq()
		if err != nil {
			return nil, err
		}
		if c.getToken != nil {
			tok, err := c.getToken(ctx)
			if err != nil {
				return nil, fmt.Errorf("token: %w", err)
			}
			if tok != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			if attempt == maxAttempts || ctx.Err() != nil {
				return nil, err
			}
		} else {
			if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
				return resp, nil
			}
			// Retryable 429 or 5xx
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if attempt == maxAttempts {
				return nil, fmt.Errorf("drive api rate/server error status %d after %d attempts", resp.StatusCode, maxAttempts)
			}
		}

		select {
		case <-time.After(backoff):
			backoff *= 2
			if backoff > 8*time.Second {
				backoff = 8 * time.Second
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, fmt.Errorf("unexpected retry exhaustion")
}

var ErrAuthOrScope = errors.New("auth or scope error")

type friendlyAPIError struct {
	msg         string
	authOrScope bool
}

func (e *friendlyAPIError) Error() string {
	return e.msg
}

func (e *friendlyAPIError) Unwrap() error {
	if e.authOrScope {
		return ErrAuthOrScope
	}
	return nil
}

// IsAuthOrScopeError reports whether err indicates an expired/revoked session or missing Drive scope.
func IsAuthOrScopeError(err error) bool {
	return errors.Is(err, ErrAuthOrScope)
}

func decodeAPIError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	text := string(body)
	if strings.Contains(text, "ACCESS_TOKEN_SCOPE_INSUFFICIENT") || strings.Contains(text, "insufficientPermissions") {
		return &friendlyAPIError{
			msg:         "Permissão insuficiente no Google Drive: clique em Reconectar e marque a caixa [✓] 'Ver, editar, criar e excluir todos os seus arquivos do Google Drive' na tela do Google.",
			authOrScope: true,
		}
	}
	if resp.StatusCode == http.StatusUnauthorized || strings.Contains(text, "UNAUTHENTICATED") || strings.Contains(text, "invalid_grant") {
		return &friendlyAPIError{
			msg:         "Sessão do Google expirada ou revogada. Clique em Reconectar para autorizar novamente.",
			authOrScope: true,
		}
	}
	if strings.Contains(text, "accessNotConfigured") || strings.Contains(text, "SERVICE_DISABLED") {
		return &friendlyAPIError{
			msg: "A Google Drive API não está ativada neste projeto do Google Cloud Console. Ative 'Google Drive API' em Biblioteca e tente novamente.",
		}
	}
	return fmt.Errorf("drive api status %d: %s", resp.StatusCode, strings.TrimSpace(text))
}

type rawDriveFile struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	MimeType         string   `json:"mimeType"`
	Parents          []string `json:"parents"`
	MD5Checksum      string   `json:"md5Checksum"`
	Size             string   `json:"size"`
	Version          string   `json:"version"`
	ModifiedTime     string   `json:"modifiedTime"`
	Trashed          bool     `json:"trashed"`
	Shared           bool     `json:"shared"`
	SharedWithMeTime string   `json:"sharedWithMeTime"`
	DriveID          string   `json:"driveId"`
	WebViewLink      string   `json:"webViewLink"`
}

func (r rawDriveFile) toDriveFile() DriveFile {
	sz, _ := strconv.ParseInt(r.Size, 10, 64)
	ver, _ := strconv.ParseInt(r.Version, 10, 64)
	if ver == 0 {
		ver = 1
	}
	return DriveFile{
		ID:           r.ID,
		Name:         r.Name,
		MimeType:     r.MimeType,
		Parents:      r.Parents,
		MD5Checksum:  r.MD5Checksum,
		Size:         sz,
		Version:      ver,
		ModifiedTime: r.ModifiedTime,
		Trashed:      r.Trashed,
		Shared:       r.Shared,
		SharedWithMe: r.SharedWithMeTime != "",
		DriveID:      r.DriveID,
		WebViewLink:  r.WebViewLink,
	}
}

func (c *HTTPClient) About(ctx context.Context) (AboutInfo, error) {
	u := c.apiBase + "/about?fields=user(displayName,emailAddress,photoLink),storageQuota(usage,limit,usageInDrive)"
	resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	})
	if err != nil {
		return AboutInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return AboutInfo{}, decodeAPIError(resp)
	}

	var raw struct {
		User struct {
			DisplayName  string `json:"displayName"`
			EmailAddress string `json:"emailAddress"`
			PhotoLink    string `json:"photoLink"`
		} `json:"user"`
		StorageQuota struct {
			Usage        string `json:"usage"`
			UsageInDrive string `json:"usageInDrive"`
			Limit        string `json:"limit"`
		} `json:"storageQuota"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return AboutInfo{}, err
	}
	used, _ := strconv.ParseInt(raw.StorageQuota.Usage, 10, 64)
	usedInDrive, _ := strconv.ParseInt(raw.StorageQuota.UsageInDrive, 10, 64)
	limit, _ := strconv.ParseInt(raw.StorageQuota.Limit, 10, 64)
	return AboutInfo{
		Email:                 raw.User.EmailAddress,
		DisplayName:           raw.User.DisplayName,
		AvatarURL:             raw.User.PhotoLink,
		QuotaUsedBytes:        used,
		QuotaUsedInDriveBytes: usedInDrive,
		QuotaTotalBytes:       limit,
	}, nil
}

func (c *HTTPClient) ListFiles(ctx context.Context, query string, pageSize int) ([]DriveFile, error) {
	if pageSize <= 0 || pageSize > 1000 {
		pageSize = 200
	}
	var all []DriveFile
	pageToken := ""
	for {
		v := url.Values{}
		v.Set("fields", "nextPageToken,files("+defaultFileFields+")")
		v.Set("pageSize", strconv.Itoa(pageSize))
		v.Set("supportsAllDrives", "true")
		v.Set("includeItemsFromAllDrives", "true")
		if query != "" {
			v.Set("q", query)
		}
		if pageToken != "" {
			v.Set("pageToken", pageToken)
		}
		u := c.apiBase + "/files?" + v.Encode()

		resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
			return http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		})
		if err != nil {
			return nil, err
		}
		var page struct {
			NextPageToken string         `json:"nextPageToken"`
			Files         []rawDriveFile `json:"files"`
		}
		if resp.StatusCode >= 300 {
			err = decodeAPIError(resp)
			_ = resp.Body.Close()
			return nil, err
		}
		err = json.NewDecoder(resp.Body).Decode(&page)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		for _, rf := range page.Files {
			all = append(all, rf.toDriveFile())
		}
		if page.NextPageToken == "" {
			break
		}
		pageToken = page.NextPageToken
	}
	return all, nil
}

func (c *HTTPClient) ListSharedDrives(ctx context.Context) ([]SharedDrive, error) {
	var all []SharedDrive
	pageToken := ""
	for {
		v := url.Values{}
		v.Set("pageSize", "100")
		if pageToken != "" {
			v.Set("pageToken", pageToken)
		}
		u := c.apiBase + "/drives?" + v.Encode()
		resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
			return http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		})
		if err != nil {
			return nil, err
		}
		if resp.StatusCode >= 300 {
			err = decodeAPIError(resp)
			_ = resp.Body.Close()
			return nil, err
		}
		var page struct {
			NextPageToken string        `json:"nextPageToken"`
			Drives        []SharedDrive `json:"drives"`
		}
		err = json.NewDecoder(resp.Body).Decode(&page)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		all = append(all, page.Drives...)
		if page.NextPageToken == "" {
			break
		}
		pageToken = page.NextPageToken
	}
	return all, nil
}

func (c *HTTPClient) GetFileMeta(ctx context.Context, fileID string) (DriveFile, error) {
	u := fmt.Sprintf("%s/files/%s?fields=%s&supportsAllDrives=true", c.apiBase, url.PathEscape(fileID), url.QueryEscape(defaultFileFields))
	resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	})
	if err != nil {
		return DriveFile{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return DriveFile{}, decodeAPIError(resp)
	}
	var rf rawDriveFile
	if err := json.NewDecoder(resp.Body).Decode(&rf); err != nil {
		return DriveFile{}, err
	}
	return rf.toDriveFile(), nil
}

func (c *HTTPClient) DownloadFile(ctx context.Context, fileID string, w io.Writer) error {
	u := fmt.Sprintf("%s/files/%s?alt=media&supportsAllDrives=true", c.apiBase, url.PathEscape(fileID))
	resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeAPIError(resp)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

func (c *HTTPClient) ExportFile(ctx context.Context, fileID, mimeType string, w io.Writer) error {
	u := fmt.Sprintf("%s/files/%s/export?mimeType=%s", c.apiBase, url.PathEscape(fileID), url.QueryEscape(mimeType))
	resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeAPIError(resp)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

func (c *HTTPClient) CreateFolder(ctx context.Context, name, parentID, driveID string) (DriveFile, error) {
	meta := map[string]any{
		"name":     name,
		"mimeType": MimeFolder,
	}
	if parentID != "" {
		meta["parents"] = []string{parentID}
	} else if driveID != "" {
		meta["parents"] = []string{driveID}
	}
	if driveID != "" && !strings.Contains(c.apiBase, "googleapis.com") {
		meta["driveId"] = driveID
	}
	payload, _ := json.Marshal(meta)
	u := fmt.Sprintf("%s/files?supportsAllDrives=true&fields=%s", c.apiBase, url.QueryEscape(defaultFileFields))
	resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		return req, nil
	})
	if err != nil {
		return DriveFile{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return DriveFile{}, decodeAPIError(resp)
	}
	var rf rawDriveFile
	if err := json.NewDecoder(resp.Body).Decode(&rf); err != nil {
		return DriveFile{}, err
	}
	return rf.toDriveFile(), nil
}

func (c *HTTPClient) UploadNewFile(ctx context.Context, name, parentID, driveID, mimeType string, r io.Reader) (DriveFile, error) {
	meta := map[string]any{
		"name": name,
	}
	if mimeType != "" {
		meta["mimeType"] = mimeType
	}
	if parentID != "" {
		meta["parents"] = []string{parentID}
	} else if driveID != "" {
		meta["parents"] = []string{driveID}
	}
	if driveID != "" && !strings.Contains(c.apiBase, "googleapis.com") {
		meta["driveId"] = driveID
	}
	u := fmt.Sprintf("%s/files?uploadType=resumable&supportsAllDrives=true&fields=%s", c.uploadBase, url.QueryEscape(defaultFileFields))
	return c.resumableUpload(ctx, http.MethodPost, u, meta, mimeType, r)
}

func (c *HTTPClient) UpdateFileContent(ctx context.Context, fileID, mimeType string, r io.Reader) (DriveFile, error) {
	meta := map[string]any{}
	if mimeType != "" {
		meta["mimeType"] = mimeType
	}
	u := fmt.Sprintf("%s/files/%s?uploadType=resumable&supportsAllDrives=true&fields=%s", c.uploadBase, url.PathEscape(fileID), url.QueryEscape(defaultFileFields))
	return c.resumableUpload(ctx, http.MethodPatch, u, meta, mimeType, r)
}

func (c *HTTPClient) resumableUpload(ctx context.Context, method, endpoint string, meta map[string]any, mimeType string, r io.Reader) (DriveFile, error) {
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	totalSize, seeker, baseOffset, knownSize := inspectUploadReader(r)

	sessionURI, err := c.initResumableSession(ctx, method, endpoint, meta, mimeType, totalSize, knownSize)
	if err != nil {
		return DriveFile{}, err
	}

	if knownSize && totalSize == 0 {
		return c.finalizeResumableUpload(ctx, sessionURI, 0)
	}

	chunkSize := c.uploadChunkSize
	if chunkSize <= 0 {
		chunkSize = DefaultUploadChunkSize
	}
	buf := make([]byte, chunkSize)

	if seeker != nil {
		return c.uploadSeekableChunks(ctx, sessionURI, seeker, baseOffset, totalSize, knownSize, buf)
	}
	return c.uploadStreamingChunks(ctx, sessionURI, r, buf)
}

func inspectUploadReader(r io.Reader) (size int64, seeker io.ReadSeeker, baseOffset int64, known bool) {
	if st, ok := r.(interface{ Stat() (os.FileInfo, error) }); ok {
		if fi, err := st.Stat(); err == nil {
			size = fi.Size()
			known = true
		}
	}
	if rs, ok := r.(io.ReadSeeker); ok {
		seeker = rs
		if cur, err := rs.Seek(0, io.SeekCurrent); err == nil {
			baseOffset = cur
			if !known {
				if end, err := rs.Seek(0, io.SeekEnd); err == nil {
					_, _ = rs.Seek(cur, io.SeekStart)
					size = end - cur
					known = true
				}
			} else if cur > 0 {
				// Stat() reports full file size; remaining bytes start at cur.
				size -= cur
			}
		}
	}
	return size, seeker, baseOffset, known
}

func (c *HTTPClient) initResumableSession(ctx context.Context, method, endpoint string, meta map[string]any, mimeType string, totalSize int64, knownSize bool) (string, error) {
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return "", err
	}
	resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(metaBytes))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
		req.Header.Set("X-Upload-Content-Type", mimeType)
		if knownSize {
			req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(totalSize, 10))
		}
		return req, nil
	})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", decodeAPIError(resp)
	}
	loc := strings.TrimSpace(resp.Header.Get("Location"))
	if loc == "" {
		return "", fmt.Errorf("resumable upload init missing Location header")
	}
	parsedLoc, err := url.Parse(loc)
	if err != nil {
		return "", fmt.Errorf("resumable upload invalid Location header: %w", err)
	}
	var baseURL *url.URL
	if resp.Request != nil && resp.Request.URL != nil {
		baseURL = resp.Request.URL
	} else {
		baseURL, err = url.Parse(endpoint)
		if err != nil {
			return "", fmt.Errorf("invalid upload endpoint: %w", err)
		}
	}
	resolved := baseURL.ResolveReference(parsedLoc)
	uploadBaseURL, err := url.Parse(c.uploadBase)
	if err != nil {
		return "", fmt.Errorf("invalid upload base: %w", err)
	}
	if err := validateTargetURL(uploadBaseURL, resolved); err != nil {
		return "", fmt.Errorf("resumable upload rejected Location: %w", err)
	}
	return resolved.String(), nil
}

func validateTargetURL(baseURL, target *url.URL) error {
	if target == nil || baseURL == nil {
		return errors.New("nil URL")
	}
	scheme := strings.ToLower(target.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("unsupported URL scheme %q", target.Scheme)
	}
	if strings.EqualFold(baseURL.Scheme, "https") && scheme != "https" {
		return fmt.Errorf("unsafe scheme downgrade from https to %s", target.Scheme)
	}
	if strings.EqualFold(target.Host, baseURL.Host) {
		return nil
	}
	if isGoogleAPIsHost(baseURL.Hostname()) && isGoogleAPIsHost(target.Hostname()) && target.Port() == baseURL.Port() {
		return nil
	}
	return fmt.Errorf("unauthorized host %q (expected %q)", target.Host, baseURL.Host)
}

func isGoogleAPIsHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	return h == "googleapis.com" || strings.HasSuffix(h, ".googleapis.com")
}

func (c *HTTPClient) doUploadRequest(ctx context.Context, req *http.Request) (*http.Response, error) {
	if c.getToken != nil {
		tok, err := c.getToken(ctx)
		if err != nil {
			return nil, fmt.Errorf("token: %w", err)
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	return c.httpClient.Do(req)
}

func (c *HTTPClient) finalizeResumableUpload(ctx context.Context, sessionURI string, totalBytes int64) (DriveFile, error) {
	resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, sessionURI, http.NoBody)
		if err != nil {
			return nil, err
		}
		req.ContentLength = 0
		req.Header.Set("Content-Range", fmt.Sprintf("bytes */%d", totalBytes))
		return req, nil
	})
	if err != nil {
		return DriveFile{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return DriveFile{}, decodeAPIError(resp)
	}
	var rf rawDriveFile
	if err := json.NewDecoder(resp.Body).Decode(&rf); err != nil {
		return DriveFile{}, err
	}
	return rf.toDriveFile(), nil
}

func (c *HTTPClient) queryResumableStatus(ctx context.Context, sessionURI string, totalSize int64, knownSize bool) (done bool, file DriveFile, nextOffset int64, err error) {
	totalStr := "*"
	if knownSize {
		totalStr = strconv.FormatInt(totalSize, 10)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, sessionURI, http.NoBody)
	if err != nil {
		return false, DriveFile{}, 0, err
	}
	req.ContentLength = 0
	req.Header.Set("Content-Range", "bytes */"+totalStr)

	resp, err := c.doUploadRequest(ctx, req)
	if err != nil {
		return false, DriveFile{}, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		var rf rawDriveFile
		if err := json.NewDecoder(resp.Body).Decode(&rf); err != nil {
			return false, DriveFile{}, 0, err
		}
		return true, rf.toDriveFile(), 0, nil
	}
	if resp.StatusCode == http.StatusPermanentRedirect {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if end, ok := parseRangeEnd(resp.Header.Get("Range")); ok {
			return false, DriveFile{}, end + 1, nil
		}
		return false, DriveFile{}, 0, nil
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return false, DriveFile{}, 0, fmt.Errorf("status query retryable error %d", resp.StatusCode)
	}
	return false, DriveFile{}, 0, decodeAPIError(resp)
}

func (c *HTTPClient) uploadSeekableChunks(ctx context.Context, sessionURI string, rs io.ReadSeeker, baseOffset, totalSize int64, knownSize bool, buf []byte) (DriveFile, error) {
	const maxTransientRetries = 5
	offset := int64(0)
	transientFailures := 0
	backoff := 200 * time.Millisecond

	for {
		if _, err := rs.Seek(baseOffset+offset, io.SeekStart); err != nil {
			return DriveFile{}, err
		}
		n, eof, err := readAtMost(rs, buf)
		if err != nil {
			return DriveFile{}, err
		}
		if n == 0 && eof {
			return c.finalizeResumableUpload(ctx, sessionURI, offset)
		}

		contentRange := formatContentRange(offset, int64(n), totalSize, knownSize, eof)
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, sessionURI, bytes.NewReader(buf[:n]))
		if err != nil {
			return DriveFile{}, err
		}
		req.ContentLength = int64(n)
		req.Header.Set("Content-Range", contentRange)

		resp, err := c.doUploadRequest(ctx, req)
		if err == nil {
			switch {
			case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated:
				var rf rawDriveFile
				decErr := json.NewDecoder(resp.Body).Decode(&rf)
				_ = resp.Body.Close()
				if decErr != nil {
					return DriveFile{}, decErr
				}
				return rf.toDriveFile(), nil

			case resp.StatusCode == http.StatusPermanentRedirect:
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				transientFailures = 0
				backoff = 200 * time.Millisecond
				if end, ok := parseRangeEnd(resp.Header.Get("Range")); ok {
					offset = end + 1
				} else {
					offset += int64(n)
				}
				continue

			case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				err = fmt.Errorf("drive upload transient status %d", resp.StatusCode)

			default:
				apiErr := decodeAPIError(resp)
				_ = resp.Body.Close()
				return DriveFile{}, apiErr
			}
		}

		transientFailures++
		if transientFailures >= maxTransientRetries || ctx.Err() != nil {
			if ctx.Err() != nil {
				return DriveFile{}, ctx.Err()
			}
			return DriveFile{}, fmt.Errorf("resumable upload failed after %d retries: %w", maxTransientRetries, err)
		}
		if sleepErr := sleepWithContext(ctx, backoff); sleepErr != nil {
			return DriveFile{}, sleepErr
		}
		backoff = minDuration(backoff*2, 4*time.Second)

		if done, file, ackedOffset, qErr := c.queryResumableStatus(ctx, sessionURI, totalSize, knownSize); qErr == nil {
			if done {
				return file, nil
			}
			offset = ackedOffset
		}
	}
}

func (c *HTTPClient) uploadStreamingChunks(ctx context.Context, sessionURI string, r io.Reader, buf []byte) (DriveFile, error) {
	const maxTransientRetries = 5
	offset := int64(0)

	for {
		n, eof, err := readAtMost(r, buf)
		if err != nil {
			return DriveFile{}, err
		}
		if n == 0 && eof {
			return c.finalizeResumableUpload(ctx, sessionURI, offset)
		}

		chunkPos := int64(0)
		transientFailures := 0
		backoff := 200 * time.Millisecond

		for chunkPos < int64(n) {
			slice := buf[chunkPos:n]
			curOffset := offset + chunkPos
			contentRange := formatContentRange(curOffset, int64(len(slice)), 0, false, eof)

			req, err := http.NewRequestWithContext(ctx, http.MethodPut, sessionURI, bytes.NewReader(slice))
			if err != nil {
				return DriveFile{}, err
			}
			req.ContentLength = int64(len(slice))
			req.Header.Set("Content-Range", contentRange)

			resp, err := c.doUploadRequest(ctx, req)
			if err == nil {
				switch {
				case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated:
					var rf rawDriveFile
					decErr := json.NewDecoder(resp.Body).Decode(&rf)
					_ = resp.Body.Close()
					if decErr != nil {
						return DriveFile{}, decErr
					}
					return rf.toDriveFile(), nil

				case resp.StatusCode == http.StatusPermanentRedirect:
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
					_ = resp.Body.Close()
					transientFailures = 0
					backoff = 200 * time.Millisecond
					if end, ok := parseRangeEnd(resp.Header.Get("Range")); ok {
						acked := end + 1
						if acked > offset {
							chunkPos = acked - offset
						}
					} else {
						chunkPos = int64(n)
					}
					continue

				case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
					_ = resp.Body.Close()
					err = fmt.Errorf("drive upload transient status %d", resp.StatusCode)

				default:
					apiErr := decodeAPIError(resp)
					_ = resp.Body.Close()
					return DriveFile{}, apiErr
				}
			}

			transientFailures++
			if transientFailures >= maxTransientRetries || ctx.Err() != nil {
				if ctx.Err() != nil {
					return DriveFile{}, ctx.Err()
				}
				return DriveFile{}, fmt.Errorf("resumable streaming upload failed after %d retries: %w", maxTransientRetries, err)
			}
			if sleepErr := sleepWithContext(ctx, backoff); sleepErr != nil {
				return DriveFile{}, sleepErr
			}
			backoff = minDuration(backoff*2, 4*time.Second)

			if done, file, ackedOffset, qErr := c.queryResumableStatus(ctx, sessionURI, 0, false); qErr == nil {
				if done {
					return file, nil
				}
				if ackedOffset > offset && ackedOffset <= offset+int64(n) {
					chunkPos = ackedOffset - offset
				}
			}
		}

		offset += int64(n)
		if eof {
			// Should have received 200/201 on final chunk with known total, but if server
			// returned 308 because total was unknown/not yet finalized, finalize now.
			return c.finalizeResumableUpload(ctx, sessionURI, offset)
		}
	}
}

func readAtMost(r io.Reader, buf []byte) (int, bool, error) {
	total := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err == io.EOF {
			return total, true, nil
		}
		if err != nil {
			return total, false, err
		}
	}
	return total, false, nil
}

func formatContentRange(offset, chunkLen, totalSize int64, knownSize, eof bool) string {
	end := offset + chunkLen - 1
	if knownSize {
		return fmt.Sprintf("bytes %d-%d/%d", offset, end, totalSize)
	}
	if eof {
		return fmt.Sprintf("bytes %d-%d/%d", offset, end, offset+chunkLen)
	}
	return fmt.Sprintf("bytes %d-%d/*", offset, end)
}

func parseRangeEnd(hdr string) (int64, bool) {
	hdr = strings.TrimSpace(hdr)
	if !strings.HasPrefix(hdr, "bytes=") {
		return 0, false
	}
	spec := strings.TrimPrefix(hdr, "bytes=")
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, false
	}
	end, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err != nil || end < 0 {
		return 0, false
	}
	return end, true
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func (c *HTTPClient) TrashFile(ctx context.Context, fileID string) error {
	payload := []byte(`{"trashed":true}`)
	u := fmt.Sprintf("%s/files/%s?supportsAllDrives=true", c.apiBase, url.PathEscape(fileID))
	resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPatch, u, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		return req, nil
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeAPIError(resp)
	}
	return nil
}

func (c *HTTPClient) GetStartPageToken(ctx context.Context) (string, error) {
	u := c.apiBase + "/changes/startPageToken?supportsAllDrives=true"
	resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", decodeAPIError(resp)
	}
	var out struct {
		StartPageToken string `json:"startPageToken"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.StartPageToken, nil
}

func (c *HTTPClient) ListChanges(ctx context.Context, pageToken string) (ChangesPage, error) {
	v := url.Values{}
	v.Set("pageToken", pageToken)
	v.Set("supportsAllDrives", "true")
	v.Set("includeItemsFromAllDrives", "true")
	v.Set("fields", "nextPageToken,newStartPageToken,changes(fileId,removed,file("+defaultFileFields+"))")
	u := c.apiBase + "/changes?" + v.Encode()

	resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	})
	if err != nil {
		return ChangesPage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return ChangesPage{}, decodeAPIError(resp)
	}

	var raw struct {
		NextPageToken     string `json:"nextPageToken"`
		NewStartPageToken string `json:"newStartPageToken"`
		Changes           []struct {
			FileID  string        `json:"fileId"`
			Removed bool          `json:"removed"`
			File    *rawDriveFile `json:"file"`
		} `json:"changes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return ChangesPage{}, err
	}
	out := ChangesPage{
		NextPageToken:     raw.NextPageToken,
		NewStartPageToken: raw.NewStartPageToken,
	}
	for _, ch := range raw.Changes {
		item := ChangeItem{FileID: ch.FileID, Removed: ch.Removed}
		if ch.File != nil {
			df := ch.File.toDriveFile()
			item.File = &df
		}
		out.Changes = append(out.Changes, item)
	}
	return out, nil
}
