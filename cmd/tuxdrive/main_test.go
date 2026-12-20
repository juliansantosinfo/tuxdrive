package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMustReqSuccessAndAuthHeader(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	t.Setenv("TUXDRIVE_API_PASSWORD", "secret-pass")
	out := mustReq(http.MethodPost, srv.URL+"/api/v1/test", map[string]string{"k": "v"})
	if string(out) != `{"ok":true}` {
		t.Fatalf("unexpected response: %s", string(out))
	}
	if gotAuth != "Bearer secret-pass" {
		t.Fatalf("Authorization = %q, want Bearer secret-pass", gotAuth)
	}
}
