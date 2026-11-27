package balancer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/TejdeepKodati/pulsegate/internal/breaker"
)

func TestWeightedRoundRobinDistribution(t *testing.T) {
	b := New(AlgorithmWeightedRoundRobin, []NodeConfig{
		{ID: "n1", Weight: 50, BaseLatencyMs: 20},
		{ID: "n2", Weight: 30, BaseLatencyMs: 20},
		{ID: "n3", Weight: 20, BaseLatencyMs: 20},
	}, breaker.DefaultConfig())

	counts := map[string]int{}
	now := time.Now()
	for i := 0; i < 100; i++ {
		info, ok := b.Select(now, nil)
		if !ok {
			t.Fatal("expected node selection to succeed")
		}
		counts[info.ID]++
		b.Complete(info.ID, 20, true, "", now)
	}

	if counts["n1"] != 50 || counts["n2"] != 30 || counts["n3"] != 20 {
		t.Fatalf("expected 50/30/20 distribution, got %+v", counts)
	}
}

func TestEWMALatencyAwarePreference(t *testing.T) {
	b := New(AlgorithmEWMA, []NodeConfig{
		{ID: "fast", Weight: 50, BaseLatencyMs: 12},
		{ID: "slow", Weight: 50, BaseLatencyMs: 95},
	}, breaker.DefaultConfig())

	now := time.Now()
	fastHits := 0
	for i := 0; i < 20; i++ {
		info, ok := b.Select(now, nil)
		if !ok {
			t.Fatal("expected selection")
		}
		if info.ID == "fast" {
			fastHits++
		}
		b.Complete(info.ID, info.BaseLatencyMs, true, "", now)
	}

	if fastHits != 20 {
		t.Fatalf("expected EWMA to prefer fast node all 20 times when idle, got %d", fastHits)
	}
}

func TestExecuteWithRetryFailoverAndBreakerTrip(t *testing.T) {
	b := New(AlgorithmEWMA, []NodeConfig{
		{ID: "primary", Weight: 80, BaseLatencyMs: 10},
		{ID: "secondary", Weight: 40, BaseLatencyMs: 45},
	}, breaker.Config{
		FailureThreshold:  2,
		CooldownMs:        5000,
		HalfOpenMaxProbes: 1,
	})

	now := time.Now()
	retryCfg := RetryConfig{
		MaxRetries:    1,
		BaseBackoffMs: 10,
		MaxBackoffMs:  100,
		SleepBackoff:  false,
	}

	// Simulate primary failing repeatedly; retry must seamlessly fail over to secondary.
	for i := 0; i < 3; i++ {
		out := b.ExecuteWithRetry(context.Background(), retryCfg, now, func(node SnapshotInfo, attempt int) AttemptResult {
			if node.ID == "primary" {
				return AttemptResult{Success: false, StatusCode: 502, LatencyMs: 15, ErrReason: "502_bad_gateway"}
			}
			return AttemptResult{Success: true, StatusCode: 200, LatencyMs: 40}
		})
		if !out.Success || out.UpstreamID != "secondary" {
			t.Fatalf("iteration %d expected failover to secondary, got %+v", i, out)
		}
	}

	// Verify primary breaker tripped to OPEN after 2 failures.
	snaps := b.Snapshots(now)
	for _, s := range snaps {
		if s.ID == "primary" && s.Breaker.State != breaker.StateOpen {
			t.Fatalf("expected primary breaker OPEN, got %s", s.Breaker.State)
		}
	}
}

func TestActiveHTTPProbe(t *testing.T) {
	healthySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer healthySrv.Close()

	downSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer downSrv.Close()

	b := New(AlgorithmEWMA, []NodeConfig{
		{ID: "http-ok", TargetURL: healthySrv.URL, Weight: 50, BaseLatencyMs: 10},
		{ID: "http-bad", TargetURL: downSrv.URL, Weight: 50, BaseLatencyMs: 10},
	}, breaker.DefaultConfig())

	now := time.Now()
	resOK := b.ProbeNode(context.Background(), "http-ok", healthySrv.Client(), now)
	if !resOK.Healthy {
		t.Fatalf("expected http-ok probe healthy, got %+v", resOK)
	}
	resBad := b.ProbeNode(context.Background(), "http-bad", downSrv.Client(), now)
	if resBad.Healthy {
		t.Fatalf("expected http-bad probe unhealthy, got %+v", resBad)
	}
}

func BenchmarkBalancerSelectEWMA(b *testing.B) {
	lb := New(AlgorithmEWMA, []NodeConfig{
		{ID: "n1", Weight: 50, BaseLatencyMs: 22},
		{ID: "n2", Weight: 35, BaseLatencyMs: 36},
		{ID: "n3", Weight: 15, BaseLatencyMs: 60},
	}, breaker.DefaultConfig())
	now := time.Now()
	for i := 0; i < b.N; i++ {
		info, ok := lb.Select(now, nil)
		if ok {
			lb.Complete(info.ID, info.BaseLatencyMs, true, "", now)
		}
	}
}
