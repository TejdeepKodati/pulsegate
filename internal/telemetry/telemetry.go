package telemetry

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/TejdeepKodati/pulsegate/internal/balancer"
	"github.com/TejdeepKodati/pulsegate/internal/breaker"
	"github.com/TejdeepKodati/pulsegate/internal/limiter"
)

// TraceRecord captures telemetry for a single routed or rate-limited request.
type TraceRecord struct {
	ID               string    `json:"id"`
	Timestamp        time.Time `json:"timestamp"`
	Method           string    `json:"method"`
	Path             string    `json:"path"`
	ClientKey        string    `json:"clientKey"`
	UpstreamID       string    `json:"upstreamId"`
	StatusCode       int       `json:"statusCode"`
	LatencyMs        float64   `json:"latencyMs"`
	LimiterDecision  string    `json:"limiterDecision"`
	LimiterAlgorithm string    `json:"limiterAlgorithm"`
	CircuitState     string    `json:"circuitState"`
	Retries          int       `json:"retries"`
	HMACVerified     bool      `json:"hmacVerified"`
}

// Percentiles stores computed latency percentiles in milliseconds.
type Percentiles struct {
	Count int     `json:"count"`
	P50   float64 `json:"p50"`
	P95   float64 `json:"p95"`
	P99   float64 `json:"p99"`
	Avg   float64 `json:"avg"`
	Min   float64 `json:"min"`
	Max   float64 `json:"max"`
}

// MetricsSummary aggregates throughput, error ratios, and RPS.
type MetricsSummary struct {
	TotalRequests int64   `json:"totalRequests"`
	Total2xx      int64   `json:"total2xx"`
	Total429      int64   `json:"total429"`
	Total5xx      int64   `json:"total5xx"`
	Ratio2xxPct   float64 `json:"ratio2xxPct"`
	Ratio429Pct   float64 `json:"ratio429Pct"`
	Ratio5xxPct   float64 `json:"ratio5xxPct"`
	AggregateRPS  float64 `json:"aggregateRps"`
	TotalRetries  int64   `json:"totalRetries"`
}

// AlertThresholds sets thresholds for live telemetry alerts.
type AlertThresholds struct {
	P95LatencyMs   float64 `json:"p95LatencyMs"`
	Max5xxRatioPct float64 `json:"max5xxRatioPct"`
	Max429RatioPct float64 `json:"max429RatioPct"`
}

// DefaultAlertThresholds returns standard operational alert thresholds.
func DefaultAlertThresholds() AlertThresholds {
	return AlertThresholds{
		P95LatencyMs:   120,
		Max5xxRatioPct: 5.0,
		Max429RatioPct: 25.0,
	}
}

// AlertStatus represents the evaluated state of a single alert rule.
type AlertStatus struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Metric       string  `json:"metric"`
	Threshold    string  `json:"threshold"`
	CurrentValue string  `json:"currentValue"`
	NumericValue float64 `json:"numericValue"`
	Severity     string  `json:"severity"`
	Triggered    bool    `json:"triggered"`
	Message      string  `json:"message"`
}

// Store is a thread-safe telemetry ring buffer and metrics aggregator.
type Store struct {
	mu           sync.RWMutex
	ring         []TraceRecord
	capacity     int
	head         int
	count        int
	totalReq     int64
	total2xx     int64
	total429     int64
	total5xx     int64
	totalRetries int64
	thresholds   AlertThresholds
}

// NewStore creates a telemetry ring buffer with capacity cap.
func NewStore(capacity int) *Store {
	if capacity < 16 {
		capacity = 16
	}
	return &Store{
		ring:       make([]TraceRecord, capacity),
		capacity:   capacity,
		thresholds: DefaultAlertThresholds(),
	}
}

// SetThresholds updates alert thresholds safely.
func (s *Store) SetThresholds(t AlertThresholds) AlertThresholds {
	if t.P95LatencyMs <= 0 {
		t.P95LatencyMs = 120
	}
	if t.Max5xxRatioPct <= 0 {
		t.Max5xxRatioPct = 5.0
	}
	if t.Max429RatioPct <= 0 {
		t.Max429RatioPct = 25.0
	}
	s.mu.Lock()
	s.thresholds = t
	s.mu.Unlock()
	return t
}

// Thresholds returns current alert thresholds.
func (s *Store) Thresholds() AlertThresholds {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.thresholds
}

// Record appends a trace record to the ring buffer and updates counters.
func (s *Store) Record(rec TraceRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.ring[s.head] = rec
	s.head = (s.head + 1) % s.capacity
	if s.count < s.capacity {
		s.count++
	}

	s.totalReq++
	s.totalRetries += int64(rec.Retries)
	switch {
	case rec.StatusCode >= 200 && rec.StatusCode < 300:
		s.total2xx++
	case rec.StatusCode == 429:
		s.total429++
	case rec.StatusCode >= 500:
		s.total5xx++
	}
}

// Reset clears recorded traces and counters.
func (s *Store) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ring = make([]TraceRecord, s.capacity)
	s.head = 0
	s.count = 0
	s.totalReq = 0
	s.total2xx = 0
	s.total429 = 0
	s.total5xx = 0
	s.totalRetries = 0
}

// Traces returns stored traces ordered newest-first, capped at limit (0 = all).
func (s *Store) Traces(limit int) []TraceRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.count == 0 {
		return []TraceRecord{}
	}
	n := s.count
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]TraceRecord, 0, n)
	for i := 0; i < n; i++ {
		idx := (s.head - 1 - i + s.capacity) % s.capacity
		out = append(out, s.ring[idx])
	}
	return out
}

// Percentiles computes exact p50/p95/p99 latency over the active ring buffer.
func (s *Store) Percentiles() Percentiles {
	s.mu.RLock()
	if s.count == 0 {
		s.mu.RUnlock()
		return Percentiles{}
	}
	latencies := make([]float64, 0, s.count)
	for i := 0; i < s.count; i++ {
		idx := (s.head - 1 - i + s.capacity) % s.capacity
		latencies = append(latencies, s.ring[idx].LatencyMs)
	}
	s.mu.RUnlock()

	return ComputePercentiles(latencies)
}

// ComputePercentiles computes exact p50, p95, p99, avg, min, max from a latency slice.
func ComputePercentiles(samples []float64) Percentiles {
	n := len(samples)
	if n == 0 {
		return Percentiles{}
	}
	sorted := make([]float64, n)
	copy(sorted, samples)
	sort.Float64s(sorted)

	var sum float64
	for _, v := range sorted {
		sum += v
	}

	return Percentiles{
		Count: n,
		P50:   round2(nearestRank(sorted, 0.50)),
		P95:   round2(nearestRank(sorted, 0.95)),
		P99:   round2(nearestRank(sorted, 0.99)),
		Avg:   round2(sum / float64(n)),
		Min:   round2(sorted[0]),
		Max:   round2(sorted[n-1]),
	}
}

func nearestRank(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	rank := int(math.Ceil(q*float64(len(sorted)))) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= len(sorted) {
		rank = len(sorted) - 1
	}
	return sorted[rank]
}

// Summary computes request counters, status ratios, and aggregate RPS over the last 10s.
func (s *Store) Summary(now time.Time) MetricsSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()

	windowStart := now.Add(-10 * time.Second)
	recentCount := 0
	for i := 0; i < s.count; i++ {
		idx := (s.head - 1 - i + s.capacity) % s.capacity
		if !s.ring[idx].Timestamp.Before(windowStart) {
			recentCount++
		}
	}

	rps := round2(float64(recentCount) / 10.0)
	var r2, r429, r5 float64
	if s.totalReq > 0 {
		tot := float64(s.totalReq)
		r2 = round2((float64(s.total2xx) / tot) * 100.0)
		r429 = round2((float64(s.total429) / tot) * 100.0)
		r5 = round2((float64(s.total5xx) / tot) * 100.0)
	}

	return MetricsSummary{
		TotalRequests: s.totalReq,
		Total2xx:      s.total2xx,
		Total429:      s.total429,
		Total5xx:      s.total5xx,
		Ratio2xxPct:   r2,
		Ratio429Pct:   r429,
		Ratio5xxPct:   r5,
		AggregateRPS:  rps,
		TotalRetries:  s.totalRetries,
	}
}

// EvaluateAlerts checks live telemetry against configured alert thresholds.
func (s *Store) EvaluateAlerts(upstreams []balancer.NodeSnapshot, now time.Time) []AlertStatus {
	thresh := s.Thresholds()
	pct := s.Percentiles()
	sum := s.Summary(now)

	openNodes := make([]string, 0)
	for _, u := range upstreams {
		if u.Breaker.State == breaker.StateOpen {
			openNodes = append(openNodes, u.ID)
		}
	}

	p95Triggered := pct.Count > 0 && pct.P95 > thresh.P95LatencyMs
	err5xxTriggered := sum.TotalRequests > 0 && sum.Ratio5xxPct > thresh.Max5xxRatioPct
	rate429Triggered := sum.TotalRequests > 0 && sum.Ratio429Pct > thresh.Max429RatioPct
	openCircuitTriggered := len(openNodes) > 0

	circuitMsg := "All upstream circuit breakers CLOSED"
	if openCircuitTriggered {
		circuitMsg = "Open circuit breaker(s): " + strings.Join(openNodes, ", ")
	}

	p95Msg := "P95 latency within SLO budget"
	if p95Triggered {
		p95Msg = fmt.Sprintf("P95 latency %.1fms exceeds %.1fms budget", pct.P95, thresh.P95LatencyMs)
	}

	err5xxMsg := "Upstream 5xx error ratio within nominal bounds"
	if err5xxTriggered {
		err5xxMsg = fmt.Sprintf("Upstream 5xx ratio %.1f%% exceeds %.1f%% ceiling", sum.Ratio5xxPct, thresh.Max5xxRatioPct)
	}

	rate429Msg := "Rate limiter throttling within nominal tolerance"
	if rate429Triggered {
		rate429Msg = fmt.Sprintf("429 shed ratio %.1f%% exceeds %.1f%% saturation ceiling", sum.Ratio429Pct, thresh.Max429RatioPct)
	}

	return []AlertStatus{
		{
			ID:           "open_circuit_breaker",
			Name:         "Open Circuit Breaker",
			Metric:       "pulsegate_circuit_breaker_state",
			Threshold:    "0 open circuits",
			CurrentValue: fmt.Sprintf("%d open", len(openNodes)),
			NumericValue: float64(len(openNodes)),
			Severity:     "critical",
			Triggered:    openCircuitTriggered,
			Message:      circuitMsg,
		},
		{
			ID:           "elevated_5xx_ratio",
			Name:         "Upstream 5xx Ratio",
			Metric:       "pulsegate_requests_total{status=\"5xx\"}",
			Threshold:    fmt.Sprintf("> %.1f%%", thresh.Max5xxRatioPct),
			CurrentValue: fmt.Sprintf("%.1f%%", sum.Ratio5xxPct),
			NumericValue: sum.Ratio5xxPct,
			Severity:     "critical",
			Triggered:    err5xxTriggered,
			Message:      err5xxMsg,
		},
		{
			ID:           "high_p95_latency",
			Name:         "High P95 Latency",
			Metric:       "pulsegate_request_duration_ms{quantile=\"0.95\"}",
			Threshold:    fmt.Sprintf("> %.0fms", thresh.P95LatencyMs),
			CurrentValue: fmt.Sprintf("%.1fms", pct.P95),
			NumericValue: pct.P95,
			Severity:     "warning",
			Triggered:    p95Triggered,
			Message:      p95Msg,
		},
		{
			ID:           "rate_limit_saturation",
			Name:         "Rate-Limit Shedding",
			Metric:       "pulsegate_requests_total{status=\"429\"}",
			Threshold:    fmt.Sprintf("> %.1f%%", thresh.Max429RatioPct),
			CurrentValue: fmt.Sprintf("%.1f%%", sum.Ratio429Pct),
			NumericValue: sum.Ratio429Pct,
			Severity:     "warning",
			Triggered:    rate429Triggered,
			Message:      rate429Msg,
		},
	}
}

// FormatPrometheus renders metrics in Prometheus 0.0.4 text exposition format.
func (s *Store) FormatPrometheus(limStats limiter.Stats, upstreams []balancer.NodeSnapshot, now time.Time) string {
	sum := s.Summary(now)
	pct := s.Percentiles()
	alerts := s.EvaluateAlerts(upstreams, now)

	var b strings.Builder
	b.WriteString("# HELP pulsegate_requests_total Total HTTP requests handled partitioned by status class.\n")
	b.WriteString("# TYPE pulsegate_requests_total counter\n")
	b.WriteString(fmt.Sprintf("pulsegate_requests_total{status=\"2xx\"} %d\n", sum.Total2xx))
	b.WriteString(fmt.Sprintf("pulsegate_requests_total{status=\"429\"} %d\n", sum.Total429))
	b.WriteString(fmt.Sprintf("pulsegate_requests_total{status=\"5xx\"} %d\n", sum.Total5xx))

	b.WriteString("# HELP pulsegate_request_duration_ms Request latency quantiles in milliseconds.\n")
	b.WriteString("# TYPE pulsegate_request_duration_ms summary\n")
	b.WriteString(fmt.Sprintf("pulsegate_request_duration_ms{quantile=\"0.5\"} %.2f\n", pct.P50))
	b.WriteString(fmt.Sprintf("pulsegate_request_duration_ms{quantile=\"0.95\"} %.2f\n", pct.P95))
	b.WriteString(fmt.Sprintf("pulsegate_request_duration_ms{quantile=\"0.99\"} %.2f\n", pct.P99))
	b.WriteString(fmt.Sprintf("pulsegate_request_duration_ms_count %d\n", pct.Count))

	b.WriteString("# HELP pulsegate_limiter_tokens_available Available tokens or window slots for active client.\n")
	b.WriteString("# TYPE pulsegate_limiter_tokens_available gauge\n")
	b.WriteString(fmt.Sprintf("pulsegate_limiter_tokens_available{algorithm=\"%s\"} %.2f\n", limStats.Algorithm, limStats.TokensAvailable))

	b.WriteString("# HELP pulsegate_limiter_utilization_pct Rate limiter saturation percentage.\n")
	b.WriteString("# TYPE pulsegate_limiter_utilization_pct gauge\n")
	b.WriteString(fmt.Sprintf("pulsegate_limiter_utilization_pct %.2f\n", limStats.UtilizationPct))

	b.WriteString("# HELP pulsegate_upstream_ewma_latency_ms EWMA smoothed latency per upstream node.\n")
	b.WriteString("# TYPE pulsegate_upstream_ewma_latency_ms gauge\n")
	for _, u := range upstreams {
		b.WriteString(fmt.Sprintf("pulsegate_upstream_ewma_latency_ms{upstream=\"%s\",region=\"%s\"} %.2f\n", u.ID, u.Region, u.EWMALatencyMs))
	}

	b.WriteString("# HELP pulsegate_upstream_requests_total Upstream request outcomes per node.\n")
	b.WriteString("# TYPE pulsegate_upstream_requests_total counter\n")
	for _, u := range upstreams {
		okCount := u.TotalRequests - u.TotalFailures
		if okCount < 0 {
			okCount = 0
		}
		b.WriteString(fmt.Sprintf("pulsegate_upstream_requests_total{upstream=\"%s\",outcome=\"success\"} %d\n", u.ID, okCount))
		b.WriteString(fmt.Sprintf("pulsegate_upstream_requests_total{upstream=\"%s\",outcome=\"failure\"} %d\n", u.ID, u.TotalFailures))
	}

	b.WriteString("# HELP pulsegate_circuit_breaker_state Circuit breaker state (0=CLOSED, 1=HALF_OPEN, 2=OPEN).\n")
	b.WriteString("# TYPE pulsegate_circuit_breaker_state gauge\n")
	for _, u := range upstreams {
		code := 0
		switch u.Breaker.State {
		case breaker.StateHalfOpen:
			code = 1
		case breaker.StateOpen:
			code = 2
		}
		b.WriteString(fmt.Sprintf("pulsegate_circuit_breaker_state{upstream=\"%s\"} %d\n", u.ID, code))
	}

	b.WriteString("# HELP pulsegate_alert_active Active alert status (1=firing, 0=nominal).\n")
	b.WriteString("# TYPE pulsegate_alert_active gauge\n")
	for _, a := range alerts {
		v := 0
		if a.Triggered {
			v = 1
		}
		b.WriteString(fmt.Sprintf("pulsegate_alert_active{rule=\"%s\",severity=\"%s\"} %d\n", a.ID, a.Severity, v))
	}

	return b.String()
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
