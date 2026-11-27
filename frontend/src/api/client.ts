import {
  HmacSignResponse,
  HmacVerifyResponse,
  PolicyPatch,
  PolicySnapshot,
  SimulateResponse,
  StateSnapshot,
  UpstreamOverride,
  UpstreamSnapshot,
} from '../types/pulsegate';

async function requestJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const resp = await fetch(url, {
    ...init,
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
  });
  if (!resp.ok) {
    const text = await resp.text();
    throw new Error(text || `HTTP ${resp.status}`);
  }
  return resp.json() as Promise<T>;
}

export function serializePolicy(policy: PolicySnapshot): PolicyPatch {
  return {
    clusterPreset: policy.clusterPreset,
    algorithm: policy.algorithm,
    capacity: policy.capacity,
    refillRate: policy.refillRate,
    windowMs: policy.windowMs,
    lbAlgorithm: policy.lbAlgorithm,
    failureThreshold: policy.failureThreshold,
    cooldownMs: policy.cooldownMs,
    halfOpenMaxProbes: policy.halfOpenMaxProbes,
    maxRetries: policy.maxRetries,
    replayWindowSec: policy.replayWindowSec,
    alertThresholds: policy.alertThresholds,
  };
}

export function serializeUpstreams(upstreams: UpstreamSnapshot[]): UpstreamOverride[] {
  return upstreams.map((u) => ({
    id: u.id,
    weight: u.weight,
    faultRate: u.faultRate,
    forcedDown: u.forcedDown,
    baseLatencyMs: u.baseLatencyMs,
    circuitState: u.breaker.state,
  }));
}

export async function fetchState(): Promise<StateSnapshot> {
  return requestJSON<StateSnapshot>('/api/state');
}

export async function updatePolicy(patch: PolicyPatch): Promise<StateSnapshot> {
  return requestJSON<StateSnapshot>('/api/policy', {
    method: 'POST',
    body: JSON.stringify(patch),
  });
}

export async function simulateBurst(params: {
  count: number;
  clientKey?: string;
  method?: string;
  path?: string;
  policy?: PolicySnapshot;
  upstreams?: UpstreamSnapshot[];
}): Promise<SimulateResponse> {
  return requestJSON<SimulateResponse>('/api/simulate', {
    method: 'POST',
    body: JSON.stringify({
      count: params.count,
      clientKey: params.clientKey ?? 'client:ops-probe-01',
      method: params.method ?? 'POST',
      path: params.path ?? '/proxy/v1/orders',
      policy: params.policy ? serializePolicy(params.policy) : undefined,
      upstreams: params.upstreams ? serializeUpstreams(params.upstreams) : undefined,
    }),
  });
}

export async function toggleUpstream(params: {
  id: string;
  action: 'inject_fault' | 'recover' | 'trip_circuit' | 'reset_circuit' | 'probe' | 'set_weight' | 'set_fault_rate';
  faultRate?: number;
  weight?: number;
  tripCircuit?: boolean;
  policy?: PolicySnapshot;
  upstreams?: UpstreamSnapshot[];
}): Promise<StateSnapshot> {
  return requestJSON<StateSnapshot>('/api/upstream/toggle', {
    method: 'POST',
    body: JSON.stringify({
      id: params.id,
      action: params.action,
      faultRate: params.faultRate,
      weight: params.weight,
      tripCircuit: params.tripCircuit,
      policy: params.policy ? serializePolicy(params.policy) : undefined,
      upstreams: params.upstreams ? serializeUpstreams(params.upstreams) : undefined,
    }),
  });
}

export async function signHmacRequest(params: {
  secret: string;
  method: string;
  path: string;
  body: string;
}): Promise<HmacSignResponse> {
  return requestJSON<HmacSignResponse>('/api/hmac/verify', {
    method: 'POST',
    body: JSON.stringify({
      action: 'sign',
      ...params,
    }),
  });
}

export async function verifyHmacRequest(params: {
  secret: string;
  method: string;
  path: string;
  body: string;
  signature: string;
  timestamp: string;
  replayWindowSec?: number;
}): Promise<HmacVerifyResponse> {
  return requestJSON<HmacVerifyResponse>('/api/hmac/verify', {
    method: 'POST',
    body: JSON.stringify({
      action: 'verify',
      ...params,
    }),
  });
}

export async function resetEngine(): Promise<StateSnapshot> {
  return requestJSON<StateSnapshot>('/api/reset', {
    method: 'POST',
  });
}

export async function fetchPrometheusMetrics(): Promise<string> {
  const resp = await fetch('/api/metrics');
  if (!resp.ok) {
    throw new Error(`HTTP ${resp.status}`);
  }
  return resp.text();
}
