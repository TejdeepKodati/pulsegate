package proxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	mrand "math/rand"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TejdeepKodati/pulsegate/internal/balancer"
	"github.com/TejdeepKodati/pulsegate/internal/breaker"
	"github.com/TejdeepKodati/pulsegate/internal/limiter"
	"github.com/TejdeepKodati/pulsegate/internal/security"
	"github.com/TejdeepKodati/pulsegate/internal/telemetry"
)

const EngineVersion = "1.4.0"

// PolicySnapshot represents the live control-plane configuration.
type PolicySnapshot struct {
	ClusterPreset      string                    `json:"clusterPreset"`
	Algorithm          limiter.Algorithm         `json:"algorithm"`
	Capacity           int                       `json:"capacity"`
	RefillRate         float64                   `json:"refillRate"`
	WindowMs           int64                     `json:"windowMs"`
	LBAlgorithm        balancer.Algorithm        `json:"lbAlgorithm"`
	FailureThreshold   int                       `json:"failureThreshold"`
	CooldownMs         int64                     `json:"cooldownMs"`
	HalfOpenMaxProbes  int                       `json:"halfOpenMaxProbes"`
	MaxRetries         int                       `json:"maxRetries"`
	ReplayWindowSec    int64                     `json:"replayWindowSec"`
	AlertThresholds    telemetry.AlertThresholds `json:"alertThresholds"`
}

// PolicyPatch updates one or more control-plane parameters or selects a cluster preset.
type PolicyPatch struct {
	ClusterPreset     string                     `json:"clusterPreset,omitempty"`
	Algorithm         *limiter.Algorithm         `json:"algorithm,omitempty"`
	Capacity          *int                       `json:"capacity,omitempty"`
	RefillRate        *float64                   `json:"refillRate,omitempty"`
	WindowMs          *int64                     `json:"windowMs,omitempty"`
	LBAlgorithm       *balancer.Algorithm        `json:"lbAlgorithm,omitempty"`
	FailureThreshold  *int                       `json:"failureThreshold,omitempty"`
	CooldownMs        *int64                     `json:"cooldownMs,omitempty"`
	HalfOpenMaxProbes *int                       `json:"halfOpenMaxProbes,omitempty"`
	MaxRetries        *int                       `json:"maxRetries,omitempty"`
	ReplayWindowSec   *int64                     `json:"replayWindowSec,omitempty"`
	AlertThresholds   *telemetry.AlertThresholds `json:"alertThresholds,omitempty"`
	ResetLimiter      bool                       `json:"resetLimiter,omitempty"`
}

// UpstreamOverride synchronizes upstream state from stateless clients (e.g. Vercel UI).
type UpstreamOverride struct {
	ID            string         `json:"id"`
	Weight        *int           `json:"weight,omitempty"`
	FaultRate     *float64       `json:"faultRate,omitempty"`
	ForcedDown    *bool          `json:"forcedDown,omitempty"`
	BaseLatencyMs *float64       `json:"baseLatencyMs,omitempty"`
	CircuitState  *breaker.State `json:"circuitState,omitempty"`
}

// SimulateRequest triggers a traffic burst through the real Go gateway pipeline.
type SimulateRequest struct {
	Count     int                `json:"count"`
	ClientKey string             `json:"clientKey,omitempty"`
	Method    string             `json:"method,omitempty"`
	Path      string             `json:"path,omitempty"`
	Policy    *PolicyPatch       `json:"policy,omitempty"`
	Upstreams []UpstreamOverride `json:"upstreams,omitempty"`
}

// BatchOutcomes counts status categories emitted by a simulated burst.
type BatchOutcomes struct {
	OK2xx        int `json:"ok2xx"`
	Throttled429 int `json:"throttled429"`
	Failed5xx    int `json:"failed5xx"`
}

// SimulateResponse returns burst statistics, generated traces, and updated engine state.
type SimulateResponse struct {
	SimulatedCount int                     `json:"simulatedCount"`
	Outcomes       BatchOutcomes           `json:"outcomes"`
	BatchTraces    []telemetry.TraceRecord `json:"batchTraces"`
	State          StateSnapshot           `json:"state"`
}

// UpstreamToggleRequest triggers fault injection, recovery, circuit trip/reset, or parameter update.
type UpstreamToggleRequest struct {
	ID            string             `json:"id"`
	Action        string             `json:"action"` // inject_fault, recover, trip_circuit, reset_circuit, probe, set_weight, set_fault_rate
	FaultRate     *float64           `json:"faultRate,omitempty"`
	Weight        *int               `json:"weight,omitempty"`
	TripCircuit   *bool              `json:"tripCircuit,omitempty"`
	Policy        *PolicyPatch       `json:"policy,omitempty"`
	Upstreams     []UpstreamOverride `json:"upstreams,omitempty"`
}

// StateSnapshot is the complete control-plane state consumed by the UI.
type StateSnapshot struct {
	Service        string                    `json:"service"`
	Version        string                    `json:"version"`
	UptimeSeconds  int64                     `json:"uptimeSeconds"`
	Timestamp      time.Time                 `json:"timestamp"`
	GlobalCircuit  breaker.State             `json:"globalCircuit"`
	Policy         PolicySnapshot            `json:"policy"`
	Limiter        limiter.Stats             `json:"limiter"`
	Upstreams      []balancer.NodeSnapshot   `json:"upstreams"`
	Traces         []telemetry.TraceRecord   `json:"traces"`
	Percentiles    telemetry.Percentiles     `json:"percentiles"`
	MetricsSummary telemetry.MetricsSummary  `json:"metricsSummary"`
	Alerts         []telemetry.AlertStatus   `json:"alerts"`
	AuditLog       []breaker.TransitionEvent `json:"auditLog"`
	PrometheusText string                    `json:"prometheusText"`
}

// EngineOptions configures a PulseGate Engine instance.
type EngineOptions struct {
	Nodes       []balancer.NodeConfig
	SeedWarmup  bool
	HTTPTimeout time.Duration
}

// Engine coordinates rate limiting, circuit breaking, load balancing, HMAC security, and telemetry.
type Engine struct {
	startedAt time.Time
	mu        sync.RWMutex
	policy    PolicySnapshot
	limiter   *limiter.ShardedLimiter
	balancer  *balancer.Balancer
	telemetry *telemetry.Store
	httpCli   *http.Client
	rngMu     sync.Mutex
	rng       *mrand.Rand
	seq       atomic.Uint64
	defaults  map[string]balancer.NodeConfig
}

// DefaultNodes returns the 3 standard edge upstream nodes.
func DefaultNodes() []balancer.NodeConfig {
	return []balancer.NodeConfig{
		{
			ID:            "edge-ap-south-1",
			Region:        "ap-south-1a",
			TargetURL:     "sim://edge-ap-south-1",
			Weight:        50,
			BaseLatencyMs: 24,
			FaultRate:     0.01,
		},
		{
			ID:            "edge-ap-south-2",
			Region:        "ap-south-1b",
			TargetURL:     "sim://edge-ap-south-2",
			Weight:        35,
			BaseLatencyMs: 38,
			FaultRate:     0.02,
		},
		{
			ID:            "edge-ap-west-1",
			Region:        "ap-west-1a",
			TargetURL:     "sim://edge-ap-west-1",
			Weight:        15,
			BaseLatencyMs: 62,
			FaultRate:     0.03,
		},
	}
}

// NewDefaultEngine builds an Engine with standard edge topology and initial warmup telemetry.
func NewDefaultEngine() *Engine {
	return NewEngine(EngineOptions{
		Nodes:      DefaultNodes(),
		SeedWarmup: true,
	})
}

// NewEngine constructs a configured Engine instance.
func NewEngine(opts EngineOptions) *Engine {
	nodes := opts.Nodes
	if len(nodes) == 0 {
		nodes = DefaultNodes()
	}
	defaults := make(map[string]balancer.NodeConfig, len(nodes))
	for _, n := range nodes {
		defaults[n.ID] = n
	}

	timeout := opts.HTTPTimeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}

	limCfg := limiter.DefaultConfig()
	brCfg := breaker.DefaultConfig()
	alertCfg := telemetry.DefaultAlertThresholds()

	policy := PolicySnapshot{
		ClusterPreset:     "balanced_edge",
		Algorithm:         limCfg.Algorithm,
		Capacity:          limCfg.Capacity,
		RefillRate:        limCfg.RefillRate,
		WindowMs:          limCfg.WindowMs,
		LBAlgorithm:       balancer.AlgorithmEWMA,
		FailureThreshold:  brCfg.FailureThreshold,
		CooldownMs:        brCfg.CooldownMs,
		HalfOpenMaxProbes: brCfg.HalfOpenMaxProbes,
		MaxRetries:        2,
		ReplayWindowSec:   security.DefaultReplayWindowSec,
		AlertThresholds:   alertCfg,
	}

	eng := &Engine{
		startedAt: time.Now(),
		policy:    policy,
		limiter:   limiter.New(limCfg),
		balancer:  balancer.New(policy.LBAlgorithm, nodes, brCfg),
		telemetry: telemetry.NewStore(256),
		httpCli:   &http.Client{Timeout: timeout},
		rng:       mrand.New(mrand.NewSource(time.Now().UnixNano())),
		defaults:  defaults,
	}

	if opts.SeedWarmup {
		eng.seedInitialTraffic()
	}
	return eng
}

func (e *Engine) seedInitialTraffic() {
	now := time.Now()
	// Run 14 realistic baseline requests spaced over the last 7 seconds so the
	// console initializes with live latency quantiles while preserving ample token capacity.
	paths := []string{"/proxy/v1/orders", "/proxy/v1/sessions", "/proxy/v1/catalog", "/proxy/v1/billing"}
	for i := 0; i < 14; i++ {
		ts := now.Add(-time.Duration(14-i) * 450 * time.Millisecond)
		key := fmt.Sprintf("client:seed-%02d", i%3)
		e.executeSimulatedOne(context.Background(), key, http.MethodGet, paths[i%len(paths)], ts)
	}
}

// ApplyPolicy applies a preset or partial configuration patch safely.
func (e *Engine) ApplyPolicy(patch PolicyPatch, now time.Time) PolicySnapshot {
	e.mu.Lock()
	pol := e.policy

	if patch.ClusterPreset != "" {
		pol.ClusterPreset = patch.ClusterPreset
		switch patch.ClusterPreset {
		case "burst_guard":
			pol.Algorithm = limiter.AlgorithmSlidingWindow
			pol.Capacity = 15
			pol.WindowMs = 2000
			pol.RefillRate = 6
			pol.LBAlgorithm = balancer.AlgorithmEWMA
			pol.FailureThreshold = 4
			pol.CooldownMs = 8000
			pol.HalfOpenMaxProbes = 2
		case "strict_mesh":
			pol.Algorithm = limiter.AlgorithmTokenBucket
			pol.Capacity = 12
			pol.RefillRate = 4
			pol.WindowMs = 2000
			pol.LBAlgorithm = balancer.AlgorithmWeightedRoundRobin
			pol.FailureThreshold = 2
			pol.CooldownMs = 10000
			pol.HalfOpenMaxProbes = 2
		case "balanced_edge":
			pol.Algorithm = limiter.AlgorithmTokenBucket
			pol.Capacity = 25
			pol.RefillRate = 8
			pol.WindowMs = 2000
			pol.LBAlgorithm = balancer.AlgorithmEWMA
			pol.FailureThreshold = 4
			pol.CooldownMs = 8000
			pol.HalfOpenMaxProbes = 2
		}
	}

	if patch.Algorithm != nil {
		if *patch.Algorithm == limiter.AlgorithmSlidingWindow {
			pol.Algorithm = limiter.AlgorithmSlidingWindow
		} else {
			pol.Algorithm = limiter.AlgorithmTokenBucket
		}
		if patch.ClusterPreset == "" {
			pol.ClusterPreset = "custom"
		}
	}
	if patch.Capacity != nil && *patch.Capacity >= 1 && *patch.Capacity <= 1000 {
		pol.Capacity = *patch.Capacity
		if patch.ClusterPreset == "" {
			pol.ClusterPreset = "custom"
		}
	}
	if patch.RefillRate != nil && *patch.RefillRate > 0 && *patch.RefillRate <= 500 {
		pol.RefillRate = *patch.RefillRate
		if patch.ClusterPreset == "" {
			pol.ClusterPreset = "custom"
		}
	}
	if patch.WindowMs != nil && *patch.WindowMs >= 200 && *patch.WindowMs <= 60000 {
		pol.WindowMs = *patch.WindowMs
		if patch.ClusterPreset == "" {
			pol.ClusterPreset = "custom"
		}
	}
	if patch.LBAlgorithm != nil {
		if *patch.LBAlgorithm == balancer.AlgorithmWeightedRoundRobin {
			pol.LBAlgorithm = balancer.AlgorithmWeightedRoundRobin
		} else {
			pol.LBAlgorithm = balancer.AlgorithmEWMA
		}
	}
	if patch.FailureThreshold != nil && *patch.FailureThreshold >= 1 && *patch.FailureThreshold <= 20 {
		pol.FailureThreshold = *patch.FailureThreshold
	}
	if patch.CooldownMs != nil && *patch.CooldownMs >= 500 && *patch.CooldownMs <= 120000 {
		pol.CooldownMs = *patch.CooldownMs
	}
	if patch.HalfOpenMaxProbes != nil && *patch.HalfOpenMaxProbes >= 1 && *patch.HalfOpenMaxProbes <= 10 {
		pol.HalfOpenMaxProbes = *patch.HalfOpenMaxProbes
	}
	if patch.MaxRetries != nil && *patch.MaxRetries >= 0 && *patch.MaxRetries <= 5 {
		pol.MaxRetries = *patch.MaxRetries
	}
	if patch.ReplayWindowSec != nil && *patch.ReplayWindowSec >= 10 && *patch.ReplayWindowSec <= 3600 {
		pol.ReplayWindowSec = *patch.ReplayWindowSec
	}
	if patch.AlertThresholds != nil {
		pol.AlertThresholds = e.telemetry.SetThresholds(*patch.AlertThresholds)
	}

	e.policy = pol
	e.mu.Unlock()

	if patch.ResetLimiter {
		e.limiter.Reset()
	}

	e.limiter.UpdateConfig(limiter.Config{
		Algorithm:  pol.Algorithm,
		Capacity:   pol.Capacity,
		RefillRate: pol.RefillRate,
		WindowMs:   pol.WindowMs,
	})
	e.balancer.SetAlgorithm(pol.LBAlgorithm)
	e.balancer.UpdateBreakerConfig(breaker.Config{
		FailureThreshold:  pol.FailureThreshold,
		CooldownMs:        pol.CooldownMs,
		HalfOpenMaxProbes: pol.HalfOpenMaxProbes,
	})

	_ = now
	return pol
}

// ApplyUpstreams synchronizes upstream node parameters from client snapshots.
func (e *Engine) ApplyUpstreams(overrides []UpstreamOverride, now time.Time) {
	for _, ov := range overrides {
		if ov.ID == "" {
			continue
		}
		e.balancer.ConfigureNode(ov.ID, ov.Weight, ov.FaultRate, ov.ForcedDown, ov.BaseLatencyMs, ov.CircuitState, now)
	}
}

// ToggleUpstream executes an upstream lifecycle or fault action.
func (e *Engine) ToggleUpstream(ctx context.Context, req UpstreamToggleRequest) (StateSnapshot, bool) {
	now := time.Now()
	if req.Policy != nil {
		e.ApplyPolicy(*req.Policy, now)
	}
	if len(req.Upstreams) > 0 {
		e.ApplyUpstreams(req.Upstreams, now)
	}

	var ok bool
	switch req.Action {
	case "inject_fault":
		fr := 0.95
		if req.FaultRate != nil {
			fr = *req.FaultRate
		}
		trip := false
		if req.TripCircuit != nil {
			trip = *req.TripCircuit
		}
		ok = e.balancer.InjectFault(req.ID, fr, trip, now)
	case "recover":
		defFault := 0.02
		if d, exists := e.defaults[req.ID]; exists {
			defFault = d.FaultRate
		}
		ok = e.balancer.RecoverNode(req.ID, defFault, now)
	case "trip_circuit":
		ok = e.balancer.TripCircuit(req.ID, now)
	case "reset_circuit":
		ok = e.balancer.ResetCircuit(req.ID, now)
	case "probe":
		res := e.balancer.ProbeNode(ctx, req.ID, e.httpCli, now)
		ok = res.Reason != "unknown_node"
	case "set_weight":
		ok = e.balancer.ConfigureNode(req.ID, req.Weight, nil, nil, nil, nil, now)
	case "set_fault_rate":
		ok = e.balancer.ConfigureNode(req.ID, nil, req.FaultRate, nil, nil, nil, now)
	default:
		ok = false
	}

	return e.Snapshot(now), ok
}

// SimulateBurst drives N requests through the real limiter, balancer, circuit breaker, and telemetry pipeline.
func (e *Engine) SimulateBurst(ctx context.Context, req SimulateRequest) SimulateResponse {
	now := time.Now()
	if req.Policy != nil {
		e.ApplyPolicy(*req.Policy, now)
	}
	if len(req.Upstreams) > 0 {
		e.ApplyUpstreams(req.Upstreams, now)
	}

	count := req.Count
	if count < 1 {
		count = 10
	}
	if count > 200 {
		count = 200
	}
	clientKey := strings.TrimSpace(req.ClientKey)
	if clientKey == "" {
		clientKey = "client:ops-probe-01"
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodPost
	}
	path := strings.TrimSpace(req.Path)
	if path == "" {
		path = "/proxy/v1/orders"
	}

	batchTraces := make([]telemetry.TraceRecord, 0, count)
	var outcomes BatchOutcomes

	for i := 0; i < count; i++ {
		ts := now.Add(time.Duration(i) * 5 * time.Millisecond)
		rec := e.executeSimulatedOne(ctx, clientKey, method, path, ts)
		batchTraces = append(batchTraces, rec)
		switch {
		case rec.StatusCode >= 200 && rec.StatusCode < 300:
			outcomes.OK2xx++
		case rec.StatusCode == http.StatusTooManyRequests:
			outcomes.Throttled429++
		default:
			outcomes.Failed5xx++
		}
	}

	return SimulateResponse{
		SimulatedCount: count,
		Outcomes:       outcomes,
		BatchTraces:    batchTraces,
		State:          e.Snapshot(time.Now()),
	}
}

func (e *Engine) executeSimulatedOne(ctx context.Context, clientKey, method, path string, ts time.Time) telemetry.TraceRecord {
	limDec := e.limiter.AllowAt(clientKey, ts)
	traceID := e.nextTraceID()

	if !limDec.Allowed {
		rec := telemetry.TraceRecord{
			ID:               traceID,
			Timestamp:        ts,
			Method:           method,
			Path:             path,
			ClientKey:        clientKey,
			UpstreamID:       "gateway-limiter",
			StatusCode:       http.StatusTooManyRequests,
			LatencyMs:        e.jitterMs(1.4, 0.4),
			LimiterDecision:  "THROTTLE_429",
			LimiterAlgorithm: string(limDec.Algorithm),
			CircuitState:     "N/A",
			Retries:          0,
			HMACVerified:     true,
		}
		e.telemetry.Record(rec)
		return rec
	}

	e.mu.RLock()
	maxRetries := e.policy.MaxRetries
	e.mu.RUnlock()

	retryCfg := balancer.RetryConfig{
		MaxRetries:    maxRetries,
		BaseBackoffMs: 20,
		MaxBackoffMs:  200,
		SleepBackoff:  false,
	}

	outcome := e.balancer.ExecuteWithRetry(ctx, retryCfg, ts, func(node balancer.SnapshotInfo, attempt int) balancer.AttemptResult {
		if strings.HasPrefix(node.TargetURL, "http://") || strings.HasPrefix(node.TargetURL, "https://") {
			return e.callRealHTTPUpstream(ctx, node, method, path, nil, nil)
		}
		return e.evaluateVirtualUpstream(node)
	})

	rec := telemetry.TraceRecord{
		ID:               traceID,
		Timestamp:        ts,
		Method:           method,
		Path:             path,
		ClientKey:        clientKey,
		UpstreamID:       outcome.UpstreamID,
		StatusCode:       outcome.FinalStatus,
		LatencyMs:        outcome.TotalLatencyMs,
		LimiterDecision:  "ALLOW",
		LimiterAlgorithm: string(limDec.Algorithm),
		CircuitState:     string(outcome.CircuitState),
		Retries:          outcome.Retries,
		HMACVerified:     true,
	}
	e.telemetry.Record(rec)
	return rec
}

func (e *Engine) evaluateVirtualUpstream(node balancer.SnapshotInfo) balancer.AttemptResult {
	e.rngMu.Lock()
	roll := e.rng.Float64()
	jitter := (e.rng.Float64() - 0.35) * (node.BaseLatencyMs * 0.45)
	e.rngMu.Unlock()

	lat := node.BaseLatencyMs + jitter
	if lat < 3 {
		lat = 3
	}

	if node.ForcedDown || roll < node.FaultRate {
		return balancer.AttemptResult{
			Success:    false,
			StatusCode: http.StatusBadGateway,
			LatencyMs:  round2(lat*1.4 + 8),
			ErrReason:  "502_upstream_error",
		}
	}

	return balancer.AttemptResult{
		Success:    true,
		StatusCode: http.StatusOK,
		LatencyMs:  round2(lat),
	}
}

func (e *Engine) callRealHTTPUpstream(ctx context.Context, node balancer.SnapshotInfo, method, path string, body []byte, hdrs http.Header) balancer.AttemptResult {
	target := strings.TrimRight(node.TargetURL, "/") + path
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bodyReader)
	if err != nil {
		return balancer.AttemptResult{Success: false, StatusCode: http.StatusBadGateway, LatencyMs: 1, ErrReason: "invalid_target_url"}
	}
	for k, vals := range hdrs {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	start := time.Now()
	resp, err := e.httpCli.Do(req)
	lat := float64(time.Since(start).Microseconds()) / 1000.0
	if err != nil {
		return balancer.AttemptResult{Success: false, StatusCode: http.StatusBadGateway, LatencyMs: round2(lat), ErrReason: err.Error()}
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 500 {
		return balancer.AttemptResult{Success: false, StatusCode: resp.StatusCode, LatencyMs: round2(lat), ErrReason: fmt.Sprintf("http_%d", resp.StatusCode)}
	}
	return balancer.AttemptResult{Success: true, StatusCode: resp.StatusCode, LatencyMs: round2(lat)}
}

// ServeReverseProxy handles live HTTP gateway proxying through rate limiting, HMAC verification, and retries.
func (e *Engine) ServeReverseProxy(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	clientKey := strings.TrimSpace(r.Header.Get("X-Pulse-Client-Key"))
	if clientKey == "" {
		clientKey = strings.Split(r.RemoteAddr, ":")[0]
		if clientKey == "" {
			clientKey = "proxy-client"
		}
	}

	limDec := e.limiter.AllowAt(clientKey, now)
	w.Header().Set("X-RateLimit-Algorithm", string(limDec.Algorithm))
	w.Header().Set("X-RateLimit-Limit", fmt.Sprintf("%d", limDec.Limit))
	w.Header().Set("X-RateLimit-Remaining", fmt.Sprintf("%d", limDec.Remaining))

	traceID := e.nextTraceID()
	w.Header().Set("X-Pulse-Trace-Id", traceID)

	if !limDec.Allowed {
		retrySec := int(math.Ceil(float64(limDec.RetryAfterMs) / 1000.0))
		if retrySec < 1 {
			retrySec = 1
		}
		w.Header().Set("Retry-After", fmt.Sprintf("%d", retrySec))
		e.telemetry.Record(telemetry.TraceRecord{
			ID:               traceID,
			Timestamp:        now,
			Method:           r.Method,
			Path:             r.URL.Path,
			ClientKey:        clientKey,
			UpstreamID:       "gateway-limiter",
			StatusCode:       http.StatusTooManyRequests,
			LatencyMs:        1.2,
			LimiterDecision:  "THROTTLE_429",
			LimiterAlgorithm: string(limDec.Algorithm),
			CircuitState:     "N/A",
		})
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":        "rate_limit_exceeded",
			"retryAfterMs": limDec.RetryAfterMs,
			"traceId":      traceID,
		})
		return
	}

	bodyBytes, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	hmacVerified := false
	if sig := r.Header.Get(security.HeaderSignature); sig != "" {
		secret := r.Header.Get("X-Pulse-Test-Secret")
		if secret == "" {
			secret = "pg_demo_signing_key_9f8e7d"
		}
		e.mu.RLock()
		win := time.Duration(e.policy.ReplayWindowSec) * time.Second
		e.mu.RUnlock()
		res := security.VerifyRequest(secret, r.Method, r.URL.Path, bodyBytes, sig, r.Header.Get(security.HeaderTimestamp), win, now)
		if !res.Valid {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":   res.Reason,
				"traceId": traceID,
			})
			return
		}
		hmacVerified = true
	}

	e.mu.RLock()
	maxRetries := e.policy.MaxRetries
	e.mu.RUnlock()

	var capturedBody []byte
	var capturedHeaders http.Header
	var capturedStatus int

	outcome := e.balancer.ExecuteWithRetry(r.Context(), balancer.RetryConfig{
		MaxRetries:    maxRetries,
		BaseBackoffMs: 25,
		MaxBackoffMs:  300,
		SleepBackoff:  true,
	}, now, func(node balancer.SnapshotInfo, attempt int) balancer.AttemptResult {
		if strings.HasPrefix(node.TargetURL, "http://") || strings.HasPrefix(node.TargetURL, "https://") {
			parsed, err := url.Parse(node.TargetURL)
			if err != nil {
				return balancer.AttemptResult{Success: false, StatusCode: http.StatusBadGateway, LatencyMs: 1, ErrReason: "bad_upstream_url"}
			}
			rec := &bufferResponseWriter{header: make(http.Header)}
			proxyReq := r.Clone(r.Context())
			proxyReq.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			proxyReq.ContentLength = int64(len(bodyBytes))

			rp := httputil.NewSingleHostReverseProxy(parsed)
			rp.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, err error) {
				rw.WriteHeader(http.StatusBadGateway)
			}
			start := time.Now()
			rp.ServeHTTP(rec, proxyReq)
			lat := float64(time.Since(start).Microseconds()) / 1000.0
			if rec.status == 0 {
				rec.status = http.StatusOK
			}
			if rec.status >= 500 {
				return balancer.AttemptResult{Success: false, StatusCode: rec.status, LatencyMs: round2(lat), ErrReason: fmt.Sprintf("http_%d", rec.status)}
			}
			capturedBody = rec.body.Bytes()
			capturedHeaders = rec.header
			capturedStatus = rec.status
			return balancer.AttemptResult{Success: true, StatusCode: rec.status, LatencyMs: round2(lat)}
		}
		sim := e.evaluateVirtualUpstream(node)
		if sim.Success {
			capturedStatus = sim.StatusCode
		}
		return sim
	})

	e.telemetry.Record(telemetry.TraceRecord{
		ID:               traceID,
		Timestamp:        now,
		Method:           r.Method,
		Path:             r.URL.Path,
		ClientKey:        clientKey,
		UpstreamID:       outcome.UpstreamID,
		StatusCode:       outcome.FinalStatus,
		LatencyMs:        outcome.TotalLatencyMs,
		LimiterDecision:  "ALLOW",
		LimiterAlgorithm: string(limDec.Algorithm),
		CircuitState:     string(outcome.CircuitState),
		Retries:          outcome.Retries,
		HMACVerified:     hmacVerified,
	})

	w.Header().Set("X-Pulse-Upstream", outcome.UpstreamID)
	w.Header().Set("X-Pulse-Latency-Ms", fmt.Sprintf("%.2f", outcome.TotalLatencyMs))
	if capturedHeaders != nil {
		for k, vals := range capturedHeaders {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
	}

	if outcome.Success && len(capturedBody) > 0 {
		w.WriteHeader(capturedStatus)
		_, _ = w.Write(capturedBody)
		return
	}
	if outcome.Success {
		writeJSON(w, outcome.FinalStatus, map[string]any{
			"ok":         true,
			"traceId":    traceID,
			"upstreamId": outcome.UpstreamID,
			"latencyMs":  outcome.TotalLatencyMs,
			"retries":    outcome.Retries,
		})
		return
	}
	writeJSON(w, outcome.FinalStatus, map[string]any{
		"ok":         false,
		"error":      "upstream_unavailable",
		"traceId":    traceID,
		"upstreamId": outcome.UpstreamID,
		"retries":    outcome.Retries,
	})
}

type bufferResponseWriter struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (b *bufferResponseWriter) Header() http.Header         { return b.header }
func (b *bufferResponseWriter) WriteHeader(statusCode int)  { b.status = statusCode }
func (b *bufferResponseWriter) Write(p []byte) (int, error) { return b.body.Write(p) }

// Reset clears traces, limiter buckets, and resets upstream stats.
func (e *Engine) Reset() StateSnapshot {
	now := time.Now()
	e.limiter.Reset()
	e.balancer.ResetStats(now)
	e.telemetry.Reset()
	return e.Snapshot(now)
}

// Snapshot collects the complete real-time state of the gateway engine.
func (e *Engine) Snapshot(now time.Time) StateSnapshot {
	e.mu.RLock()
	pol := e.policy
	e.mu.RUnlock()

	limStats := e.limiter.Stats(now)
	upstreams := e.balancer.Snapshots(now)
	traces := e.telemetry.Traces(120)
	pct := e.telemetry.Percentiles()
	sum := e.telemetry.Summary(now)
	alerts := e.telemetry.EvaluateAlerts(upstreams, now)
	auditLog := e.balancer.AuditLog()
	promText := e.telemetry.FormatPrometheus(limStats, upstreams, now)

	globalCircuit := breaker.StateClosed
	openCount := 0
	halfOpenCount := 0
	for _, u := range upstreams {
		switch u.Breaker.State {
		case breaker.StateOpen:
			openCount++
		case breaker.StateHalfOpen:
			halfOpenCount++
		}
	}
	if openCount > 0 {
		globalCircuit = breaker.StateOpen
	} else if halfOpenCount > 0 {
		globalCircuit = breaker.StateHalfOpen
	}

	return StateSnapshot{
		Service:        "pulsegate",
		Version:        EngineVersion,
		UptimeSeconds:  int64(now.Sub(e.startedAt).Seconds()),
		Timestamp:      now.UTC(),
		GlobalCircuit:  globalCircuit,
		Policy:         pol,
		Limiter:        limStats,
		Upstreams:      upstreams,
		Traces:         traces,
		Percentiles:    pct,
		MetricsSummary: sum,
		Alerts:         alerts,
		AuditLog:       auditLog,
		PrometheusText: promText,
	}
}

// PrometheusMetrics returns raw Prometheus exposition text.
func (e *Engine) PrometheusMetrics(now time.Time) string {
	limStats := e.limiter.Stats(now)
	upstreams := e.balancer.Snapshots(now)
	return e.telemetry.FormatPrometheus(limStats, upstreams, now)
}

func (e *Engine) nextTraceID() string {
	seq := e.seq.Add(1)
	var b [3]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("tr-%04d-%s", seq%10000, hex.EncodeToString(b[:]))
}

func (e *Engine) jitterMs(base, spread float64) float64 {
	e.rngMu.Lock()
	v := base + e.rng.Float64()*spread
	e.rngMu.Unlock()
	return round2(v)
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
