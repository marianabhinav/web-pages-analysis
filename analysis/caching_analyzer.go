package analysis

import (
	"context"
	"time"

	"github.com/yourorg/web-pages-analysis/cache"
)

// CachingAnalyzer is an Analyzer decorator that caches results by URL.
type CachingAnalyzer struct {
	inner Analyzer
	cache *cache.Cache
	ttl   time.Duration
}

// NewCachingAnalyzer returns a new caching analyzer. If ttl <= 0, cache's default TTL is used.
func NewCachingAnalyzer(inner Analyzer, c *cache.Cache, ttl time.Duration) *CachingAnalyzer {
	return &CachingAnalyzer{inner: inner, cache: c, ttl: ttl}
}

func (c *CachingAnalyzer) Analyze(ctx context.Context, rawurl string) (*Result, error) {
	key, err := canonicalizeURL(rawurl)
	if err != nil {
		key = rawurl
	}
	if v, ok := c.cache.Get(key); ok {
		if res, ok := v.(*Result); ok {
			return res, nil
		}
	}
	res, err := c.inner.Analyze(ctx, rawurl)
	if err == nil && res != nil {
		c.cache.Set(key, res)
	}
	return res, err
}

// ensure constructor is referenced so some simple static checks don't flag it as unused
var _ = NewCachingAnalyzer
