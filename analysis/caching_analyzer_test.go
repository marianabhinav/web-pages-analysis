package analysis

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/yourorg/web-pages-analysis/cache"
)

type fakeAnalyzer struct {
	res    *Result
	err    error
	called int
}

func (f *fakeAnalyzer) Analyze(ctx context.Context, rawurl string) (*Result, error) {
	_ = ctx
	_ = rawurl
	f.called++
	return f.res, f.err
}

func TestCachingAnalyzer_HitAndMiss(t *testing.T) {
	// register cache metrics locally
	reg := prometheus.NewRegistry()
	if err := cache.RegisterMetrics(reg); err != nil {
		t.Fatalf("failed to register cache metrics for test: %v", err)
	}

	c := cache.New(1 * time.Minute)
	fake := &fakeAnalyzer{res: &Result{URL: "u", Title: "T"}}
	ca := NewCachingAnalyzer(fake, c, 0)

	// first call should invoke inner
	r, err := ca.Analyze(context.Background(), "u")
	if err != nil || r.Title != "T" {
		t.Fatalf("unexpected: %v %v", r, err)
	}
	if fake.called != 1 {
		t.Fatalf("expected called 1 got %d", fake.called)
	}

	// second call should be cached (no additional inner call)
	r2, err := ca.Analyze(context.Background(), "u")
	if err != nil || r2.Title != "T" {
		t.Fatalf("unexpected: %v %v", r2, err)
	}
	if fake.called != 1 {
		t.Fatalf("expected called 1 got %d", fake.called)
	}
}

func TestCachingAnalyzer_Eviction(t *testing.T) {
	// register cache metrics locally
	reg := prometheus.NewRegistry()
	if err := cache.RegisterMetrics(reg); err != nil {
		t.Fatalf("failed to register cache metrics for test: %v", err)
	}

	c := cache.New(50 * time.Millisecond)
	fake := &fakeAnalyzer{res: &Result{URL: "u2", Title: "T2"}}
	ca := NewCachingAnalyzer(fake, c, 0)

	_, _ = ca.Analyze(context.Background(), "u2")
	if fake.called != 1 {
		t.Fatalf("expected called 1 got %d", fake.called)
	}

	// wait for eviction
	time.Sleep(120 * time.Millisecond)
	_, _ = ca.Analyze(context.Background(), "u2")
	if fake.called != 2 {
		t.Fatalf("expected called 2 got %d", fake.called)
	}
}
