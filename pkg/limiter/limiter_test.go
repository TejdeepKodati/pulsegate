package limiter

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestTokenBucketBurstAndRefill(t *testing.T) {
	lim := New(Config{
		Algorithm:  AlgorithmTokenBucket,
		Capacity:   5,
		RefillRate: 2, // 2 tokens per second (1 token per 500ms)
		Shards:     8,
	})

	base := time.Unix(1700000000, 0)
	for i := 0; i < 5; i++ {
		dec := lim.AllowAt("client-a", base)
		if !dec.Allowed {
			t.Fatalf("expected request %d to be allowed", i)
		}
		if dec.Remaining != 4-i {
			t.Fatalf("expected remaining %d, got %d", 4-i, dec.Remaining)
		}
	}

	denied := lim.AllowAt("client-a", base)
	if denied.Allowed {
		t.Fatalf("expected 6th burst request to be throttled")
	}
	if denied.RetryAfterMs != 500 {
		t.Fatalf("expected retryAfterMs 500, got %d", denied.RetryAfterMs)
	}

	// Independent key must still have full capacity.
	other := lim.AllowAt("client-b", base)
	if !other.Allowed || other.Remaining != 4 {
		t.Fatalf("expected independent key client-b to be allowed with 4 remaining, got %+v", other)
	}

	// After 1.5s at 2 tok/s => 3 tokens refilled.
	later := base.Add(1500 * time.Millisecond)
	for i := 0; i < 3; i++ {
		if dec := lim.AllowAt("client-a", later); !dec.Allowed {
			t.Fatalf("expected refilled request %d to pass", i)
		}
	}
	if dec := lim.AllowAt("client-a", later); dec.Allowed {
		t.Fatalf("expected 4th request after 1.5s refill to be rejected")
	}
}

func TestSlidingWindowLogExactCutoff(t *testing.T) {
	lim := New(Config{
		Algorithm: AlgorithmSlidingWindow,
		Capacity:  3,
		WindowMs:  1000,
		Shards:    4,
	})

	t0 := time.Unix(1700000100, 0)
	if !lim.AllowAt("sw-key", t0).Allowed {
		t.Fatal("expected request 1 at t0 allowed")
	}
	if !lim.AllowAt("sw-key", t0.Add(400*time.Millisecond)).Allowed {
		t.Fatal("expected request 2 at t0+400ms allowed")
	}
	if !lim.AllowAt("sw-key", t0.Add(800*time.Millisecond)).Allowed {
		t.Fatal("expected request 3 at t0+800ms allowed")
	}

	// At t0+900ms all 3 slots are inside (t0-100ms, t0+900ms].
	blocked := lim.AllowAt("sw-key", t0.Add(900*time.Millisecond))
	if blocked.Allowed {
		t.Fatal("expected 4th request inside 1000ms window to be rejected")
	}
	if blocked.RetryAfterMs != 100 {
		t.Fatalf("expected retryAfterMs=100ms, got %d", blocked.RetryAfterMs)
	}

	// Exactly at t0+1000ms, oldest entry at t0 expires because window is strictly (now - 1000ms, now].
	unblocked := lim.AllowAt("sw-key", t0.Add(1000*time.Millisecond))
	if !unblocked.Allowed {
		t.Fatal("expected request at t0+1000ms to succeed once oldest entry slid out")
	}
}

func TestStaleCleanupEviction(t *testing.T) {
	lim := New(Config{
		Algorithm:    AlgorithmTokenBucket,
		Capacity:     10,
		RefillRate:   5,
		StaleAfterMs: 5000,
	})

	t0 := time.Unix(1700000200, 0)
	lim.AllowAt("stale-1", t0)
	lim.AllowAt("stale-2", t0)
	lim.AllowAt("fresh-1", t0.Add(4*time.Second))

	removed := lim.Cleanup(t0.Add(6 * time.Second))
	if removed != 2 {
		t.Fatalf("expected 2 stale keys removed, got %d", removed)
	}
	stats := lim.Stats(t0.Add(6 * time.Second))
	if stats.ActiveKeys != 1 {
		t.Fatalf("expected 1 active key remaining, got %d", stats.ActiveKeys)
	}
}

func TestShardedLimiterConcurrency(t *testing.T) {
	lim := New(Config{
		Algorithm:  AlgorithmTokenBucket,
		Capacity:   50,
		RefillRate: 100,
		Shards:     32,
	})

	var wg sync.WaitGroup
	const workers = 24
	const perWorker = 50
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := fmt.Sprintf("tenant-%d", id%6)
			for j := 0; j < perWorker; j++ {
				_ = lim.Allow(key)
				if j%20 == 0 {
					_ = lim.Stats(time.Now())
				}
			}
		}(w)
	}
	wg.Wait()

	stats := lim.Stats(time.Now())
	if stats.AllowedTotal+stats.RejectedTotal != workers*perWorker {
		t.Fatalf("expected %d total decisions, got %d", workers*perWorker, stats.AllowedTotal+stats.RejectedTotal)
	}
}

func BenchmarkTokenBucketParallel(b *testing.B) {
	lim := New(Config{
		Algorithm:  AlgorithmTokenBucket,
		Capacity:   100000,
		RefillRate: 50000,
		Shards:     32,
	})
	now := time.Now()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			lim.AllowAt(fmt.Sprintf("bench-key-%d", i%64), now)
			i++
		}
	})
}

func BenchmarkSlidingWindowParallel(b *testing.B) {
	lim := New(Config{
		Algorithm: AlgorithmSlidingWindow,
		Capacity:  1000,
		WindowMs:  10000,
		Shards:    32,
	})
	now := time.Now()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			lim.AllowAt(fmt.Sprintf("sw-bench-%d", i%64), now)
			i++
		}
	})
}
