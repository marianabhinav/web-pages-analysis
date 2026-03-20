package analysis

import (
	"context"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/quick"
	"time"
)

// generateRandomHTML creates a random-ish HTML fragment of approx size n
func generateRandomHTML(n int, rnd *rand.Rand) string {
	s := "<!doctype html><html><head><title>p</title></head><body>"
	for len(s) < n {
		if rnd.Intn(10) == 0 {
			s += "<h1>H</h1>"
		} else if rnd.Intn(20) == 0 {
			s += "<form action=\"/\"><input type=\"password\"></form>"
		} else if rnd.Intn(5) == 0 {
			s += "<a href=\"/x\">link</a>"
		} else {
			s += string('a' + rune(rnd.Intn(26)))
		}
	}
	s += "</body></html>"
	return s
}

func TestAnalyzeImpl_RandomHTML_NoPanic(t *testing.T) {
	rnd := rand.New(rand.NewSource(time.Now().UnixNano()))
	f := func(size int) bool {
		// clamp size to reasonable bounds to avoid huge allocations
		if size <= 0 {
			size = 1024
		}
		const maxSize = 64 * 1024 // 64 KiB
		if size > maxSize {
			size = maxSize
		}
		html := generateRandomHTML(size, rnd)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := w.Write([]byte(html)); err != nil {
				return
			}
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = analyzeImplWithLogger(ctx, server.URL, nil)
		// we accept any non-panic result; ensure no panic and return true
		return true
	}

	cfg := &quick.Config{MaxCount: 20}
	if err := quick.Check(f, cfg); err != nil {
		t.Fatalf("property test failed: %v", err)
	}
}
