package limiter

import (
	"hash/fnv"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// Algorithm identifies the active rate-limiting strategy.
type Algorithm string

const (
	AlgorithmTokenBucket   Algorithm = "token_bucket"
	AlgorithmSlidingWindow Algorithm = "sliding_window"
)

// Config configures the sharded rate limiter behavior.
type Config struct {
	Algorithm    Algorithm `json:"algorithm"`
	Capacity     int       `json:"capacity"`
	RefillRate   float64   `json:"refillRate"`
	WindowMs     int64     `json:"windowMs"`
	Shards       int       `json:"shards,omitempty"`
	StaleAfterMs int64     `json:"staleAfterMs,omitempty"`
}

// DefaultConfig returns sensible production defaults for edge traffic control.
func DefaultConfig() Config {
	return Config{
		Algorithm:    AlgorithmTokenBucket,
		Capacity:     25,
		RefillRate:   8,
		WindowMs:     2000,
		Shards:       32,
		StaleAfterMs: 300_000,
	}
}

// Normalize enforces valid bounds on configuration values.
func (c Config) Normalize() Config {
	if c.Algorithm != AlgorithmSlidingWindow {
		c.Algorithm = AlgorithmTokenBucket
	}
	if c.Capacity < 1 {
		c.Capacity = 1
	}
	if c.Capacity > 10000 {
		c.Capacity = 10000
	}
	if c.RefillRate <= 0 {
		c.RefillRate = 1
	}
	if c.WindowMs < 100 {
		c.WindowMs = 100
	}
	if c.Shards <= 0 {
		c.Shards = 32
	}
	// Round shards up to power of two for bitmask indexing.
	p := 1
	for p < c.Shards && p < 256 {
		p <<= 1
	}
	c.Shards = p
	if c.StaleAfterMs <= 0 {
		c.StaleAfterMs = 300_000
	}
	return c
}

// Decision represents the outcome of evaluating a request against the limiter.
type Decision struct {
	Allowed         bool      `json:"allowed"`
	Algorithm       Algorithm `json:"algorithm"`
	Limit           int       `json:"limit"`
	Remaining       int       `json:"remaining"`
	RetryAfterMs    int64     `json:"retryAfterMs"`
	TokensAvailable float64   `json:"tokensAvailable"`
	UtilizationPct  float64   `json:"utilizationPct"`
}

// Stats provides an aggregated snapshot of limiter state and utilization.
type Stats struct {
	Algorithm       Algorithm `json:"algorithm"`
	Capacity        int       `json:"capacity"`
	RefillRate      float64   `json:"refillRate"`
	WindowMs        int64     `json:"windowMs"`
	ActiveKeys      int       `json:"activeKeys"`
	AllowedTotal    int64     `json:"allowedTotal"`
	RejectedTotal   int64     `json:"rejectedTotal"`
	TokensAvailable float64   `json:"tokensAvailable"`
	UtilizationPct  float64   `json:"utilizationPct"`
}

type clientEntry struct {
	tokens     float64
	lastRefill time.Time
	timestamps []time.Time
	lastSeen   time.Time
}

type shard struct {
	mu      sync.Mutex
	entries map[string]*clientEntry
}

// ShardedLimiter implements thread-safe sharded Token Bucket and Sliding Window Log limiters.
type ShardedLimiter struct {
	cfgMu         sync.RWMutex
	cfg           Config
	shards        []*shard
	shardMask     uint32
	allowedTotal  atomic.Int64
	rejectedTotal atomic.Int64
	lastKeyMu     sync.RWMutex
	lastKey       string
}

// New creates a new sharded rate limiter with the provided configuration.
func New(cfg Config) *ShardedLimiter {
	norm := cfg.Normalize()
	shards := make([]*shard, norm.Shards)
	for i := 0; i < norm.Shards; i++ {
		shards[i] = &shard{
			entries: make(map[string]*clientEntry),
		}
	}
	return &ShardedLimiter{
		cfg:       norm,
		shards:    shards,
		shardMask: uint32(norm.Shards - 1),
		lastKey:   "client:ops-probe-01",
	}
}

func (l *ShardedLimiter) shardFor(key string) *shard {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	idx := h.Sum32() & l.shardMask
	return l.shards[idx]
}

// Config returns a copy of the active limiter configuration.
func (l *ShardedLimiter) Config() Config {
	l.cfgMu.RLock()
	defer l.cfgMu.RUnlock()
	return l.cfg
}

// UpdateConfig atomically updates limiter rules and adjusts existing buckets proportionally.
func (l *ShardedLimiter) UpdateConfig(next Config) Config {
	norm := next.Normalize()
	l.cfgMu.Lock()
	// Keep existing shard topology to avoid migrating active maps under load.
	norm.Shards = len(l.shards)
	l.cfg = norm
	l.cfgMu.Unlock()

	for i := 0; i < len(l.shards); i++ {
		s := l.shards[i]
		s.mu.Lock()
		for _, entry := range s.entries {
			if entry.tokens > float64(norm.Capacity) {
				entry.tokens = float64(norm.Capacity)
			}
		}
		s.mu.Unlock()
	}
	return norm
}

// Reset clears all tracked client keys and decision counters.
func (l *ShardedLimiter) Reset() {
	for i := 0; i < len(l.shards); i++ {
		s := l.shards[i]
		s.mu.Lock()
		s.entries = make(map[string]*clientEntry)
		s.mu.Unlock()
	}
	l.allowedTotal.Store(0)
	l.rejectedTotal.Store(0)
}

// Allow evaluates a request for key at the current wall clock time.
func (l *ShardedLimiter) Allow(key string) Decision {
	return l.AllowAt(key, time.Now())
}

// AllowAt evaluates a request for key at the supplied timestamp for deterministic testing.
func (l *ShardedLimiter) AllowAt(key string, now time.Time) Decision {
	if key == "" {
		key = "anonymous"
	}

	l.lastKeyMu.Lock()
	l.lastKey = key
	l.lastKeyMu.Unlock()

	cfg := l.Config()
	s := l.shardFor(key)

	s.mu.Lock()
	defer s.mu.Unlock()

	entry, exists := s.entries[key]
	if !exists {
		entry = &clientEntry{
			tokens:     float64(cfg.Capacity),
			lastRefill: now,
			lastSeen:   now,
		}
		s.entries[key] = entry
	}
	entry.lastSeen = now

	var dec Decision
	if cfg.Algorithm == AlgorithmSlidingWindow {
		dec = evalSlidingWindow(entry, cfg, now)
	} else {
		dec = evalTokenBucket(entry, cfg, now)
	}

	if dec.Allowed {
		l.allowedTotal.Add(1)
	} else {
		l.rejectedTotal.Add(1)
	}
	return dec
}

func evalTokenBucket(entry *clientEntry, cfg Config, now time.Time) Decision {
	if entry.lastRefill.IsZero() {
		entry.lastRefill = now
		entry.tokens = float64(cfg.Capacity)
	}
	elapsed := now.Sub(entry.lastRefill).Seconds()
	if elapsed > 0 {
		entry.tokens += elapsed * cfg.RefillRate
		if entry.tokens > float64(cfg.Capacity) {
			entry.tokens = float64(cfg.Capacity)
		}
		entry.lastRefill = now
	}

	capF := float64(cfg.Capacity)
	if entry.tokens >= 1.0 {
		entry.tokens -= 1.0
		rem := int(math.Floor(entry.tokens))
		util := ((capF - entry.tokens) / capF) * 100.0
		return Decision{
			Allowed:         true,
			Algorithm:       AlgorithmTokenBucket,
			Limit:           cfg.Capacity,
			Remaining:       rem,
			RetryAfterMs:    0,
			TokensAvailable: round2(entry.tokens),
			UtilizationPct:  clampPct(util),
		}
	}

	needed := 1.0 - entry.tokens
	retryMs := int64(math.Ceil((needed / cfg.RefillRate) * 1000.0))
	if retryMs < 1 {
		retryMs = 1
	}
	util := ((capF - entry.tokens) / capF) * 100.0
	return Decision{
		Allowed:         false,
		Algorithm:       AlgorithmTokenBucket,
		Limit:           cfg.Capacity,
		Remaining:       0,
		RetryAfterMs:    retryMs,
		TokensAvailable: round2(entry.tokens),
		UtilizationPct:  clampPct(util),
	}
}

func evalSlidingWindow(entry *clientEntry, cfg Config, now time.Time) Decision {
	window := time.Duration(cfg.WindowMs) * time.Millisecond
	cutoff := now.Add(-window)

	// Evict timestamps strictly at or before the sliding cutoff.
	keepIdx := 0
	for keepIdx < len(entry.timestamps) && !entry.timestamps[keepIdx].After(cutoff) {
		keepIdx++
	}
	if keepIdx > 0 {
		remainingCount := len(entry.timestamps) - keepIdx
		copy(entry.timestamps, entry.timestamps[keepIdx:])
		entry.timestamps = entry.timestamps[:remainingCount]
	}

	capF := float64(cfg.Capacity)
	if len(entry.timestamps) < cfg.Capacity {
		entry.timestamps = append(entry.timestamps, now)
		rem := cfg.Capacity - len(entry.timestamps)
		util := (float64(len(entry.timestamps)) / capF) * 100.0
		return Decision{
			Allowed:         true,
			Algorithm:       AlgorithmSlidingWindow,
			Limit:           cfg.Capacity,
			Remaining:       rem,
			RetryAfterMs:    0,
			TokensAvailable: float64(rem),
			UtilizationPct:  clampPct(util),
		}
	}

	var retryMs int64 = 1
	if len(entry.timestamps) > 0 {
		unlockAt := entry.timestamps[0].Add(window)
		delta := unlockAt.Sub(now).Milliseconds()
		if delta > 0 {
			retryMs = delta
		}
	}
	return Decision{
		Allowed:         false,
		Algorithm:       AlgorithmSlidingWindow,
		Limit:           cfg.Capacity,
		Remaining:       0,
		RetryAfterMs:    retryMs,
		TokensAvailable: 0,
		UtilizationPct:  100.0,
	}
}

// Cleanup evicts stale client keys whose last activity exceeds StaleAfterMs.
func (l *ShardedLimiter) Cleanup(now time.Time) int {
	cfg := l.Config()
	staleAfter := time.Duration(cfg.StaleAfterMs) * time.Millisecond
	removed := 0
	for i := 0; i < len(l.shards); i++ {
		s := l.shards[i]
		s.mu.Lock()
		for k, entry := range s.entries {
			if now.Sub(entry.lastSeen) > staleAfter {
				delete(s.entries, k)
				removed++
			}
		}
		s.mu.Unlock()
	}
	return removed
}

// Stats returns live aggregate limiter counters and current utilization for the active key.
func (l *ShardedLimiter) Stats(now time.Time) Stats {
	cfg := l.Config()
	activeKeys := 0
	for i := 0; i < len(l.shards); i++ {
		s := l.shards[i]
		s.mu.Lock()
		activeKeys += len(s.entries)
		s.mu.Unlock()
	}

	l.lastKeyMu.RLock()
	key := l.lastKey
	l.lastKeyMu.RUnlock()

	tokensAvail := float64(cfg.Capacity)
	utilPct := 0.0

	s := l.shardFor(key)
	s.mu.Lock()
	if entry, ok := s.entries[key]; ok {
		if cfg.Algorithm == AlgorithmSlidingWindow {
			window := time.Duration(cfg.WindowMs) * time.Millisecond
			cutoff := now.Add(-window)
			activeInWin := 0
			for _, ts := range entry.timestamps {
				if ts.After(cutoff) {
					activeInWin++
				}
			}
			rem := cfg.Capacity - activeInWin
			if rem < 0 {
				rem = 0
			}
			tokensAvail = float64(rem)
			utilPct = clampPct((float64(activeInWin) / float64(cfg.Capacity)) * 100.0)
		} else {
			elapsed := now.Sub(entry.lastRefill).Seconds()
			cur := entry.tokens
			if elapsed > 0 {
				cur += elapsed * cfg.RefillRate
				if cur > float64(cfg.Capacity) {
					cur = float64(cfg.Capacity)
				}
			}
			tokensAvail = round2(cur)
			utilPct = clampPct(((float64(cfg.Capacity) - cur) / float64(cfg.Capacity)) * 100.0)
		}
	}
	s.mu.Unlock()

	return Stats{
		Algorithm:       cfg.Algorithm,
		Capacity:        cfg.Capacity,
		RefillRate:      cfg.RefillRate,
		WindowMs:        cfg.WindowMs,
		ActiveKeys:      activeKeys,
		AllowedTotal:    l.allowedTotal.Load(),
		RejectedTotal:   l.rejectedTotal.Load(),
		TokensAvailable: tokensAvail,
		UtilizationPct:  utilPct,
	}
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return round2(v)
}
