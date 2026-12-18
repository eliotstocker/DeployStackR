package plugin

import (
	"encoding/json"
	"errors"
	"sync"
	"time"
)

const (
	DefaultCacheMaxEntriesPerPlugin = 512
	DefaultCacheMaxBytesPerPlugin   = 8 * 1024 * 1024
	DefaultCacheMaxValueBytes       = 256 * 1024
	DefaultCacheMaxKeyBytes         = 256
	DefaultCacheTTL                 = 15 * time.Minute
	DefaultHTTPCacheTTL             = 5 * time.Minute
	MaxCacheTTL                     = 24 * time.Hour
)

var (
	ErrCacheInvalidKey    = errors.New("cache key must be 1..256 bytes")
	ErrCacheInvalidValue  = errors.New("cache value must be valid non-empty JSON")
	ErrCacheValueTooLarge = errors.New("cache value exceeds maximum allowed size")
)

type pluginCacheEntry struct {
	value     json.RawMessage
	expiresAt time.Time
	seq       uint64
}

type pluginCacheBucket struct {
	entries    map[string]pluginCacheEntry
	totalBytes int
}

// PluginCache provides a bounded, TTL-scoped, per-plugin isolated in-memory LRU cache.
type PluginCache struct {
	mu                  sync.Mutex
	buckets             map[string]*pluginCacheBucket
	maxEntriesPerPlugin int
	maxBytesPerPlugin   int
	maxValueBytes       int
	maxKeyBytes         int
	defaultTTL          time.Duration
	maxTTL              time.Duration
	seqCounter          uint64
}

func NewPluginCache(maxEntriesPerPlugin, maxBytesPerPlugin, maxValueBytes int, defaultTTL, maxTTL time.Duration) *PluginCache {
	if maxEntriesPerPlugin < 1 {
		maxEntriesPerPlugin = DefaultCacheMaxEntriesPerPlugin
	}
	if maxBytesPerPlugin < 1 {
		maxBytesPerPlugin = DefaultCacheMaxBytesPerPlugin
	}
	if maxValueBytes < 1 {
		maxValueBytes = DefaultCacheMaxValueBytes
	}
	if defaultTTL <= 0 {
		defaultTTL = DefaultCacheTTL
	}
	if maxTTL <= 0 {
		maxTTL = MaxCacheTTL
	}
	if defaultTTL > maxTTL {
		defaultTTL = maxTTL
	}
	return &PluginCache{
		buckets:             make(map[string]*pluginCacheBucket),
		maxEntriesPerPlugin: maxEntriesPerPlugin,
		maxBytesPerPlugin:   maxBytesPerPlugin,
		maxValueBytes:       maxValueBytes,
		maxKeyBytes:         DefaultCacheMaxKeyBytes,
		defaultTTL:          defaultTTL,
		maxTTL:              maxTTL,
	}
}

func (c *PluginCache) Get(pluginID, key string) (json.RawMessage, bool) {
	if c == nil || pluginID == "" || key == "" {
		return nil, false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	bucket := c.buckets[pluginID]
	if bucket == nil {
		return nil, false
	}
	ent, ok := bucket.entries[key]
	if !ok {
		return nil, false
	}
	now := time.Now()
	if !ent.expiresAt.IsZero() && now.After(ent.expiresAt) {
		bucket.totalBytes -= len(ent.value)
		delete(bucket.entries, key)
		if len(bucket.entries) < 1 {
			delete(c.buckets, pluginID)
		}
		return nil, false
	}

	c.seqCounter++
	ent.seq = c.seqCounter
	bucket.entries[key] = ent

	cp := make([]byte, len(ent.value))
	copy(cp, ent.value)
	return cp, true
}

func (c *PluginCache) Set(pluginID, key string, value json.RawMessage, ttl time.Duration) (time.Duration, error) {
	if c == nil || pluginID == "" {
		return 0, ErrCacheInvalidKey
	}
	if len(key) < 1 || len(key) > c.maxKeyBytes {
		return 0, ErrCacheInvalidKey
	}
	if len(value) < 1 || !json.Valid(value) {
		return 0, ErrCacheInvalidValue
	}
	if len(value) > c.maxValueBytes || len(value) > c.maxBytesPerPlugin {
		return 0, ErrCacheValueTooLarge
	}

	if ttl <= 0 {
		ttl = c.defaultTTL
	}
	if ttl > c.maxTTL {
		ttl = c.maxTTL
	}

	copied := make([]byte, len(value))
	copy(copied, value)

	c.mu.Lock()
	defer c.mu.Unlock()

	bucket := c.buckets[pluginID]
	if bucket == nil {
		bucket = &pluginCacheBucket{
			entries: make(map[string]pluginCacheEntry),
		}
		c.buckets[pluginID] = bucket
	}

	now := time.Now()
	c.pruneBucketExpiredLocked(bucket, now)

	if prev, exists := bucket.entries[key]; exists {
		bucket.totalBytes -= len(prev.value)
		delete(bucket.entries, key)
	}

	entrySize := len(copied)
	for len(bucket.entries) >= c.maxEntriesPerPlugin || bucket.totalBytes+entrySize > c.maxBytesPerPlugin {
		if !c.evictBucketOldestLocked(bucket) {
			break
		}
	}

	c.seqCounter++
	bucket.entries[key] = pluginCacheEntry{
		value:     copied,
		expiresAt: now.Add(ttl),
		seq:       c.seqCounter,
	}
	bucket.totalBytes += entrySize
	return ttl, nil
}

func (c *PluginCache) Delete(pluginID, key string) bool {
	if c == nil || pluginID == "" || key == "" {
		return false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	bucket := c.buckets[pluginID]
	if bucket == nil {
		return false
	}
	ent, exists := bucket.entries[key]
	if !exists {
		return false
	}
	bucket.totalBytes -= len(ent.value)
	delete(bucket.entries, key)
	if len(bucket.entries) < 1 {
		delete(c.buckets, pluginID)
	}
	return true
}

func (c *PluginCache) DeletePlugin(pluginID string) {
	if c == nil || pluginID == "" {
		return
	}
	c.mu.Lock()
	delete(c.buckets, pluginID)
	delete(c.buckets, pluginID+"\x00http")
	c.mu.Unlock()
}

func (c *PluginCache) pruneBucketExpiredLocked(bucket *pluginCacheBucket, now time.Time) {
	for k, ent := range bucket.entries {
		if !ent.expiresAt.IsZero() && now.After(ent.expiresAt) {
			bucket.totalBytes -= len(ent.value)
			delete(bucket.entries, k)
		}
	}
}

func (c *PluginCache) evictBucketOldestLocked(bucket *pluginCacheBucket) bool {
	var oldestKey string
	var oldestSeq uint64
	first := true
	for k, ent := range bucket.entries {
		if first || ent.seq < oldestSeq {
			oldestKey = k
			oldestSeq = ent.seq
			first = false
		}
	}
	if first {
		return false
	}
	bucket.totalBytes -= len(bucket.entries[oldestKey].value)
	delete(bucket.entries, oldestKey)
	return true
}
