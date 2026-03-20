package cache

import (
	"testing"
	"time"
)

func TestCacheSetGetEvict(t *testing.T) {
	c := New(100 * time.Millisecond)
	c.Set("k", "v")
	v, ok := c.Get("k")
	if !ok {
		t.Fatalf("expected key present")
	}
	if s, _ := v.(string); s != "v" {
		t.Fatalf("expected value v got %v", s)
	}
	// wait for eviction
	time.Sleep(250 * time.Millisecond)
	_, ok = c.Get("k")
	if ok {
		t.Fatalf("expected key to be evicted")
	}
}

func TestCacheConcurrency(t *testing.T) {
	c := New(1 * time.Minute)
	// exercise concurrent sets/gets
	done := make(chan struct{})
	for i := 0; i < 10; i++ {
		go func(i int) {
			for j := 0; j < 100; j++ {
				k := string('a' + byte(i))
				c.Set(k, j)
				c.Get(k)
			}
			done <- struct{}{}
		}(i)
	}
	for i := 0; i < 10; i++ {
		<-done
	}
}
