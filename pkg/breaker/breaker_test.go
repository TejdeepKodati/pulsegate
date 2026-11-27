package breaker

import (
	"sync"
	"testing"
	"time"
)

func TestCircuitBreakerThreeStateLifecycle(t *testing.T) {
	cb := New("edge-ap-south-1", Config{
		FailureThreshold:  3,
		CooldownMs:        1000,
		HalfOpenMaxProbes: 2,
	})

	t0 := time.Unix(1700000000, 0)
	if ok, st := cb.AllowAt(t0); !ok || st != StateClosed {
		t.Fatalf("expected CLOSED allow, got ok=%v st=%s", ok, st)
	}

	cb.RecordFailureAt(t0, "502_bad_gateway")
	cb.RecordFailureAt(t0, "502_bad_gateway")
	if snap := cb.Snapshot(t0); snap.State != StateClosed {
		t.Fatalf("expected still CLOSED after 2 failures, got %s", snap.State)
	}

	cb.RecordFailureAt(t0, "502_bad_gateway")
	if snap := cb.Snapshot(t0); snap.State != StateOpen || snap.TotalTrips != 1 {
		t.Fatalf("expected OPEN with 1 trip, got %+v", snap)
	}

	// Blocked before cooldown elapses.
	if ok, st := cb.AllowAt(t0.Add(500 * time.Millisecond)); ok || st != StateOpen {
		t.Fatalf("expected request blocked in OPEN before cooldown, got ok=%v st=%s", ok, st)
	}

	// Cooldown elapsed -> transitions to HALF_OPEN and admits up to 2 probes.
	tHalf := t0.Add(1100 * time.Millisecond)
	ok1, st1 := cb.AllowAt(tHalf)
	ok2, st2 := cb.AllowAt(tHalf)
	ok3, st3 := cb.AllowAt(tHalf)
	if !ok1 || st1 != StateHalfOpen || !ok2 || st2 != StateHalfOpen {
		t.Fatalf("expected first 2 probes admitted in HALF_OPEN, got (%v,%s) (%v,%s)", ok1, st1, ok2, st2)
	}
	if ok3 || st3 != StateHalfOpen {
		t.Fatalf("expected 3rd concurrent probe rejected while HalfOpenMaxProbes=2, got ok=%v st=%s", ok3, st3)
	}

	cb.RecordSuccessAt(tHalf)
	if snap := cb.Snapshot(tHalf); snap.State != StateHalfOpen {
		t.Fatalf("expected still HALF_OPEN after 1 probe success, got %s", snap.State)
	}
	cb.RecordSuccessAt(tHalf)
	if snap := cb.Snapshot(tHalf); snap.State != StateClosed {
		t.Fatalf("expected CLOSED after 2 probe successes, got %s", snap.State)
	}

	log := cb.AuditLog()
	if len(log) != 3 {
		t.Fatalf("expected 3 audit transitions, got %d (%+v)", len(log), log)
	}
	if log[0].From != StateClosed || log[0].To != StateOpen {
		t.Fatalf("unexpected transition 0: %+v", log[0])
	}
	if log[1].From != StateOpen || log[1].To != StateHalfOpen {
		t.Fatalf("unexpected transition 1: %+v", log[1])
	}
	if log[2].From != StateHalfOpen || log[2].To != StateClosed {
		t.Fatalf("unexpected transition 2: %+v", log[2])
	}
}

func TestCircuitBreakerHalfOpenProbeFailure(t *testing.T) {
	cb := New("edge-ap-west-1", Config{
		FailureThreshold:  2,
		CooldownMs:        500,
		HalfOpenMaxProbes: 2,
	})
	t0 := time.Unix(1700000000, 0)
	cb.RecordFailureAt(t0, "err")
	cb.RecordFailureAt(t0, "err")

	tHalf := t0.Add(600 * time.Millisecond)
	ok, st := cb.AllowAt(tHalf)
	if !ok || st != StateHalfOpen {
		t.Fatalf("expected HALF_OPEN probe, got ok=%v st=%s", ok, st)
	}

	cb.RecordFailureAt(tHalf, "timeout")
	snap := cb.Snapshot(tHalf)
	if snap.State != StateOpen || snap.TotalTrips != 2 {
		t.Fatalf("expected immediate re-trip to OPEN with TotalTrips=2, got %+v", snap)
	}
}

func TestCircuitBreakerConcurrency(t *testing.T) {
	cb := New("edge-concurrent", Config{
		FailureThreshold:  5,
		CooldownMs:        200,
		HalfOpenMaxProbes: 2,
	})

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				ok, _ := cb.Allow()
				if ok {
					if (id+i)%4 == 0 {
						cb.RecordFailure("err")
					} else {
						cb.RecordSuccess()
					}
				}
				_ = cb.Snapshot(time.Now())
				_ = cb.AuditLog()
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkCircuitBreakerAllow(b *testing.B) {
	cb := New("bench-node", DefaultConfig())
	now := time.Now()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, _ = cb.AllowAt(now)
		}
	})
}
