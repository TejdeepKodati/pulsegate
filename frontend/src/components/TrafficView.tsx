import React, { useEffect, useState } from 'react';
import { RotateCcw, Sliders, Zap } from 'lucide-react';
import {
  LoadBalancerAlgorithm,
  PolicyPatch,
  RateLimitAlgorithm,
  StateSnapshot,
} from '../types/pulsegate';
import { LatencyChart } from './LatencyChart';

interface TrafficViewProps {
  state: StateSnapshot;
  busy: boolean;
  lastBurstInfo: string | null;
  onUpdatePolicy: (patch: PolicyPatch) => Promise<void>;
  onSimulateBurst: (count: number) => Promise<void>;
  onReset: () => Promise<void>;
}

export const TrafficView: React.FC<TrafficViewProps> = ({
  state,
  busy,
  lastBurstInfo,
  onUpdatePolicy,
  onSimulateBurst,
  onReset,
}) => {
  const [capacityDraft, setCapacityDraft] = useState(state.policy.capacity);
  const [refillDraft, setRefillDraft] = useState(state.policy.refillRate);
  const [windowDraft, setWindowDraft] = useState(state.policy.windowMs);

  useEffect(() => {
    setCapacityDraft(state.policy.capacity);
    setRefillDraft(state.policy.refillRate);
    setWindowDraft(state.policy.windowMs);
  }, [state.policy.capacity, state.policy.refillRate, state.policy.windowMs]);

  const utilPct = Math.min(100, Math.max(0, state.limiter.utilizationPct));
  const meterColor =
    utilPct >= 85
      ? 'var(--status-danger)'
      : utilPct >= 60
      ? 'var(--status-warn)'
      : 'var(--status-ok)';

  const handleAlgorithmChange = (algorithm: RateLimitAlgorithm) => {
    void onUpdatePolicy({ algorithm });
  };

  const handleLBChange = (lbAlgorithm: LoadBalancerAlgorithm) => {
    void onUpdatePolicy({ lbAlgorithm });
  };

  const commitCapacity = () => {
    if (capacityDraft !== state.policy.capacity) {
      void onUpdatePolicy({ capacity: capacityDraft });
    }
  };

  const commitRefill = () => {
    if (refillDraft !== state.policy.refillRate) {
      void onUpdatePolicy({ refillRate: refillDraft });
    }
  };

  const commitWindow = () => {
    if (windowDraft !== state.policy.windowMs) {
      void onUpdatePolicy({ windowMs: windowDraft });
    }
  };

  const recentTraces = state.traces.slice(0, 10);

  return (
    <>
      <div className="view-header">
        <div>
          <h1 className="page-title">Traffic &amp; Limiters</h1>
          <p className="page-subtitle">
            Sharded edge rate limiting, burst load injection, and live latency distribution.
          </p>
        </div>
        <button type="button" className="btn" disabled={busy} onClick={() => void onReset()}>
          <RotateCcw size={13} />
          <span>Reset Telemetry</span>
        </button>
      </div>

      {/* Segmented Hardware Signal Readout Strip */}
      <section className="signal-strip" aria-label="Live Signal Summary">
        <div className="signal-cell">
          <span className="signal-cell-label">2XX PASS RATE</span>
          <span className="signal-kpi" style={{ color: 'var(--status-ok)' }}>
            {state.metricsSummary.ratio2xxPct.toFixed(1)}%
          </span>
          <div className="signal-meta">
            <span>2xx: {state.metricsSummary.total2xx}</span>
            <span style={{ color: 'var(--status-warn)' }}>429: {state.metricsSummary.total429}</span>
            <span style={{ color: 'var(--status-danger)' }}>5xx: {state.metricsSummary.total5xx}</span>
          </div>
        </div>

        <div className="signal-cell">
          <span className="signal-cell-label">P95 LATENCY</span>
          <span className="signal-kpi">{state.percentiles.p95.toFixed(1)} ms</span>
          <div className="signal-meta">
            <span>p50: {state.percentiles.p50.toFixed(1)}ms</span>
            <span>p99: {state.percentiles.p99.toFixed(1)}ms</span>
          </div>
        </div>

        <div className="signal-cell">
          <span className="signal-cell-label">
            {state.policy.algorithm === 'token_bucket' ? 'TOKENS AVAILABLE' : 'WINDOW SLOTS FREE'}
          </span>
          <span className="signal-kpi" style={{ color: 'var(--accent-primary)' }}>
            {state.limiter.tokensAvailable.toFixed(1)} / {state.policy.capacity}
          </span>
          <div className="signal-meta">
            <span>Utilization: {utilPct.toFixed(0)}%</span>
            <span>Keys: {state.limiter.activeKeys}</span>
          </div>
        </div>

        <div className="signal-cell">
          <span className="signal-cell-label">ROUTING &amp; RETRIES</span>
          <span className="signal-kpi">
            {state.policy.lbAlgorithm === 'ewma' ? 'EWMA' : 'WRR'}
          </span>
          <div className="signal-meta">
            <span>Retries: {state.metricsSummary.totalRetries}</span>
            <span>Max: {state.policy.maxRetries}</span>
          </div>
        </div>
      </section>

      {/* Asymmetrical Split Workbench: Control Rack + Oscilloscope */}
      <div className="workbench-split">
        <section className="rack-module" aria-label="Limiter and Burst Controls">
          <div className="module-header">
            <h2 className="section-title">
              <Sliders size={15} />
              <span>Limiter &amp; Burst Injector</span>
            </h2>
            <span className="status-pill pill-neutral">{state.policy.clusterPreset}</span>
          </div>

          <div className="module-body">
            {/* Algorithm Toggle */}
            <div className="control-group">
              <div className="control-label-row">
                <span className="control-label">Rate-Limit Algorithm</span>
                <span className="control-readout">
                  {state.policy.algorithm === 'token_bucket' ? 'SHARDED TB' : 'SLIDING LOG'}
                </span>
              </div>
              <div className="segmented-toggle" role="group" aria-label="Rate limiter algorithm">
                <button
                  type="button"
                  disabled={busy}
                  className={`seg-btn ${state.policy.algorithm === 'token_bucket' ? 'is-active' : ''}`}
                  onClick={() => handleAlgorithmChange('token_bucket')}
                >
                  token_bucket
                </button>
                <button
                  type="button"
                  disabled={busy}
                  className={`seg-btn ${state.policy.algorithm === 'sliding_window' ? 'is-active' : ''}`}
                  onClick={() => handleAlgorithmChange('sliding_window')}
                >
                  sliding_window
                </button>
              </div>
            </div>

            {/* Capacity Slider */}
            <div className="control-group">
              <div className="control-label-row">
                <label className="control-label" htmlFor="capacity-slider">
                  Bucket Capacity / Max Window
                </label>
                <span className="control-readout">{capacityDraft} req</span>
              </div>
              <input
                id="capacity-slider"
                type="range"
                min={5}
                max={100}
                step={1}
                value={capacityDraft}
                onChange={(e) => setCapacityDraft(Number(e.target.value))}
                onMouseUp={commitCapacity}
                onTouchEnd={commitCapacity}
                onKeyUp={commitCapacity}
                className="range-slider"
              />
            </div>

            {/* Refill Rate OR Window Ms */}
            {state.policy.algorithm === 'token_bucket' ? (
              <div className="control-group">
                <div className="control-label-row">
                  <label className="control-label" htmlFor="refill-slider">
                    Refill Rate
                  </label>
                  <span className="control-readout">{refillDraft} tok/s</span>
                </div>
                <input
                  id="refill-slider"
                  type="range"
                  min={1}
                  max={40}
                  step={1}
                  value={refillDraft}
                  onChange={(e) => setRefillDraft(Number(e.target.value))}
                  onMouseUp={commitRefill}
                  onTouchEnd={commitRefill}
                  onKeyUp={commitRefill}
                  className="range-slider"
                />
              </div>
            ) : (
              <div className="control-group">
                <div className="control-label-row">
                  <label className="control-label" htmlFor="window-slider">
                    Sliding Window Duration
                  </label>
                  <span className="control-readout">{windowDraft} ms</span>
                </div>
                <input
                  id="window-slider"
                  type="range"
                  min={500}
                  max={10000}
                  step={500}
                  value={windowDraft}
                  onChange={(e) => setWindowDraft(Number(e.target.value))}
                  onMouseUp={commitWindow}
                  onTouchEnd={commitWindow}
                  onKeyUp={commitWindow}
                  className="range-slider"
                />
              </div>
            )}

            {/* Load Balancer Algorithm */}
            <div className="control-group">
              <div className="control-label-row">
                <span className="control-label">Load Balancer</span>
                <span className="control-readout">{state.policy.lbAlgorithm}</span>
              </div>
              <div className="segmented-toggle" role="group" aria-label="Load balancer algorithm">
                <button
                  type="button"
                  disabled={busy}
                  className={`seg-btn ${state.policy.lbAlgorithm === 'ewma' ? 'is-active' : ''}`}
                  onClick={() => handleLBChange('ewma')}
                >
                  ewma_latency
                </button>
                <button
                  type="button"
                  disabled={busy}
                  className={`seg-btn ${state.policy.lbAlgorithm === 'weighted_round_robin' ? 'is-active' : ''}`}
                  onClick={() => handleLBChange('weighted_round_robin')}
                >
                  weighted_rr
                </button>
              </div>
            </div>

            {/* Utilization Gauge */}
            <div className="control-group">
              <div className="control-label-row">
                <span className="control-label">Limiter Saturation Gauge</span>
                <span className="mono" style={{ fontSize: '12px', color: meterColor }}>
                  {utilPct.toFixed(1)}% ({state.limiter.tokensAvailable.toFixed(1)} avail)
                </span>
              </div>
              <div className="meter-track" role="progressbar" aria-valuenow={Math.round(utilPct)} aria-valuemin={0} aria-valuemax={100}>
                <div
                  className="meter-fill"
                  style={{
                    width: `${utilPct}%`,
                    backgroundColor: meterColor,
                  }}
                />
              </div>
            </div>

            {/* Burst Injector */}
            <div className="control-group">
              <div className="control-label-row">
                <span className="control-label">Burst Injector (/api/simulate)</span>
                <span className="mono" style={{ fontSize: '11px', color: 'var(--text-muted)' }}>
                  LIVE GO PIPELINE
                </span>
              </div>
              <div className="btn-row">
                <button
                  type="button"
                  className="btn btn-primary"
                  disabled={busy}
                  onClick={() => void onSimulateBurst(10)}
                >
                  <Zap size={13} />
                  <span>10 REQ</span>
                </button>
                <button
                  type="button"
                  className="btn"
                  disabled={busy}
                  onClick={() => void onSimulateBurst(30)}
                >
                  <Zap size={13} />
                  <span>30 REQ</span>
                </button>
                <button
                  type="button"
                  className="btn"
                  disabled={busy}
                  onClick={() => void onSimulateBurst(60)}
                >
                  <Zap size={13} />
                  <span>60 REQ</span>
                </button>
              </div>
              {lastBurstInfo && <div className="inline-feedback">{lastBurstInfo}</div>}
            </div>
          </div>
        </section>

        <LatencyChart
          traces={state.traces}
          percentiles={state.percentiles}
          summary={state.metricsSummary}
        />
      </div>

      {/* Live Trace Tail Directly Underneath */}
      <section className="rack-module" aria-label="Live Request Trace Feed">
        <div className="module-header">
          <h2 className="section-title">Live Request Trace Feed (Latest 10)</h2>
          <span className="mono" style={{ fontSize: '12px', color: 'var(--text-muted)' }}>
            Showing {recentTraces.length} of {state.traces.length} ring-buffer traces
          </span>
        </div>
        <div className="table-scroll">
          <table className="data-table">
            <thead>
              <tr>
                <th>Trace ID</th>
                <th>Upstream</th>
                <th>Status</th>
                <th>Latency</th>
                <th>Limiter Decision</th>
                <th>Circuit</th>
                <th>Retries</th>
              </tr>
            </thead>
            <tbody>
              {recentTraces.length === 0 ? (
                <tr>
                  <td colSpan={7} style={{ color: 'var(--text-muted)', textAlign: 'center', padding: '18px' }}>
                    No traces recorded yet. Trigger a Burst Injector batch above.
                  </td>
                </tr>
              ) : (
                recentTraces.map((tr) => {
                  const statusClass =
                    tr.statusCode === 429
                      ? 'pill-warn'
                      : tr.statusCode >= 500
                      ? 'pill-danger'
                      : 'pill-ok';
                  return (
                    <tr key={tr.id}>
                      <td className="mono">{tr.id}</td>
                      <td className="mono">{tr.upstreamId}</td>
                      <td>
                        <span className={`status-pill ${statusClass}`}>{tr.statusCode}</span>
                      </td>
                      <td className="mono">{tr.latencyMs.toFixed(1)} ms</td>
                      <td className="mono" style={{ color: tr.limiterDecision === 'ALLOW' ? 'var(--status-ok)' : 'var(--status-warn)' }}>
                        {tr.limiterDecision}
                      </td>
                      <td className="mono">{tr.circuitState}</td>
                      <td className="mono">{tr.retries}</td>
                    </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
};
