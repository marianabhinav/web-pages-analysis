package analysis

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestAnalyzeFromReader_basic(t *testing.T) {
	html := `<!doctype html><html><head><title>Hi</title></head><body><h1>Main</h1><a href="/about">About</a><a href="https://external.example">Ext</a><form action="/login"><input type="password" name="pw"></form></body></html>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()

	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("failed to parse server url: %v", err)
	}

	r, err := analyzeFromReader(strings.NewReader(html), u, 200)
	if err != nil {
		t.Fatalf("analyzeFromReader returned error: %v", err)
	}
	if r.Title != "Hi" {
		t.Fatalf("expected title Hi got %q", r.Title)
	}
	if r.HeadingsByLevel["h1"] != 1 {
		t.Fatalf("expected 1 h1 got %d", r.HeadingsByLevel["h1"])
	}
	if r.InternalLinks != 1 {
		t.Fatalf("expected 1 internal link got %d", r.InternalLinks)
	}
	if r.ExternalLinks != 1 {
		t.Fatalf("expected 1 external link got %d", r.ExternalLinks)
	}
	if !r.HasLoginForm {
		t.Fatalf("expected login form detected")
	}
}

func TestFetchResponse_handles404(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		_, _ = io.WriteString(w, "not found")
	}))
	defer server.Close()

	u, _ := url.Parse(server.URL)
	resp, err := fetchResponse(context.Background(), u)
	if err != nil {
		t.Fatalf("fetchResponse returned error: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("expected 404 got %d", resp.StatusCode)
	}
}

func TestMaxBodySizeLimits(t *testing.T) {
	// create a server that emits a large body
	large := strings.Repeat("a", 1024*1024) // 1MiB
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = io.WriteString(w, large)
	}))
	defer server.Close()

	// set small max size
	SetMaxBodySizeBytes(512)
	defer SetMaxBodySizeBytes(2 * 1024 * 1024)

	u, _ := url.Parse(server.URL)
	resp, err := fetchResponse(context.Background(), u)
	if err != nil {
		t.Fatalf("fetchResponse error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	limited := io.LimitReader(resp.Body, MaxBodySizeBytes)
	b, err := io.ReadAll(limited)
	if err != nil {
		t.Fatalf("read error: %v", err)
	}
	if int64(len(b)) != MaxBodySizeBytes {
		t.Fatalf("expected to read %d bytes got %d", MaxBodySizeBytes, len(b))
	}
}
