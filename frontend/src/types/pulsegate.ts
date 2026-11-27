export type ViewId = 'traffic' | 'mesh' | 'traces' | 'policy';

export type RateLimitAlgorithm = 'token_bucket' | 'sliding_window';
export type LoadBalancerAlgorithm = 'ewma' | 'weighted_round_robin';
export type CircuitState = 'CLOSED' | 'OPEN' | 'HALF_OPEN';

export interface AlertThresholds {
  p95LatencyMs: number;
  max5xxRatioPct: number;
  max429RatioPct: number;
}

export interface PolicySnapshot {
  clusterPreset: string;
  algorithm: RateLimitAlgorithm;
  capacity: number;
  refillRate: number;
  windowMs: number;
  lbAlgorithm: LoadBalancerAlgorithm;
  failureThreshold: number;
  cooldownMs: number;
  halfOpenMaxProbes: number;
  maxRetries: number;
  replayWindowSec: number;
  alertThresholds: AlertThresholds;
}

export interface PolicyPatch {
  clusterPreset?: string;
  algorithm?: RateLimitAlgorithm;
  capacity?: number;
  refillRate?: number;
  windowMs?: number;
  lbAlgorithm?: LoadBalancerAlgorithm;
  failureThreshold?: number;
  cooldownMs?: number;
  halfOpenMaxProbes?: number;
  maxRetries?: number;
  replayWindowSec?: number;
  alertThresholds?: AlertThresholds;
  resetLimiter?: boolean;
}

export interface LimiterStats {
  algorithm: RateLimitAlgorithm;
  capacity: number;
  refillRate: number;
  windowMs: number;
  activeKeys: number;
  allowedTotal: number;
  rejectedTotal: number;
  tokensAvailable: number;
  utilizationPct: number;
}

export interface BreakerSnapshot {
  nodeId: string;
  state: CircuitState;
  consecutiveFailures: number;
  halfOpenProbes: number;
  halfOpenSuccesses: number;
  totalTrips: number;
  cooldownRemainingMs: number;
  lastTransitionAt: string;
}

export interface UpstreamSnapshot {
  id: string;
  region: string;
  targetUrl: string;
  weight: number;
  baseLatencyMs: number;
  ewmaLatencyMs: number;
  faultRate: number;
  forcedDown: boolean;
  healthy: boolean;
  activeRequests: number;
  totalRequests: number;
  totalFailures: number;
  failureRatio: number;
  breaker: BreakerSnapshot;
}

export interface UpstreamOverride {
  id: string;
  weight?: number;
  faultRate?: number;
  forcedDown?: boolean;
  baseLatencyMs?: number;
  circuitState?: CircuitState;
}

export interface TraceRecord {
  id: string;
  timestamp: string;
  method: string;
  path: string;
  clientKey: string;
  upstreamId: string;
  statusCode: number;
  latencyMs: number;
  limiterDecision: string;
  limiterAlgorithm: string;
  circuitState: string;
  retries: number;
  hmacVerified: boolean;
}

export interface Percentiles {
  count: number;
  p50: number;
  p95: number;
  p99: number;
  avg: number;
  min: number;
  max: number;
}

export interface MetricsSummary {
  totalRequests: number;
  total2xx: number;
  total429: number;
  total5xx: number;
  ratio2xxPct: number;
  ratio429Pct: number;
  ratio5xxPct: number;
  aggregateRps: number;
  totalRetries: number;
}

export interface AlertStatus {
  id: string;
  name: string;
  metric: string;
  threshold: string;
  currentValue: string;
  numericValue: number;
  severity: 'warning' | 'critical' | string;
  triggered: boolean;
  message: string;
}

export interface TransitionEvent {
  nodeId: string;
  from: CircuitState;
  to: CircuitState;
  reason: string;
  timestamp: string;
}

export interface StateSnapshot {
  service: string;
  version: string;
  uptimeSeconds: number;
  timestamp: string;
  globalCircuit: CircuitState;
  policy: PolicySnapshot;
  limiter: LimiterStats;
  upstreams: UpstreamSnapshot[];
  traces: TraceRecord[];
  percentiles: Percentiles;
  metricsSummary: MetricsSummary;
  alerts: AlertStatus[];
  auditLog: TransitionEvent[];
  prometheusText: string;
}

export interface SimulateResponse {
  simulatedCount: number;
  outcomes: {
    ok2xx: number;
    throttled429: number;
    failed5xx: number;
  };
  batchTraces: TraceRecord[];
  state: StateSnapshot;
}

export interface HmacSignResponse {
  action: 'sign';
  signature: string;
  timestamp: string;
  canonicalString: string;
  redactedHeaders: Record<string, string>;
  redactedBody: string;
}

export interface HmacVerifyResponse {
  action: 'verify';
  valid: boolean;
  reason: string;
  timestampSkew: number;
  replayWindowSec: number;
  canonicalDigest: string;
  maskedExpected: string;
  redactedHeaders: Record<string, string>;
  redactedBody: string;
}
