package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/TejdeepKodati/pulsegate/internal/balancer"
	"github.com/TejdeepKodati/pulsegate/internal/breaker"
	"github.com/TejdeepKodati/pulsegate/internal/limiter"
	"github.com/TejdeepKodati/pulsegate/internal/security"
)

func TestSimulateBurstRateLimitingAndStatelessHydration(t *testing.T) {
	// Fresh engine with zero warmup (simulating stateless Vercel cold start).
	eng := NewEngine(EngineOptions{
		Nodes:      DefaultNodes(),
		SeedWarmup: false,
	})

	alg := limiter.AlgorithmSlidingWindow
	capVal := 8
	winVal := int64(2000)
	down := true
	fault := 1.0
	openState := breaker.StateOpen

	resp := eng.SimulateBurst(context.Background(), SimulateRequest{
		Count:     15,
		ClientKey: "client:stateless-test",
		Policy: &PolicyPatch{
			Algorithm: &alg,
			Capacity:  &capVal,
			WindowMs:  &winVal,
		},
		Upstreams: []UpstreamOverride{
			{
				ID:           "edge-ap-south-1",
				ForcedDown:   &down,
				FaultRate:    &fault,
				CircuitState: &openState,
			},
		},
	})

	if resp.SimulatedCount != 15 {
		t.Fatalf("expected simulatedCount=15, got %d", resp.SimulatedCount)
	}
	if resp.Outcomes.OK2xx+resp.Outcomes.Throttled429+resp.Outcomes.Failed5xx != 15 {
		t.Fatalf("unexpected outcome sum: %+v", resp.Outcomes)
	}
	if resp.Outcomes.Throttled429 != 7 {
		t.Fatalf("expected 7 requests throttled with capacity=8 and burst=15, got %d", resp.Outcomes.Throttled429)
	}
	// Verify edge-ap-south-1 stayed OPEN and received zero new traffic during burst.
	for _, u := range resp.State.Upstreams {
		if u.ID == "edge-ap-south-1" {
			if u.Breaker.State != breaker.StateOpen {
				t.Fatalf("expected edge-ap-south-1 OPEN, got %s", u.Breaker.State)
			}
			if u.TotalRequests != 0 {
				t.Fatalf("expected 0 requests routed to OPEN circuit node, got %d", u.TotalRequests)
			}
		}
	}
}

func TestLiveHTTPReverseProxyFailoverAndRateLimit(t *testing.T) {
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer badSrv.Close()

	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"upstream":"ok"}`))
	}))
	defer goodSrv.Close()

	eng := NewEngine(EngineOptions{
		Nodes: []balancer.NodeConfig{
			{ID: "bad-http", Region: "local-a", TargetURL: badSrv.URL, Weight: 90, BaseLatencyMs: 5},
			{ID: "good-http", Region: "local-b", TargetURL: goodSrv.URL, Weight: 10, BaseLatencyMs: 25},
		},
		SeedWarmup: false,
	})

	capVal := 2
	eng.ApplyPolicy(PolicyPatch{Capacity: &capVal}, time.Now())

	handler := NewHandler(eng, "")

	// First request signed with HMAC -> hits bad-http (faster weight), fails over to good-http -> 200 OK.
	body := []byte(`{"op":"check"}`)
	sig, ts := security.SignRequest("pg_demo_signing_key_9f8e7d", "POST", "/proxy/v1/orders", body, time.Now())
	req1 := httptest.NewRequest(http.MethodPost, "/proxy/v1/orders", bytes.NewReader(body))
	req1.Header.Set("X-Pulse-Client-Key", "proxy-tester")
	req1.Header.Set(security.HeaderSignature, sig)
	req1.Header.Set(security.HeaderTimestamp, ts)
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 after failover, got %d (%s)", rec1.Code, rec1.Body.String())
	}
	if rec1.Header().Get("X-Pulse-Upstream") != "good-http" {
		t.Fatalf("expected X-Pulse-Upstream=good-http, got %q", rec1.Header().Get("X-Pulse-Upstream"))
	}

	// Second request passes capacity=2.
	req2 := httptest.NewRequest(http.MethodGet, "/proxy/v1/orders", nil)
	req2.Header.Set("X-Pulse-Client-Key", "proxy-tester")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on 2nd request, got %d", rec2.Code)
	}

	// Third request exceeds capacity=2 -> 429 Too Many Requests.
	req3 := httptest.NewRequest(http.MethodGet, "/proxy/v1/orders", nil)
	req3.Header.Set("X-Pulse-Client-Key", "proxy-tester")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 3rd request, got %d", rec3.Code)
	}
}

func TestHandlerEndpointsEndToEnd(t *testing.T) {
	eng := NewDefaultEngine()
	h := NewHandler(eng, "")

	// 1. /api/health
	recHealth := httptest.NewRecorder()
	h.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if recHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/health, got %d", recHealth.Code)
	}

	// 2. /api/policy preset switch
	recPol := httptest.NewRecorder()
	h.ServeHTTP(recPol, httptest.NewRequest(http.MethodPost, "/api/policy", strings.NewReader(`{"clusterPreset":"strict_mesh"}`)))
	if recPol.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/policy, got %d", recPol.Code)
	}
	var snap StateSnapshot
	if err := json.Unmarshal(recPol.Body.Bytes(), &snap); err != nil {
		t.Fatalf("failed to decode state snapshot: %v", err)
	}
	if snap.Policy.ClusterPreset != "strict_mesh" || snap.Policy.Capacity != 12 {
		t.Fatalf("unexpected preset policy: %+v", snap.Policy)
	}

	// 3. /api/upstream/toggle inject_fault + trip_circuit
	recToggle := httptest.NewRecorder()
	h.ServeHTTP(recToggle, httptest.NewRequest(http.MethodPost, "/api/upstream/toggle", strings.NewReader(`{"id":"edge-ap-south-2","action":"inject_fault","tripCircuit":true}`)))
	if recToggle.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/upstream/toggle, got %d", recToggle.Code)
	}

	// 4. /api/hmac/verify sign & verify
	recSign := httptest.NewRecorder()
	h.ServeHTTP(recSign, httptest.NewRequest(http.MethodPost, "/api/hmac/verify", strings.NewReader(`{"action":"sign","secret":"k1","method":"POST","path":"/proxy/v1/orders","body":"{\"ok\":1}"}`)))
	if recSign.Code != http.StatusOK {
		t.Fatalf("expected 200 on hmac sign, got %d", recSign.Code)
	}
	var signOut map[string]any
	_ = json.Unmarshal(recSign.Body.Bytes(), &signOut)
	sig, _ := signOut["signature"].(string)
	ts, _ := signOut["timestamp"].(string)

	verifyBody, _ := json.Marshal(map[string]any{
		"action":    "verify",
		"secret":    "k1",
		"method":    "POST",
		"path":      "/proxy/v1/orders",
		"body":      `{"ok":1}`,
		"signature": sig,
		"timestamp": ts,
	})
	recVer := httptest.NewRecorder()
	h.ServeHTTP(recVer, httptest.NewRequest(http.MethodPost, "/api/hmac/verify", bytes.NewReader(verifyBody)))
	if recVer.Code != http.StatusOK {
		t.Fatalf("expected 200 on hmac verify, got %d", recVer.Code)
	}
	var verOut map[string]any
	_ = json.Unmarshal(recVer.Body.Bytes(), &verOut)
	if valid, _ := verOut["valid"].(bool); !valid {
		t.Fatalf("expected hmac verify valid=true, got %+v", verOut)
	}

	// 5. /metrics
	recMetrics := httptest.NewRecorder()
	h.ServeHTTP(recMetrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if recMetrics.Code != http.StatusOK || !strings.Contains(recMetrics.Body.String(), "pulsegate_requests_total") {
		t.Fatalf("expected valid prometheus /metrics output, got code=%d body=%s", recMetrics.Code, recMetrics.Body.String())
	}
}
