package server

import (
	"bytes"
	"fmt"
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

func TestAnalyzeHandler_TableDriven(t *testing.T) {
	// register cache metrics locally
	reg := prometheus.NewRegistry()
	if err := cache.RegisterMetrics(reg); err != nil {
		t.Fatalf("failed to register cache metrics for test: %v", err)
	}

	tmpl := templateMust("../templates/*.html")
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	c := cache.New(time.Minute)

	tests := []struct {
		name       string
		formBody   string
		anRes      *analysis.Result
		anErr      error
		wantStatus int
		wantBody   string
	}{
		{name: "missing url", formBody: "", wantStatus: http.StatusBadRequest, wantBody: "Missing URL. Please provide a URL to analyze."},
		{name: "invalid url", formBody: "url=://bad", anRes: nil, anErr: fmt.Errorf("%w: invalid url", analysis.ErrInvalidRequest), wantStatus: http.StatusBadRequest, wantBody: "invalid url"},
		{name: "analysis error", formBody: "url=http://example.test", anRes: nil, anErr: fmt.Errorf("%w: boom", analysis.ErrUpstream), wantStatus: http.StatusBadGateway, wantBody: "Upstream analysis error. Please try again later."},
		{name: "success", formBody: "url=http://example.test", anRes: &analysis.Result{URL: "http://example.test", StatusCode: 200, Title: "OK"}, anErr: nil, wantStatus: http.StatusOK, wantBody: "OK"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockAnalyzer{res: tc.anRes, err: tc.anErr}
			h := &handler{tmpl: tmpl, cache: c, analyzer: mock, logger: logger}

			req := httptest.NewRequest(http.MethodPost, "/analyze", bytes.NewBufferString(tc.formBody))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rw := httptest.NewRecorder()

			h.analyzeHandler(rw, req)
			res := rw.Result()
			if res.StatusCode != tc.wantStatus {
				t.Fatalf("%s: expected %d got %d", tc.name, tc.wantStatus, res.StatusCode)
			}
			b, _ := io.ReadAll(res.Body)
			if !bytes.Contains(b, []byte(tc.wantBody)) {
				t.Fatalf("%s: expected body to contain %q, got %q", tc.name, tc.wantBody, string(b))
			}
		})
	}
}
