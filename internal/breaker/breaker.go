package breaker

import (
	"sync"
	"time"
)

// State represents the operational state of a circuit breaker.
type State string

const (
	StateClosed   State = "CLOSED"
	StateOpen     State = "OPEN"
	StateHalfOpen State = "HALF_OPEN"
)

// Config tunes circuit tripping and recovery thresholds.
type Config struct {
	FailureThreshold  int   `json:"failureThreshold"`
	CooldownMs        int64 `json:"cooldownMs"`
	HalfOpenMaxProbes int   `json:"halfOpenMaxProbes"`
}

// DefaultConfig returns production defaults for upstream circuit breaking.
func DefaultConfig() Config {
	return Config{
		FailureThreshold:  4,
		CooldownMs:        8000,
		HalfOpenMaxProbes: 2,
	}
}

// Normalize clamps configuration parameters to safe bounds.
func (c Config) Normalize() Config {
	if c.FailureThreshold < 1 {
		c.FailureThreshold = 1
	}
	if c.CooldownMs < 200 {
		c.CooldownMs = 200
	}
	if c.HalfOpenMaxProbes < 1 {
		c.HalfOpenMaxProbes = 1
	}
	return c
}

// TransitionEvent records a circuit breaker state change in the audit log.
type TransitionEvent struct {
	NodeID    string    `json:"nodeId"`
	From      State     `json:"from"`
	To        State     `json:"to"`
	Reason    string    `json:"reason"`
	Timestamp time.Time `json:"timestamp"`
}

// Snapshot is a thread-safe point-in-time view of a breaker.
type Snapshot struct {
	NodeID              string    `json:"nodeId"`
	State               State     `json:"state"`
	ConsecutiveFailures int       `json:"consecutiveFailures"`
	HalfOpenProbes      int       `json:"halfOpenProbes"`
	HalfOpenSuccesses   int       `json:"halfOpenSuccesses"`
	TotalTrips          int64     `json:"totalTrips"`
	CooldownRemainingMs int64     `json:"cooldownRemainingMs"`
	LastTransitionAt    time.Time `json:"lastTransitionAt"`
}

// CircuitBreaker implements a thread-safe 3-state circuit breaker with transition logging.
type CircuitBreaker struct {
	mu                  sync.Mutex
	nodeID              string
	cfg                 Config
	state               State
	consecutiveFailures int
	openedAt            time.Time
	halfOpenInFlight    int
	halfOpenSuccesses   int
	totalTrips          int64
	lastTransitionAt    time.Time
	auditLog            []TransitionEvent
	maxAuditEntries     int
}

// New creates a CircuitBreaker initialized in the CLOSED state.
func New(nodeID string, cfg Config) *CircuitBreaker {
	now := time.Now()
	return &CircuitBreaker{
		nodeID:           nodeID,
		cfg:              cfg.Normalize(),
		state:            StateClosed,
		lastTransitionAt: now,
		maxAuditEntries:  64,
	}
}

// UpdateConfig updates breaker thresholds safely.
func (cb *CircuitBreaker) UpdateConfig(cfg Config) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.cfg = cfg.Normalize()
}

// Config returns the active breaker thresholds.
func (cb *CircuitBreaker) Config() Config {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	return cb.cfg
}

// Allow evaluates whether a request may pass at the current clock time.
func (cb *CircuitBreaker) Allow() (bool, State) {
	return cb.AllowAt(time.Now())
}

// AllowAt evaluates whether a request may pass at timestamp now.
func (cb *CircuitBreaker) AllowAt(now time.Time) (bool, State) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case StateClosed:
		return true, StateClosed
	case StateOpen:
		cooldown := time.Duration(cb.cfg.CooldownMs) * time.Millisecond
		if now.Sub(cb.openedAt) >= cooldown {
			cb.transitionLocked(StateHalfOpen, "cooldown_elapsed", now)
			cb.halfOpenInFlight = 1
			cb.halfOpenSuccesses = 0
			return true, StateHalfOpen
		}
		return false, StateOpen
	case StateHalfOpen:
		if cb.halfOpenInFlight < cb.cfg.HalfOpenMaxProbes {
			cb.halfOpenInFlight++
			return true, StateHalfOpen
		}
		return false, StateHalfOpen
	default:
		return false, cb.state
	}
}

// RecordSuccess marks a successful upstream response at the current time.
func (cb *CircuitBreaker) RecordSuccess() {
	cb.RecordSuccessAt(time.Now())
}

// RecordSuccessAt marks a successful upstream response at timestamp now.
func (cb *CircuitBreaker) RecordSuccessAt(now time.Time) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.consecutiveFailures = 0
	if cb.state == StateHalfOpen {
		if cb.halfOpenInFlight > 0 {
			cb.halfOpenInFlight--
		}
		cb.halfOpenSuccesses++
		if cb.halfOpenSuccesses >= cb.cfg.HalfOpenMaxProbes {
			cb.halfOpenSuccesses = 0
			cb.halfOpenInFlight = 0
			cb.transitionLocked(StateClosed, "half_open_probes_passed", now)
		}
	}
}

// RecordFailure marks a failed upstream response at the current time.
func (cb *CircuitBreaker) RecordFailure(reason string) {
	cb.RecordFailureAt(time.Now(), reason)
}

// RecordFailureAt marks a failed upstream response at timestamp now.
func (cb *CircuitBreaker) RecordFailureAt(now time.Time, reason string) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if reason == "" {
		reason = "upstream_failure"
	}

	switch cb.state {
	case StateClosed:
		cb.consecutiveFailures++
		if cb.consecutiveFailures >= cb.cfg.FailureThreshold {
			cb.openedAt = now
			cb.totalTrips++
			cb.transitionLocked(StateOpen, reason, now)
		}
	case StateHalfOpen:
		if cb.halfOpenInFlight > 0 {
			cb.halfOpenInFlight--
		}
		cb.halfOpenSuccesses = 0
		cb.openedAt = now
		cb.totalTrips++
		cb.transitionLocked(StateOpen, "half_open_probe_failed:"+reason, now)
	case StateOpen:
		cb.openedAt = now
	}
}

// ForceOpen trips the breaker to OPEN immediately.
func (cb *CircuitBreaker) ForceOpen(reason string, now time.Time) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if reason == "" {
		reason = "operator_trip"
	}
	cb.openedAt = now
	if cb.state != StateOpen {
		cb.totalTrips++
		cb.transitionLocked(StateOpen, reason, now)
	}
}

// ForceClose resets the breaker to CLOSED immediately.
func (cb *CircuitBreaker) ForceClose(reason string, now time.Time) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if reason == "" {
		reason = "operator_reset"
	}
	cb.consecutiveFailures = 0
	cb.halfOpenInFlight = 0
	cb.halfOpenSuccesses = 0
	if cb.state != StateClosed {
		cb.transitionLocked(StateClosed, reason, now)
	}
}

// SetState restores state cleanly (used for stateless snapshot hydration).
func (cb *CircuitBreaker) SetState(target State, now time.Time) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if target == cb.state {
		return
	}
	switch target {
	case StateOpen:
		cb.openedAt = now
		cb.halfOpenInFlight = 0
		cb.halfOpenSuccesses = 0
		cb.state = StateOpen
		cb.lastTransitionAt = now
	case StateHalfOpen:
		cb.halfOpenInFlight = 0
		cb.halfOpenSuccesses = 0
		cb.state = StateHalfOpen
		cb.lastTransitionAt = now
	default:
		cb.consecutiveFailures = 0
		cb.halfOpenInFlight = 0
		cb.halfOpenSuccesses = 0
		cb.state = StateClosed
		cb.lastTransitionAt = now
	}
}

// Snapshot returns an immutable view of the breaker state.
func (cb *CircuitBreaker) Snapshot(now time.Time) Snapshot {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	var cooldownRem int64
	if cb.state == StateOpen {
		rem := time.Duration(cb.cfg.CooldownMs)*time.Millisecond - now.Sub(cb.openedAt)
		if rem > 0 {
			cooldownRem = rem.Milliseconds()
		}
	}

	return Snapshot{
		NodeID:              cb.nodeID,
		State:               cb.state,
		ConsecutiveFailures: cb.consecutiveFailures,
		HalfOpenProbes:      cb.halfOpenInFlight,
		HalfOpenSuccesses:   cb.halfOpenSuccesses,
		TotalTrips:          cb.totalTrips,
		CooldownRemainingMs: cooldownRem,
		LastTransitionAt:    cb.lastTransitionAt,
	}
}

// AuditLog returns a chronological copy of recorded state transitions.
func (cb *CircuitBreaker) AuditLog() []TransitionEvent {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	out := make([]TransitionEvent, len(cb.auditLog))
	copy(out, cb.auditLog)
	return out
}

func (cb *CircuitBreaker) transitionLocked(to State, reason string, now time.Time) {
	from := cb.state
	cb.state = to
	cb.lastTransitionAt = now
	ev := TransitionEvent{
		NodeID:    cb.nodeID,
		From:      from,
		To:        to,
		Reason:    reason,
		Timestamp: now,
	}
	cb.auditLog = append(cb.auditLog, ev)
	if len(cb.auditLog) > cb.maxAuditEntries {
		drop := len(cb.auditLog) - cb.maxAuditEntries
		cb.auditLog = append([]TransitionEvent(nil), cb.auditLog[drop:]...)
	}
}
