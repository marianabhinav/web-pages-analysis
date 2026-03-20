package cache

import (
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Cache is a simple in-memory TTL cache safe for concurrent use.
type Cache struct {
	mu    sync.RWMutex
	items map[string]item
	ttl   time.Duration
}

type item struct {
	val       interface{}
	expiresAt time.Time
}

var (
	cacheHits = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "wpa_cache_hits_total",
		Help: "Total cache hits",
	})
	cacheMisses = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "wpa_cache_misses_total",
		Help: "Total cache misses",
	})
	cacheSets = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "wpa_cache_sets_total",
		Help: "Total cache set operations",
	})
)

// RegisterMetrics registers cache metrics with the provided Prometheus registerer.
func RegisterMetrics(reg prometheus.Registerer) error {
	if reg == nil {
		reg = prometheus.DefaultRegisterer
	}
	if err := reg.Register(cacheHits); err != nil {
		if _, ok := err.(prometheus.AlreadyRegisteredError); !ok {
			return err
		}
	}
	if err := reg.Register(cacheMisses); err != nil {
		if _, ok := err.(prometheus.AlreadyRegisteredError); !ok {
			return err
		}
	}
	if err := reg.Register(cacheSets); err != nil {
		if _, ok := err.(prometheus.AlreadyRegisteredError); !ok {
			return err
		}
	}
	return nil
}

// New returns a cache with the given TTL.
func New(ttl time.Duration) *Cache {
	c := &Cache{items: make(map[string]item), ttl: ttl}
	go c.janitor()
	return c
}

func (c *Cache) Set(key string, v interface{}) {
	c.mu.Lock()
	c.items[key] = item{val: v, expiresAt: time.Now().Add(c.ttl)}
	c.mu.Unlock()
	cacheSets.Inc()
}

func (c *Cache) Get(key string) (interface{}, bool) {
	c.mu.RLock()
	it, ok := c.items[key]
	c.mu.RUnlock()
	if !ok {
		cacheMisses.Inc()
		return nil, false
	}
	if time.Now().After(it.expiresAt) {
		c.mu.Lock()
		delete(c.items, key)
		c.mu.Unlock()
		cacheMisses.Inc()
		return nil, false
	}
	cacheHits.Inc()
	return it.val, true
}

func (c *Cache) janitor() {
	// ensure a sensible minimum interval
	minTick := 100 * time.Millisecond
	interval := c.ttl / 2
	if interval < minTick {
		interval = minTick
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for range t.C {
		now := time.Now()
		c.mu.Lock()
		for k, it := range c.items {
			if now.After(it.expiresAt) {
				delete(c.items, k)
			}
		}
		c.mu.Unlock()
	}
}
