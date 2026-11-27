import React from 'react';
import { AlertTriangle, CheckCircle2, Play, Radio, RefreshCw } from 'lucide-react';
import { CircuitState, StateSnapshot } from '../types/pulsegate';

interface UpstreamMeshViewProps {
  state: StateSnapshot;
  busy: boolean;
  onInjectFaultAndVerify: (nodeId: string) => Promise<void>;
  onRecoverAndVerify: (nodeId: string) => Promise<void>;
  onUpstreamAction: (
    nodeId: string,
    action: 'trip_circuit' | 'reset_circuit' | 'probe'
  ) => Promise<void>;
  onRunVerificationBurst: () => Promise<void>;
}

function circuitColor(st: CircuitState): string {
  if (st === 'OPEN') return '#EF4444';
  if (st === 'HALF_OPEN') return '#FB923C';
  return '#10B981';
}

function circuitPillClass(st: CircuitState): string {
  if (st === 'OPEN') return 'pill-danger';
  if (st === 'HALF_OPEN') return 'pill-warn';
  return 'pill-ok';
}

export const UpstreamMeshView: React.FC<UpstreamMeshViewProps> = ({
  state,
  busy,
  onInjectFaultAndVerify,
  onRecoverAndVerify,
  onUpstreamAction,
  onRunVerificationBurst,
}) => {
  return (
    <>
      <div className="view-header">
        <div>
          <h1 className="page-title">Upstream Mesh &amp; Circuit Breakers</h1>
          <p className="page-subtitle">
            EWMA latency-aware failover, 3-state circuit breakers, and live fault injection.
          </p>
        </div>
        <button
          type="button"
          className="btn btn-primary"
          disabled={busy}
          onClick={() => void onRunVerificationBurst()}
        >
          <Play size={13} />
          <span>Simulate 20 Mesh Requests</span>
        </button>
      </div>

      {/* Rack-Mounted SVG Topology Schematic */}
      <section className="rack-module" aria-label="Upstream Routing Schematic">
        <div className="module-header">
          <h2 className="section-title">
            <Radio size={15} />
            <span>Signal Routing Topology ({state.policy.lbAlgorithm.toUpperCase()})</span>
          </h2>
          <span className="mono" style={{ fontSize: '12px', color: 'var(--text-muted)' }}>
            Max Retries: {state.policy.maxRetries} · Threshold: {state.policy.failureThreshold} · Cooldown:{' '}
            {state.policy.cooldownMs}ms
          </span>
        </div>
        <div className="module-body" style={{ padding: '12px 16px' }}>
          <svg
            viewBox="0 0 820 156"
            width="100%"
            height="156"
            role="img"
            aria-label="Gateway to upstream node routing diagram"
            style={{
              display: 'block',
              background: '#111315',
              border: '1px solid #2B313B',
              borderRadius: '4px',
            }}
          >
            {/* Gateway Box */}
            <rect x="20" y="42" width="166" height="72" rx="4" fill="#1C2026" stroke="#F59E0B" strokeWidth="1.5" />
            <text x="34" y="68" fill="#F3F4F6" fontSize="13" fontWeight="700" fontFamily="JetBrains Mono, monospace">
              PulseGate Edge
            </text>
            <text x="34" y="88" fill="#9CA3AF" fontSize="11" fontFamily="JetBrains Mono, monospace">
              LB: {state.policy.lbAlgorithm}
            </text>
            <text x="34" y="104" fill="#F59E0B" fontSize="11" fontFamily="JetBrains Mono, monospace">
              {state.metricsSummary.aggregateRps.toFixed(1)} req/s
            </text>

            {/* Router Hub */}
            <rect x="258" y="54" width="110" height="48" rx="4" fill="#232830" stroke="#3A4250" strokeWidth="1" />
            <text x="313" y="75" textAnchor="middle" fill="#F3F4F6" fontSize="11.5" fontWeight="600" fontFamily="JetBrains Mono, monospace">
              ROUTER
            </text>
            <text x="313" y="92" textAnchor="middle" fill="#9CA3AF" fontSize="10" fontFamily="JetBrains Mono, monospace">
              RETRY+EWMA
            </text>

            <line x1="186" y1="78" x2="258" y2="78" stroke="#F59E0B" strokeWidth="1.5" />

            {/* Upstream Target Nodes */}
            {state.upstreams.map((u, idx) => {
              const targetY = 26 + idx * 52;
              const col = circuitColor(u.breaker.state);
              const dashed = u.breaker.state === 'OPEN';
              return (
                <g key={u.id}>
                  <path
                    d={`M 368 78 C 430 78, 430 ${targetY}, 500 ${targetY}`}
                    fill="none"
                    stroke={col}
                    strokeWidth={u.breaker.state === 'OPEN' ? 1.2 : 1.8}
                    strokeDasharray={dashed ? '5 4' : undefined}
                    opacity={u.breaker.state === 'OPEN' ? 0.55 : 0.95}
                  />
                  <rect
                    x="500"
                    y={targetY - 19}
                    width="300"
                    height="38"
                    rx="4"
                    fill="#1C2026"
                    stroke={col}
                    strokeWidth="1.2"
                  />
                  <circle cx="516" cy={targetY} r="4" fill={col} />
                  <text x="528" y={targetY + 4} fill="#F3F4F6" fontSize="12" fontWeight="600" fontFamily="JetBrains Mono, monospace">
                    {u.id}
                  </text>
                  <text x="786" y={targetY + 4} textAnchor="end" fill={col} fontSize="11" fontFamily="JetBrains Mono, monospace">
                    {u.breaker.state} · {u.ewmaLatencyMs.toFixed(1)}ms · w{u.weight}
                  </text>
                </g>
              );
            })}
          </svg>
        </div>
      </section>

      {/* Node Control Blades */}
      <section className="mesh-nodes-grid" aria-label="Upstream Nodes">
        {state.upstreams.map((u) => {
          const isOpen = u.breaker.state === 'OPEN';
          return (
            <article key={u.id} className={`node-blade ${isOpen ? 'is-open' : ''}`}>
              <div className="node-blade-head">
                <div>
                  <div className="mono" style={{ fontWeight: 700, fontSize: '14px' }}>
                    {u.id}
                  </div>
                  <div className="mono" style={{ fontSize: '11px', color: 'var(--text-muted)' }}>
                    {u.region} · weight {u.weight}
                  </div>
                </div>
                <span className={`status-pill ${circuitPillClass(u.breaker.state)}`}>
                  <span className="dot" aria-hidden="true" />
                  <span>{u.breaker.state}</span>
                </span>
              </div>

              <div className="node-metrics-grid">
                <div>
                  <div className="node-stat-label">EWMA Latency</div>
                  <div className="node-stat-val">{u.ewmaLatencyMs.toFixed(1)} ms</div>
                </div>
                <div>
                  <div className="node-stat-label">Failure Rate</div>
                  <div
                    className="node-stat-val"
                    style={{
                      color:
                        u.failureRatio > 10 || u.forcedDown
                          ? 'var(--status-danger)'
                          : 'var(--text-primary)',
                    }}
                  >
                    {u.failureRatio.toFixed(1)}%
                  </div>
                </div>
                <div>
                  <div className="node-stat-label">Requests / Fails</div>
                  <div className="node-stat-val">
                    {u.totalRequests} / {u.totalFailures}
                  </div>
                </div>
                <div>
                  <div className="node-stat-label">Breaker Trips</div>
                  <div className="node-stat-val">{u.breaker.totalTrips}</div>
                </div>
              </div>

              <div
                style={{
                  padding: '8px 14px',
                  borderBottom: '1px solid var(--border-subtle)',
                  fontSize: '11.5px',
                  color: 'var(--text-muted)',
                  display: 'flex',
                  justifyContent: 'space-between',
                }}
                className="mono"
              >
                <span>FAULT INJECTED: {u.forcedDown ? 'YES' : 'NO'}</span>
                <span>ERR STREAK: {u.breaker.consecutiveFailures}</span>
              </div>

              <div className="node-blade-actions">
                <button
                  type="button"
                  className="btn btn-danger"
                  disabled={busy}
                  onClick={() => void onInjectFaultAndVerify(u.id)}
                >
                  <AlertTriangle size={13} />
                  <span>Inject Fault</span>
                </button>
                <button
                  type="button"
                  className="btn btn-ok"
                  disabled={busy}
                  onClick={() => void onRecoverAndVerify(u.id)}
                >
                  <CheckCircle2 size={13} />
                  <span>Recover</span>
                </button>
                <button
                  type="button"
                  className="btn"
                  disabled={busy}
                  onClick={() =>
                    void onUpstreamAction(
                      u.id,
                      u.breaker.state === 'OPEN' ? 'reset_circuit' : 'trip_circuit'
                    )
                  }
                >
                  <RefreshCw size={12} />
                  <span>{u.breaker.state === 'OPEN' ? 'Reset Circuit' : 'Trip Circuit'}</span>
                </button>
                <button
                  type="button"
                  className="btn"
                  disabled={busy}
                  onClick={() => void onUpstreamAction(u.id, 'probe')}
                >
                  <span>Probe</span>
                </button>
              </div>
            </article>
          );
        })}
      </section>

      {/* Circuit State Transition Audit Log */}
      <section className="rack-module" aria-label="Circuit Transition Audit Log">
        <div className="module-header">
          <h2 className="section-title">Circuit Breaker Transition Audit Log</h2>
          <span className="mono" style={{ fontSize: '12px', color: 'var(--text-muted)' }}>
            {(state.auditLog ?? []).length} recorded state transitions
          </span>
        </div>
        <div className="table-scroll">
          <table className="data-table">
            <thead>
              <tr>
                <th>Timestamp</th>
                <th>Node ID</th>
                <th>Transition</th>
                <th>Trigger Reason</th>
              </tr>
            </thead>
            <tbody>
              {(state.auditLog ?? []).length === 0 ? (
                <tr>
                  <td colSpan={4} style={{ color: 'var(--text-muted)', textAlign: 'center', padding: '16px' }}>
                    No circuit transitions yet. Click Inject Fault on any node to trigger failover.
                  </td>
                </tr>
              ) : (
                (state.auditLog ?? []).map((ev, idx) => (
                  <tr key={`${ev.nodeId}-${ev.timestamp}-${idx}`}>
                    <td className="mono">{new Date(ev.timestamp).toLocaleTimeString()}</td>
                    <td className="mono">{ev.nodeId}</td>
                    <td>
                      <span className={`status-pill ${circuitPillClass(ev.from)}`}>{ev.from}</span>
                      <span className="mono" style={{ margin: '0 8px', color: 'var(--text-muted)' }}>
                        &rarr;
                      </span>
                      <span className={`status-pill ${circuitPillClass(ev.to)}`}>{ev.to}</span>
                    </td>
                    <td className="mono">{ev.reason}</td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
};
