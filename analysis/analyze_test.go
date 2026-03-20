package analysis

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// stub resolver for tests
type stubResolver struct{}

func (s *stubResolver) LookupIP(host string) ([]net.IP, error) {
	_ = host
	return []net.IP{net.ParseIP("8.8.8.8")}, nil
}

func TestAnalyzeURL_basic(t *testing.T) {
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>Hi</title></head><body><h1>Main</h1><a href="/about">About</a><a href="https://external.example">Ext</a><form action="/login"><input type="text" name="user"><input type="password" name="pw"></form></body></html>`))
	}))
	defer h.Close()

	an := NewDefaultAnalyzer(&stubResolver{}, nil)
	res, err := an.Analyze(context.Background(), h.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Title != "Hi" {
		t.Fatalf("expected title Hi got %q", res.Title)
	}
	if res.HeadingsByLevel["h1"] != 1 {
		t.Fatalf("expected 1 h1 got %d", res.HeadingsByLevel["h1"])
	}
	if res.InternalLinks != 1 {
		t.Fatalf("expected 1 internal link got %d", res.InternalLinks)
	}
	if res.ExternalLinks != 1 {
		t.Fatalf("expected 1 external link got %d", res.ExternalLinks)
	}
	if !res.HasLoginForm {
		t.Fatalf("expected login form detected")
	}
}
