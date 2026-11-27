package balancer

import (
	"context"
	"math"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/TejdeepKodati/pulsegate/internal/breaker"
)

// Algorithm determines how eligible upstreams are chosen.
type Algorithm string

const (
	AlgorithmEWMA               Algorithm = "ewma"
	AlgorithmWeightedRoundRobin Algorithm = "weighted_round_robin"
)

// NodeConfig defines initial settings for an upstream node.
type NodeConfig struct {
	ID            string  `json:"id"`
	Region        string  `json:"region"`
	TargetURL     string  `json:"targetUrl"`
	Weight        int     `json:"weight"`
	BaseLatencyMs float64 `json:"baseLatencyMs"`
	FaultRate     float64 `json:"faultRate"`
	ForcedDown    bool    `json:"forcedDown"`
}

// NodeSnapshot is a JSON-safe telemetry view of an upstream node.
type NodeSnapshot struct {
	ID             string           `json:"id"`
	Region         string           `json:"region"`
	TargetURL      string           `json:"targetUrl"`
	Weight         int              `json:"weight"`
	BaseLatencyMs  float64          `json:"baseLatencyMs"`
	EWMALatencyMs  float64          `json:"ewmaLatencyMs"`
	FaultRate      float64          `json:"faultRate"`
	ForcedDown     bool             `json:"forcedDown"`
	Healthy        bool             `json:"healthy"`
	ActiveRequests int64            `json:"activeRequests"`
	TotalRequests  int64            `json:"totalRequests"`
	TotalFailures  int64            `json:"totalFailures"`
	FailureRatio   float64          `json:"failureRatio"`
	Breaker        breaker.Snapshot `json:"breaker"`
}

// UpstreamNode maintains runtime health, EWMA latency, and circuit breaker state.
type UpstreamNode struct {
	ID             string
	Region         string
	TargetURL      string
	Weight         int
	BaseLatencyMs  float64
	EWMALatencyMs  float64
	FaultRate      float64
	ForcedDown     bool
	Healthy        bool
	ActiveRequests int64
	TotalRequests  int64
	TotalFailures  int64
	currentWeight  int
	Breaker        *breaker.CircuitBreaker
}

// RetryConfig governs bounded retries with exponential backoff and jitter.
type RetryConfig struct {
	MaxRetries    int
	BaseBackoffMs int64
	MaxBackoffMs  int64
	SleepBackoff  bool
}

// DefaultRetryConfig returns standard bounded retry parameters.
func DefaultRetryConfig() RetryConfig {
	return RetryConfig{
		MaxRetries:    2,
		BaseBackoffMs: 25,
		MaxBackoffMs:  400,
		SleepBackoff:  true,
	}
}

// AttemptResult represents the outcome of invoking a single upstream node.
type AttemptResult struct {
	Success    bool
	StatusCode int
	LatencyMs  float64
	ErrReason  string
}

// AttemptFunc executes an operation against a chosen upstream node.
type AttemptFunc func(node SnapshotInfo, attempt int) AttemptResult

// SnapshotInfo passes immutable node routing attributes into AttemptFunc.
type SnapshotInfo struct {
	ID            string
	Region        string
	TargetURL     string
	BaseLatencyMs float64
	FaultRate     float64
	ForcedDown    bool
	CircuitState  breaker.State
}

// RetryOutcome aggregates the final response across retries.
type RetryOutcome struct {
	FinalStatus    int
	Success        bool
	UpstreamID     string
	CircuitState   breaker.State
	Retries        int
	TotalLatencyMs float64
	BackoffMs      float64
}

// ProbeResult records the outcome of an active health probe.
type ProbeResult struct {
	NodeID    string  `json:"nodeId"`
	Healthy   bool    `json:"healthy"`
	LatencyMs float64 `json:"latencyMs"`
	Reason    string  `json:"reason"`
}

// Balancer performs EWMA latency-aware and Weighted Round-Robin routing across upstreams.
type Balancer struct {
	mu        sync.Mutex
	algorithm Algorithm
	ewmaAlpha float64
	nodes     []*UpstreamNode
	nodeByID  map[string]*UpstreamNode
	rng       *rand.Rand
}

// New creates a load balancer initialized with the given nodes and breaker config.
func New(algo Algorithm, nodes []NodeConfig, brCfg breaker.Config) *Balancer {
	if algo != AlgorithmWeightedRoundRobin {
		algo = AlgorithmEWMA
	}
	b := &Balancer{
		algorithm: algo,
		ewmaAlpha: 0.3,
		nodes:     make([]*UpstreamNode, 0, len(nodes)),
		nodeByID:  make(map[string]*UpstreamNode, len(nodes)),
		rng:       rand.New(rand.NewSource(time.Now().UnixNano())),
	}
	for _, nc := range nodes {
		w := nc.Weight
		if w < 1 {
			w = 1
		}
		lat := nc.BaseLatencyMs
		if lat <= 0 {
			lat = 20
		}
		fr := clampFaultRate(nc.FaultRate)
		node := &UpstreamNode{
			ID:            nc.ID,
			Region:        nc.Region,
			TargetURL:     nc.TargetURL,
			Weight:        w,
			BaseLatencyMs: lat,
			EWMALatencyMs: lat,
			FaultRate:     fr,
			ForcedDown:    nc.ForcedDown,
			Healthy:       !nc.ForcedDown,
			Breaker:       breaker.New(nc.ID, brCfg),
		}
		b.nodes = append(b.nodes, node)
		b.nodeByID[node.ID] = node
	}
	return b
}

// SetAlgorithm switches between EWMA and Weighted Round-Robin.
func (b *Balancer) SetAlgorithm(algo Algorithm) Algorithm {
	b.mu.Lock()
	defer b.mu.Unlock()
	if algo == AlgorithmWeightedRoundRobin {
		b.algorithm = AlgorithmWeightedRoundRobin
	} else {
		b.algorithm = AlgorithmEWMA
	}
	return b.algorithm
}

// Algorithm returns the active load-balancing strategy.
func (b *Balancer) Algorithm() Algorithm {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.algorithm
}

// UpdateBreakerConfig applies updated breaker parameters to all upstream nodes.
func (b *Balancer) UpdateBreakerConfig(cfg breaker.Config) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, n := range b.nodes {
		n.Breaker.UpdateConfig(cfg)
	}
}

// ConfigureNode mutates weight, fault rate, forcedDown, base latency, or breaker state safely.
func (b *Balancer) ConfigureNode(id string, weight *int, faultRate *float64, forcedDown *bool, baseLatencyMs *float64, circuitState *breaker.State, now time.Time) bool {
	b.mu.Lock()
	n, ok := b.nodeByID[id]
	if !ok {
		b.mu.Unlock()
		return false
	}
	if weight != nil && *weight >= 1 && *weight <= 1000 {
		n.Weight = *weight
	}
	if faultRate != nil {
		n.FaultRate = clampFaultRate(*faultRate)
	}
	if baseLatencyMs != nil && *baseLatencyMs >= 1 {
		n.BaseLatencyMs = *baseLatencyMs
	}
	if forcedDown != nil {
		n.ForcedDown = *forcedDown
		n.Healthy = !*forcedDown
	}
	br := n.Breaker
	b.mu.Unlock()

	if circuitState != nil {
		br.SetState(*circuitState, now)
	}
	return true
}

// InjectFault marks an upstream node unhealthy with an optional elevated fault rate.
func (b *Balancer) InjectFault(id string, faultRate float64, tripCircuit bool, now time.Time) bool {
	b.mu.Lock()
	n, ok := b.nodeByID[id]
	if !ok {
		b.mu.Unlock()
		return false
	}
	n.FaultRate = clampFaultRate(faultRate)
	n.ForcedDown = true
	n.Healthy = false
	br := n.Breaker
	b.mu.Unlock()

	if tripCircuit {
		br.ForceOpen("injected_fault", now)
	}
	return true
}

// RecoverNode clears fault injection and resets the circuit breaker to CLOSED.
func (b *Balancer) RecoverNode(id string, defaultFaultRate float64, now time.Time) bool {
	b.mu.Lock()
	n, ok := b.nodeByID[id]
	if !ok {
		b.mu.Unlock()
		return false
	}
	n.ForcedDown = false
	n.Healthy = true
	n.FaultRate = clampFaultRate(defaultFaultRate)
	br := n.Breaker
	b.mu.Unlock()

	br.ForceClose("operator_recovery", now)
	return true
}

// TripCircuit forces an upstream's circuit breaker to OPEN.
func (b *Balancer) TripCircuit(id string, now time.Time) bool {
	b.mu.Lock()
	n, ok := b.nodeByID[id]
	b.mu.Unlock()
	if !ok {
		return false
	}
	n.Breaker.ForceOpen("operator_manual_trip", now)
	return true
}

// ResetCircuit forces an upstream's circuit breaker to CLOSED.
func (b *Balancer) ResetCircuit(id string, now time.Time) bool {
	b.mu.Lock()
	n, ok := b.nodeByID[id]
	b.mu.Unlock()
	if !ok {
		return false
	}
	n.Breaker.ForceClose("operator_manual_reset", now)
	return true
}

// Select picks the next eligible upstream node, respecting circuit breakers and exclusions.
func (b *Balancer) Select(now time.Time, excluded map[string]bool) (SnapshotInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	type candidate struct {
		node  *UpstreamNode
		state breaker.State
	}

	candidates := make([]candidate, 0, len(b.nodes))
	for _, n := range b.nodes {
		if excluded != nil && excluded[n.ID] {
			continue
		}
		ok, st := n.Breaker.AllowAt(now)
		if !ok {
			continue
		}
		// Skip nodes explicitly gated by an open circuit breaker.
		candidates = append(candidates, candidate{node: n, state: st})
	}

	if len(candidates) == 0 {
		return SnapshotInfo{}, false
	}

	var chosen candidate
	if b.algorithm == AlgorithmWeightedRoundRobin {
		totalWeight := 0
		bestIdx := 0
		for i, c := range candidates {
			w := c.node.Weight
			if c.node.ForcedDown {
				// Demote downed nodes behind healthy nodes during WRR unless all are down.
				w = 1
			}
			c.node.currentWeight += w
			totalWeight += w
			if i == 0 || c.node.currentWeight > candidates[bestIdx].node.currentWeight {
				bestIdx = i
			}
		}
		chosen = candidates[bestIdx]
		chosen.node.currentWeight -= totalWeight
	} else {
		bestScore := math.MaxFloat64
		for _, c := range candidates {
			lat := c.node.EWMALatencyMs
			if lat < 1 {
				lat = 1
			}
			weightFactor := math.Max(float64(c.node.Weight)/50.0, 0.25)
			activePenalty := 1.0 + 0.15*float64(c.node.ActiveRequests)
			downPenalty := 1.0
			if c.node.ForcedDown || !c.node.Healthy {
				downPenalty = 100.0
			}
			score := (lat / weightFactor) * activePenalty * downPenalty
			if score < bestScore {
				bestScore = score
				chosen = c
			}
		}
	}

	chosen.node.ActiveRequests++
	return SnapshotInfo{
		ID:            chosen.node.ID,
		Region:        chosen.node.Region,
		TargetURL:     chosen.node.TargetURL,
		BaseLatencyMs: chosen.node.BaseLatencyMs,
		FaultRate:     chosen.node.FaultRate,
		ForcedDown:    chosen.node.ForcedDown,
		CircuitState:  chosen.state,
	}, true
}

// Complete marks the end of an upstream attempt, updating EWMA latency, counters, and circuit breaker.
func (b *Balancer) Complete(nodeID string, latencyMs float64, success bool, errReason string, now time.Time) breaker.State {
	b.mu.Lock()
	n, ok := b.nodeByID[nodeID]
	if !ok {
		b.mu.Unlock()
		return breaker.StateClosed
	}
	if n.ActiveRequests > 0 {
		n.ActiveRequests--
	}
	n.TotalRequests++
	if latencyMs > 0 {
		n.EWMALatencyMs = round2(b.ewmaAlpha*latencyMs + (1.0-b.ewmaAlpha)*n.EWMALatencyMs)
	}
	if !success {
		n.TotalFailures++
	}
	br := n.Breaker
	b.mu.Unlock()

	if success {
		br.RecordSuccessAt(now)
	} else {
		br.RecordFailureAt(now, errReason)
	}
	newState := br.Snapshot(now).State

	b.mu.Lock()
	if n, ok := b.nodeByID[nodeID]; ok {
		n.Healthy = !n.ForcedDown && newState != breaker.StateOpen
	}
	b.mu.Unlock()

	return newState
}

// ExecuteWithRetry runs fn against selected upstreams with bounded exponential backoff + jitter.
func (b *Balancer) ExecuteWithRetry(ctx context.Context, cfg RetryConfig, now time.Time, fn AttemptFunc) RetryOutcome {
	if cfg.MaxRetries < 0 {
		cfg.MaxRetries = 0
	}
	if cfg.BaseBackoffMs <= 0 {
		cfg.BaseBackoffMs = 20
	}
	if cfg.MaxBackoffMs <= 0 {
		cfg.MaxBackoffMs = 400
	}

	excluded := make(map[string]bool)
	var totalLatency float64
	var totalBackoff float64
	lastUpstream := "none"
	lastState := breaker.StateOpen
	lastStatus := http.StatusServiceUnavailable

	for attempt := 0; attempt <= cfg.MaxRetries; attempt++ {
		if ctx.Err() != nil {
			return RetryOutcome{
				FinalStatus:    http.StatusGatewayTimeout,
				Success:        false,
				UpstreamID:     lastUpstream,
				CircuitState:   lastState,
				Retries:        attempt,
				TotalLatencyMs: round2(totalLatency),
				BackoffMs:      round2(totalBackoff),
			}
		}

		cand, ok := b.Select(now, excluded)
		if !ok {
			return RetryOutcome{
				FinalStatus:    http.StatusServiceUnavailable,
				Success:        false,
				UpstreamID:     lastUpstream,
				CircuitState:   breaker.StateOpen,
				Retries:        attempt,
				TotalLatencyMs: round2(totalLatency),
				BackoffMs:      round2(totalBackoff),
			}
		}

		lastUpstream = cand.ID
		res := fn(cand, attempt)
		totalLatency += res.LatencyMs
		lastStatus = res.StatusCode
		newState := b.Complete(cand.ID, res.LatencyMs, res.Success, res.ErrReason, now)
		lastState = newState

		if res.Success {
			return RetryOutcome{
				FinalStatus:    res.StatusCode,
				Success:        true,
				UpstreamID:     cand.ID,
				CircuitState:   newState,
				Retries:        attempt,
				TotalLatencyMs: round2(totalLatency),
				BackoffMs:      round2(totalBackoff),
			}
		}

		excluded[cand.ID] = true
		if attempt < cfg.MaxRetries {
			backoffMs := b.computeBackoffMs(cfg, attempt)
			totalBackoff += backoffMs
			totalLatency += backoffMs
			if cfg.SleepBackoff {
				timer := time.NewTimer(time.Duration(backoffMs * float64(time.Millisecond)))
				select {
				case <-ctx.Done():
					timer.Stop()
				case <-timer.C:
				}
			}
		}
	}

	return RetryOutcome{
		FinalStatus:    lastStatus,
		Success:        false,
		UpstreamID:     lastUpstream,
		CircuitState:   lastState,
		Retries:        cfg.MaxRetries,
		TotalLatencyMs: round2(totalLatency),
		BackoffMs:      round2(totalBackoff),
	}
}

func (b *Balancer) computeBackoffMs(cfg RetryConfig, attempt int) float64 {
	b.mu.Lock()
	jitterFactor := 0.5 * b.rng.Float64()
	b.mu.Unlock()

	exp := float64(cfg.BaseBackoffMs) * math.Pow(2, float64(attempt))
	if exp > float64(cfg.MaxBackoffMs) {
		exp = float64(cfg.MaxBackoffMs)
	}
	return round2(exp * (1.0 + jitterFactor))
}

// ProbeNode runs an active health probe against nodeID.
func (b *Balancer) ProbeNode(ctx context.Context, nodeID string, client *http.Client, now time.Time) ProbeResult {
	b.mu.Lock()
	n, ok := b.nodeByID[nodeID]
	if !ok {
		b.mu.Unlock()
		return ProbeResult{NodeID: nodeID, Healthy: false, Reason: "unknown_node"}
	}
	target := n.TargetURL
	forcedDown := n.ForcedDown
	baseLat := n.BaseLatencyMs
	br := n.Breaker
	b.mu.Unlock()

	start := time.Now()
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		if client == nil {
			client = &http.Client{Timeout: 2 * time.Second}
		}
		probeURL := strings.TrimRight(target, "/") + "/health"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
		if err != nil {
			br.RecordFailureAt(now, "probe_build_error")
			return ProbeResult{NodeID: nodeID, Healthy: false, Reason: err.Error()}
		}
		resp, err := client.Do(req)
		lat := float64(time.Since(start).Microseconds()) / 1000.0
		if err != nil {
			b.setHealth(nodeID, false, lat)
			br.RecordFailureAt(now, "probe_unreachable")
			return ProbeResult{NodeID: nodeID, Healthy: false, LatencyMs: round2(lat), Reason: err.Error()}
		}
		_ = resp.Body.Close()
		healthy := resp.StatusCode >= 200 && resp.StatusCode < 400
		b.setHealth(nodeID, healthy, lat)
		if healthy {
			br.RecordSuccessAt(now)
			return ProbeResult{NodeID: nodeID, Healthy: true, LatencyMs: round2(lat), Reason: "http_2xx"}
		}
		br.RecordFailureAt(now, "probe_non_2xx")
		return ProbeResult{NodeID: nodeID, Healthy: false, LatencyMs: round2(lat), Reason: "non_2xx"}
	}

	// Simulated probe
	if forcedDown {
		br.RecordFailureAt(now, "probe_forced_down")
		return ProbeResult{NodeID: nodeID, Healthy: false, LatencyMs: round2(baseLat * 2.5), Reason: "forced_down"}
	}
	b.setHealth(nodeID, true, baseLat*0.85)
	br.RecordSuccessAt(now)
	return ProbeResult{NodeID: nodeID, Healthy: true, LatencyMs: round2(baseLat * 0.85), Reason: "probe_ok"}
}

func (b *Balancer) setHealth(nodeID string, healthy bool, latencyMs float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n, ok := b.nodeByID[nodeID]; ok {
		n.Healthy = healthy && !n.ForcedDown
		if latencyMs > 0 {
			n.EWMALatencyMs = round2(b.ewmaAlpha*latencyMs + (1.0-b.ewmaAlpha)*n.EWMALatencyMs)
		}
	}
}

// Snapshots returns an ordered snapshot of all upstream nodes.
func (b *Balancer) Snapshots(now time.Time) []NodeSnapshot {
	b.mu.Lock()
	nodes := make([]*UpstreamNode, len(b.nodes))
	copy(nodes, b.nodes)
	out := make([]NodeSnapshot, 0, len(nodes))
	for _, n := range nodes {
		var ratio float64
		if n.TotalRequests > 0 {
			ratio = round2((float64(n.TotalFailures) / float64(n.TotalRequests)) * 100.0)
		}
		out = append(out, NodeSnapshot{
			ID:             n.ID,
			Region:         n.Region,
			TargetURL:      n.TargetURL,
			Weight:         n.Weight,
			BaseLatencyMs:  round2(n.BaseLatencyMs),
			EWMALatencyMs:  round2(n.EWMALatencyMs),
			FaultRate:      round2(n.FaultRate),
			ForcedDown:     n.ForcedDown,
			Healthy:        n.Healthy,
			ActiveRequests: n.ActiveRequests,
			TotalRequests:  n.TotalRequests,
			TotalFailures:  n.TotalFailures,
			FailureRatio:   ratio,
			Breaker:        n.Breaker.Snapshot(now),
		})
	}
	b.mu.Unlock()
	return out
}

// AuditLog collects circuit transition audit events across all upstreams, sorted newest first.
func (b *Balancer) AuditLog() []breaker.TransitionEvent {
	b.mu.Lock()
	nodes := make([]*UpstreamNode, len(b.nodes))
	copy(nodes, b.nodes)
	b.mu.Unlock()

	events := make([]breaker.TransitionEvent, 0)
	for _, n := range nodes {
		events = append(events, n.Breaker.AuditLog()...)
	}
	// Insertion sort newest-first (small bounded slice).
	for i := 1; i < len(events); i++ {
		j := i
		for j > 0 && events[j].Timestamp.After(events[j-1].Timestamp) {
			events[j], events[j-1] = events[j-1], events[j]
			j--
		}
	}
	if len(events) > 50 {
		events = events[:50]
	}
	return events
}

// ResetStats resets request/failure counters and EWMA to baseline while keeping topology.
func (b *Balancer) ResetStats(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, n := range b.nodes {
		n.ActiveRequests = 0
		n.TotalRequests = 0
		n.TotalFailures = 0
		n.EWMALatencyMs = n.BaseLatencyMs
		n.currentWeight = 0
		n.ForcedDown = false
		n.Healthy = true
		n.Breaker.ForceClose("stats_reset", now)
	}
}

func clampFaultRate(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
