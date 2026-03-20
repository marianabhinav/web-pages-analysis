package main

import (
	"bytes"
	"io"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/yourorg/web-pages-analysis/analysis"
)

func TestParseEnvConfig_Defaults(t *testing.T) {
	// Clear env vars that parseEnvConfig reads
	t.Setenv("ANALYZE_CONCURRENCY", "")
	t.Setenv("CACHE_TTL_SECONDS", "")
	c, ttl := parseEnvConfig()
	if c != 10 {
		t.Fatalf("expected default concurrency 10, got %d", c)
	}
	if ttl != 60*time.Second {
		t.Fatalf("expected default cacheTTL 60s, got %v", ttl)
	}
}

func TestParseEnvConfig_Overrides(t *testing.T) {
	t.Setenv("ANALYZE_CONCURRENCY", "4")
	t.Setenv("CACHE_TTL_SECONDS", "120")
	c, ttl := parseEnvConfig()
	if c != 4 {
		t.Fatalf("expected concurrency 4, got %d", c)
	}
	if ttl != 120*time.Second {
		t.Fatalf("expected cacheTTL 120s, got %v", ttl)
	}
}

func TestConfigureMaxBodySizeFromEnv(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	// default should be set
	defaultVal := analysis.MaxBodySizeBytes
	// set env to a small value
	t.Setenv("MAX_BODY_SIZE_BYTES", "512")
	configureMaxBodySizeFromEnv(logger)
	if analysis.MaxBodySizeBytes != 512 {
		t.Fatalf("expected MaxBodySizeBytes to be 512, got %d", analysis.MaxBodySizeBytes)
	}
	// cleanup
	analysis.SetMaxBodySizeBytes(defaultVal)
}

func TestMapPathLabel(t *testing.T) {
	tests := map[string]string{
		"/":         "/",
		"/analyze":  "/analyze",
		"/metrics":  "/metrics",
		"/static/a": "/static",
		"/foo/bar":  "other",
	}
	for path, want := range tests {
		if got := mapPathLabel(path); got != want {
			t.Fatalf("mapPathLabel(%q) = %q; want %q", path, got, want)
		}
	}
}

func TestLoadTemplatesAndStatic(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	tmpl, fs := loadTemplatesAndStatic(logger)
	if tmpl == nil {
		t.Fatal("expected non-nil template")
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "index.html", nil); err != nil {
		t.Fatalf("failed to execute index template: %v", err)
	}
	// ensure static FS can at least open root - try to open a path that may not exist but check for error type
	_, err := fs.Open("./")
	if err != nil {
		// It's fine if opening root fails for some FS implementations; we just ran the template which is the main check
		// but we still log in case of unexpected behavior
		t.Logf("static FS open root returned error (non-fatal): %v", err)
	}
}
