package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
	"github.com/yourorg/web-pages-analysis/analysis"
	"github.com/yourorg/web-pages-analysis/cache"
)

// mockAnalyzer implements analysis.Analyzer for tests.
type mockAnalyzer struct {
	res *analysis.Result
	err error
}

func (m *mockAnalyzer) Analyze(ctx context.Context, rawurl string) (*analysis.Result, error) {
	_ = ctx
	_ = rawurl
	return m.res, m.err
}

func TestIndexHandler(t *testing.T) {
	// register cache metrics locally
	reg := prometheus.NewRegistry()
	if err := cache.RegisterMetrics(reg); err != nil {
		t.Fatalf("failed to register cache metrics for test: %v", err)
	}

	// setup - load all templates
	tmpl := templateMust("../templates/*.html")
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	c := cache.New(time.Minute)
	h := &handler{tmpl: tmpl, cache: c, analyzer: &mockAnalyzer{res: &analysis.Result{Title: ""}}, logger: logger}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rw := httptest.NewRecorder()

	h.indexHandler(rw, req)
	res := rw.Result()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 got %d", res.StatusCode)
	}
	b, _ := io.ReadAll(res.Body)
	if !bytes.Contains(b, []byte("Web Page Analyzer")) {
		t.Fatalf("index page missing expected content")
	}
}

func TestAnalyzeHandler_mockedAnalyzer(t *testing.T) {
	// register cache metrics locally
	reg := prometheus.NewRegistry()
	if err := cache.RegisterMetrics(reg); err != nil {
		t.Fatalf("failed to register cache metrics for test: %v", err)
	}

	// setup handler - load all templates
	tmpl := templateMust("../templates/*.html")
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	c := cache.New(time.Minute)
	mock := &mockAnalyzer{res: &analysis.Result{URL: "http://example.test", StatusCode: 200, Title: "MOCK"}}
	h := &handler{tmpl: tmpl, cache: c, analyzer: mock, logger: logger}

	form := "url=http://example.test"
	req := httptest.NewRequest(http.MethodPost, "/analyze", bytes.NewBufferString(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw := httptest.NewRecorder()

	h.analyzeHandler(rw, req)
	res := rw.Result()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 got %d", res.StatusCode)
	}
	b, _ := io.ReadAll(res.Body)
	if !bytes.Contains(b, []byte("MOCK")) {
		t.Fatalf("expected result to contain MOCK")
	}
}
