package telemetry

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TejdeepKodati/pulsegate/internal/balancer"
	"github.com/TejdeepKodati/pulsegate/internal/breaker"
	"github.com/TejdeepKodati/pulsegate/internal/limiter"
)

func TestRingBufferWrapAndPercentiles(t *testing.T) {
	store := NewStore(20)
	base := time.Now()

	// Insert 30 records (1..30ms); buffer retains newest 20 (11..30ms).
	for i := 1; i <= 30; i++ {
		store.Record(TraceRecord{
			ID:         fmt.Sprintf("tr-%03d", i),
			Timestamp:  base,
			StatusCode: 200,
			LatencyMs:  float64(i),
		})
	}

	traces := store.Traces(0)
	if len(traces) != 20 {
		t.Fatalf("expected ring buffer capped at 20, got %d", len(traces))
	}
	if traces[0].ID != "tr-030" || traces[19].ID != "tr-011" {
		t.Fatalf("unexpected ring order: newest=%s oldest=%s", traces[0].ID, traces[19].ID)
	}

	pct := store.Percentiles()
	// Values 11..30 (20 items): p50 -> idx ceil(0.5*20)-1 = 9 -> 20ms, p95 -> idx 18 -> 29ms, p99 -> idx 19 -> 30ms.
	if pct.P50 != 20 || pct.P95 != 29 || pct.P99 != 30 {
		t.Fatalf("unexpected percentiles over 11..30: %+v", pct)
	}
}

func TestEvaluateAlertsAndPrometheusFormat(t *testing.T) {
	store := NewStore(64)
	now := time.Now()
	store.SetThresholds(AlertThresholds{
		P95LatencyMs:   100,
		Max5xxRatioPct: 5,
		Max429RatioPct: 20,
	})

	store.Record(TraceRecord{ID: "t1", Timestamp: now, StatusCode: 200, LatencyMs: 25})
	store.Record(TraceRecord{ID: "t2", Timestamp: now, StatusCode: 502, LatencyMs: 180})
	store.Record(TraceRecord{ID: "t3", Timestamp: now, StatusCode: 429, LatencyMs: 4})

	upstreams := []balancer.NodeSnapshot{
		{
			ID:            "edge-ap-south-1",
			Region:        "ap-south-1a",
			EWMALatencyMs: 32.5,
			TotalRequests: 2,
			TotalFailures: 1,
			Breaker: breaker.Snapshot{
				NodeID: "edge-ap-south-1",
				State:  breaker.StateOpen,
			},
		},
	}

	alerts := store.EvaluateAlerts(upstreams, now)
	if len(alerts) != 4 {
		t.Fatalf("expected 4 alert evaluations, got %d", len(alerts))
	}
	for _, a := range alerts {
		if !a.Triggered {
			t.Fatalf("expected alert %s to trigger under high error/p95/open breaker", a.ID)
		}
	}

	prom := store.FormatPrometheus(limiter.Stats{
		Algorithm:       limiter.AlgorithmTokenBucket,
		TokensAvailable: 12.5,
		UtilizationPct:  50.0,
	}, upstreams, now)

	requiredLines := []string{
		`pulsegate_requests_total{status="2xx"} 1`,
		`pulsegate_requests_total{status="429"} 1`,
		`pulsegate_requests_total{status="5xx"} 1`,
		`pulsegate_circuit_breaker_state{upstream="edge-ap-south-1"} 2`,
		`pulsegate_alert_active{rule="open_circuit_breaker",severity="critical"} 1`,
	}
	for _, expected := range requiredLines {
		if !strings.Contains(prom, expected) {
			t.Fatalf("prometheus output missing %q:\n%s", expected, prom)
		}
	}
}

func TestTelemetryConcurrency(t *testing.T) {
	store := NewStore(64)
	var wg sync.WaitGroup
	for g := 0; g < 12; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				store.Record(TraceRecord{
					ID:         fmt.Sprintf("tr-%d-%d", id, i),
					Timestamp:  time.Now(),
					StatusCode: 200,
					LatencyMs:  float64(10 + i),
				})
				if i%10 == 0 {
					_ = store.Percentiles()
					_ = store.Traces(10)
					_ = store.Summary(time.Now())
				}
			}
		}(g)
	}
	wg.Wait()
	if sum := store.Summary(time.Now()); sum.TotalRequests != 480 {
		t.Fatalf("expected 480 total requests, got %d", sum.TotalRequests)
	}
}
