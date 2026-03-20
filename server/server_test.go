package server

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
	"github.com/yourorg/web-pages-analysis/analysis"
	"github.com/yourorg/web-pages-analysis/cache"
)

func TestServerHandlers(t *testing.T) {
	// register cache metrics in default registry
	reg := prometheus.NewRegistry()
	if err := cache.RegisterMetrics(reg); err != nil {
		t.Fatalf("failed to register cache metrics for test: %v", err)
	}

	// set up a simple html server to analyze
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>OK</title></head><body><h1>H1</h1></body></html>`))
	}))
	defer page.Close()

	// load templates from repo templates directory (relative)
	tmpl := template.Must(template.ParseGlob("../templates/*.html"))

	c := cache.New(time.Minute)
	logger := logrus.New()
	logger.SetOutput(os.Stdout)
	logger.SetLevel(logrus.DebugLevel)

	mock := &mockAnalyzer{res: &analysis.Result{URL: page.URL, StatusCode: 200, Title: "OK"}}

	h := NewHandler(tmpl, http.FS(os.DirFS("../static")), c, mock, logger)

	srv := httptest.NewServer(h)
	defer srv.Close()

	// GET /
	res, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	if res.StatusCode != 200 {
		t.Fatalf("expected 200 got %d", res.StatusCode)
	}

	// POST /analyze
	form := url.Values{}
	form.Set("url", page.URL)
	res2, err := http.PostForm(srv.URL+"/analyze", form)
	if err != nil {
		t.Fatalf("POST /analyze failed: %v", err)
	}
	if res2.StatusCode != 200 {
		t.Fatalf("expected 200 got %d", res2.StatusCode)
	}

	// GET /metrics
	res3, err := http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics failed: %v", err)
	}
	if res3.StatusCode != 200 {
		t.Fatalf("expected 200 got %d", res3.StatusCode)
	}
}
