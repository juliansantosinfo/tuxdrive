package drive

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type readerOnly struct {
	r io.Reader
}

func (ro readerOnly) Read(p []byte) (int, error) {
	return ro.r.Read(p)
}

func TestResumableUploadChunkedAndUpdate(t *testing.T) {
	sim := NewSimulator()
	if err := sim.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("sim.Start: %v", err)
	}
	defer sim.Close()

	client := NewHTTPClient(sim.BaseURL(), func(context.Context) (string, error) {
		return "test-token", nil
	})
	client.SetUploadChunkSize(64)

	payload := bytes.Repeat([]byte("ABCD1234"), 25) // 200 bytes -> 4 chunks (64, 64, 64, 8)
	tmpFile := filepath.Join(t.TempDir(), "sample.bin")
	if err := os.WriteFile(tmpFile, payload, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	f, err := os.Open(tmpFile)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	created, err := client.UploadNewFile(context.Background(), "sample.bin", "", "", "application/octet-stream", f)
	_ = f.Close()
	if err != nil {
		t.Fatalf("UploadNewFile: %v", err)
	}
	if created.Size != int64(len(payload)) {
		t.Fatalf("created.Size = %d, want %d", created.Size, len(payload))
	}

	var dl bytes.Buffer
	if err := client.DownloadFile(context.Background(), created.ID, &dl); err != nil {
		t.Fatalf("DownloadFile: %v", err)
	}
	if !bytes.Equal(dl.Bytes(), payload) {
		t.Fatalf("downloaded bytes mismatch: got %d bytes, want %d", dl.Len(), len(payload))
	}

	// Update existing file in chunks
	updatedPayload := bytes.Repeat([]byte("XYZ9"), 40) // 160 bytes
	if err := os.WriteFile(tmpFile, updatedPayload, 0o600); err != nil {
		t.Fatalf("WriteFile update: %v", err)
	}
	f2, err := os.Open(tmpFile)
	if err != nil {
		t.Fatalf("Open update: %v", err)
	}
	updated, err := client.UpdateFileContent(context.Background(), created.ID, "application/octet-stream", f2)
	_ = f2.Close()
	if err != nil {
		t.Fatalf("UpdateFileContent: %v", err)
	}
	if updated.Size != int64(len(updatedPayload)) {
		t.Fatalf("updated.Size = %d, want %d", updated.Size, len(updatedPayload))
	}

	dl.Reset()
	if err := client.DownloadFile(context.Background(), created.ID, &dl); err != nil {
		t.Fatalf("DownloadFile after update: %v", err)
	}
	if !bytes.Equal(dl.Bytes(), updatedPayload) {
		t.Fatalf("updated bytes mismatch")
	}
}

func TestResumableUploadResumeAfterTransientErrorAndPartial308(t *testing.T) {
	var (
		mu          sync.Mutex
		received    []byte
		contentLens []string
		putCount    int
		contentRs   []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/upload/drive/v3/files":
			if r.URL.Query().Get("uploadType") != "resumable" {
				t.Fatalf("expected uploadType=resumable, got %q", r.URL.RawQuery)
			}
			mu.Lock()
			contentLens = append(contentLens, r.Header.Get("X-Upload-Content-Length"))
			mu.Unlock()
			w.Header().Set("Location", "/upload/session/abc")
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPut && r.URL.Path == "/upload/session/abc":
			body, _ := io.ReadAll(r.Body)
			cr := r.Header.Get("Content-Range")
			mu.Lock()
			defer mu.Unlock()
			putCount++
			contentRs = append(contentRs, cr)

			// Status query after transient error
			if cr == "bytes */200" {
				if len(received) > 0 {
					w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(received)-1))
				}
				w.WriteHeader(http.StatusPermanentRedirect)
				return
			}

			// Simulate 503 on 2nd PUT (chunk 2)
			if putCount == 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}

			// Simulate partial commit on 4th PUT (only first 32 bytes of 64-byte chunk)
			if putCount == 4 && len(body) == 64 {
				received = append(received, body[:32]...)
				w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(received)-1))
				w.WriteHeader(http.StatusPermanentRedirect)
				return
			}

			received = append(received, body...)
			if len(received) < 200 {
				w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(received)-1))
				w.WriteHeader(http.StatusPermanentRedirect)
				return
			}

			sum := md5.Sum(received)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"f1","name":"resumed.bin","size":"200","md5Checksum":%q,"version":"1"}`, hex.EncodeToString(sum[:]))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewHTTPClient(srv.URL+"/drive/v3", nil)
	client.SetUploadChunkSize(64)

	payload := make([]byte, 200)
	for i := range payload {
		payload[i] = byte(i)
	}
	tmpFile := filepath.Join(t.TempDir(), "resumed.bin")
	if err := os.WriteFile(tmpFile, payload, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	f, err := os.Open(tmpFile)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer f.Close()

	df, err := client.UploadNewFile(context.Background(), "resumed.bin", "", "", "application/octet-stream", f)
	if err != nil {
		t.Fatalf("UploadNewFile: %v", err)
	}
	if df.ID != "f1" || df.Size != 200 {
		t.Fatalf("unexpected DriveFile: %+v", df)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(contentLens) != 1 || contentLens[0] != "200" {
		t.Fatalf("unexpected X-Upload-Content-Length: %v", contentLens)
	}
	if !bytes.Equal(received, payload) {
		t.Fatalf("server assembled %d bytes, want 200 (exact match failed)", len(received))
	}
}

func TestResumableUploadNonSeekableStreamingAndZeroByte(t *testing.T) {
	var (
		mu       sync.Mutex
		received []byte
		putCalls int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/upload/drive/v3/files":
			if r.Header.Get("X-Upload-Content-Length") == "0" {
				w.Header().Set("Location", "/upload/session/zero")
			} else {
				w.Header().Set("Location", "/upload/session/stream")
			}
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPut && r.URL.Path == "/upload/session/zero":
			if r.Header.Get("Content-Range") != "bytes */0" {
				t.Fatalf("zero-byte Content-Range = %q, want bytes */0", r.Header.Get("Content-Range"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"f0","name":"empty.txt","size":"0","version":"1"}`))

		case r.Method == http.MethodPut && r.URL.Path == "/upload/session/stream":
			body, _ := io.ReadAll(r.Body)
			cr := r.Header.Get("Content-Range")
			mu.Lock()
			defer mu.Unlock()
			putCalls++
			if putCalls == 2 && len(body) > 0 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			if cr == "bytes */*" {
				if len(received) > 0 {
					w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(received)-1))
				}
				w.WriteHeader(http.StatusPermanentRedirect)
				return
			}
			if cr == "bytes */100" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"fs","name":"stream.bin","size":"100","version":"1"}`))
				return
			}
			received = append(received, body...)
			w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(received)-1))
			w.WriteHeader(http.StatusPermanentRedirect)

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewHTTPClient(srv.URL+"/drive/v3", nil)
	client.SetUploadChunkSize(50)

	// 1. Non-seekable streaming reader of exact multiple of chunk size (100 bytes)
	streamPayload := bytes.Repeat([]byte("S"), 100)
	df, err := client.UploadNewFile(context.Background(), "stream.bin", "", "", "application/octet-stream", readerOnly{r: bytes.NewReader(streamPayload)})
	if err != nil {
		t.Fatalf("streaming UploadNewFile: %v", err)
	}
	if df.ID != "fs" || !bytes.Equal(received, streamPayload) {
		t.Fatalf("streaming mismatch: df=%+v, len=%d", df, len(received))
	}

	// 2. Zero-byte file upload
	zeroPath := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(zeroPath, nil, 0o600); err != nil {
		t.Fatalf("WriteFile empty: %v", err)
	}
	zf, err := os.Open(zeroPath)
	if err != nil {
		t.Fatalf("Open empty: %v", err)
	}
	defer zf.Close()

	df0, err := client.UploadNewFile(context.Background(), "empty.txt", "", "", "text/plain", zf)
	if err != nil {
		t.Fatalf("zero-byte UploadNewFile: %v", err)
	}
	if df0.ID != "f0" || df0.Size != 0 {
		t.Fatalf("unexpected zero-byte DriveFile: %+v", df0)
	}
}

func TestResumableUploadRejectsUnauthorizedLocationAndDowngrade(t *testing.T) {
	// 1. Arbitrary cross-host Location rejected
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "https://evil.example.com/upload/session/123")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := NewHTTPClient(srv.URL+"/drive/v3", nil)
	_, err := client.UploadNewFile(context.Background(), "evil.bin", "", "", "application/octet-stream", strings.NewReader("hello"))
	if err == nil || !strings.Contains(err.Error(), "unauthorized host") {
		t.Fatalf("expected unauthorized host error, got: %v", err)
	}

	// 2. HTTPS -> HTTP scheme downgrade rejected by validateTargetURL
	httpsBase, _ := url.Parse("https://www.googleapis.com/upload/drive/v3")
	downgradeTarget, _ := url.Parse("http://www.googleapis.com/upload/drive/v3/session/123")
	if err := validateTargetURL(httpsBase, downgradeTarget); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatalf("expected scheme downgrade error, got: %v", err)
	}

	// 3. Subdomain *.googleapis.com allowed when base is googleapis.com over HTTPS
	validSubdomain, _ := url.Parse("https://upload.googleapis.com/upload/drive/v3/session/123")
	if err := validateTargetURL(httpsBase, validSubdomain); err != nil {
		t.Fatalf("expected *.googleapis.com HTTPS to be allowed, got: %v", err)
	}
}

func TestResumableUploadContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			w.Header().Set("Location", "/upload/session/cancel")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut:
			cancel()
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	client := NewHTTPClient(srv.URL+"/drive/v3", nil)
	client.SetUploadChunkSize(32)

	_, err := client.UploadNewFile(ctx, "cancel.bin", "", "", "application/octet-stream", bytes.NewReader(bytes.Repeat([]byte("A"), 128)))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got: %v", err)
	}
}
