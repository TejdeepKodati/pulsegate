import React, { useEffect, useState } from 'react';
import { BellRing, Copy, RefreshCw, Terminal } from 'lucide-react';
import { fetchPrometheusMetrics } from '../api/client';
import { PolicyPatch, StateSnapshot } from '../types/pulsegate';

interface PolicyAlertsViewProps {
  state: StateSnapshot;
  busy: boolean;
  onUpdatePolicy: (patch: PolicyPatch) => Promise<void>;
}

export const PolicyAlertsView: React.FC<PolicyAlertsViewProps> = ({
  state,
  busy,
  onUpdatePolicy,
}) => {
  const [metricsText, setMetricsText] = useState<string>(state.prometheusText);
  const [refreshing, setRefreshing] = useState(false);
  const [copied, setCopied] = useState(false);

  const [p95Thresh, setP95Thresh] = useState(state.policy.alertThresholds.p95LatencyMs);
  const [err5Thresh, setErr5Thresh] = useState(state.policy.alertThresholds.max5xxRatioPct);
  const [rate429Thresh, setRate429Thresh] = useState(state.policy.alertThresholds.max429RatioPct);

  useEffect(() => {
    setMetricsText(state.prometheusText);
  }, [state.prometheusText]);

  useEffect(() => {
    setP95Thresh(state.policy.alertThresholds.p95LatencyMs);
    setErr5Thresh(state.policy.alertThresholds.max5xxRatioPct);
    setRate429Thresh(state.policy.alertThresholds.max429RatioPct);
  }, [state.policy.alertThresholds]);

  const handleRefreshMetrics = async () => {
    setRefreshing(true);
    try {
      const txt = await fetchPrometheusMetrics();
      setMetricsText(txt);
    } finally {
      setRefreshing(false);
    }
  };

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(metricsText);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      // Clipboard API unavailable in non-secure contexts; ignore silently.
    }
  };

  const handleApplyThresholds = async (e: React.FormEvent) => {
    e.preventDefault();
    await onUpdatePolicy({
      alertThresholds: {
        p95LatencyMs: Math.max(10, p95Thresh),
        max5xxRatioPct: Math.max(0.5, err5Thresh),
        max429RatioPct: Math.max(1, rate429Thresh),
      },
    });
  };

  const firingCount = state.alerts.filter((a) => a.triggered).length;

  return (
    <>
      <div className="view-header">
        <div>
          <h1 className="page-title">Policy, Alert Rules &amp; Prometheus Exposition</h1>
          <p className="page-subtitle">
            SLO threshold evaluation and live OpenMetrics / Prometheus text endpoint inspection.
          </p>
        </div>
        <span className={`status-pill ${firingCount > 0 ? 'pill-danger' : 'pill-ok'}`}>
          <span className="dot" aria-hidden="true" />
          <span>{firingCount > 0 ? `${firingCount} ALERT(S) FIRING` : 'ALL RULES NOMINAL'}</span>
        </span>
      </div>

      {/* Alert Evaluation Table */}
      <section className="rack-module" aria-label="Alert Rules Table">
        <div className="module-header">
          <h2 className="section-title">
            <BellRing size={15} />
            <span>Alert Rules Evaluation</span>
          </h2>
          <span className="mono" style={{ fontSize: '12px', color: 'var(--text-muted)' }}>
            Evaluated against live telemetry ring buffer
          </span>
        </div>

        <div className="table-scroll">
          <table className="data-table">
            <thead>
              <tr>
                <th>Rule Name</th>
                <th>Prometheus Metric</th>
                <th>Threshold</th>
                <th>Observed</th>
                <th>Severity</th>
                <th>Status</th>
                <th>Diagnostic</th>
              </tr>
            </thead>
            <tbody>
              {state.alerts.map((alert) => {
                const statusClass = alert.triggered
                  ? alert.severity === 'critical'
                    ? 'pill-danger'
                    : 'pill-warn'
                  : 'pill-ok';
                return (
                  <tr key={alert.id}>
                    <td style={{ fontWeight: 600 }}>{alert.name}</td>
                    <td className="mono" style={{ color: 'var(--text-muted)' }}>
                      {alert.metric}
                    </td>
                    <td className="mono">{alert.threshold}</td>
                    <td className="mono" style={{ fontWeight: 600 }}>
                      {alert.currentValue}
                    </td>
                    <td className="mono" style={{ textTransform: 'uppercase' }}>
                      {alert.severity}
                    </td>
                    <td>
                      <span className={`status-pill ${statusClass}`}>
                        <span className="dot" aria-hidden="true" />
                        <span>{alert.triggered ? 'FIRING' : 'NOMINAL'}</span>
                      </span>
                    </td>
                    <td style={{ color: 'var(--text-muted)', whiteSpace: 'normal', minWidth: '220px' }}>
                      {alert.message}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>

        <form
          onSubmit={(e) => void handleApplyThresholds(e)}
          style={{
            padding: '12px 16px',
            borderTop: '1px solid var(--border-subtle)',
            display: 'flex',
            flexWrap: 'wrap',
            alignItems: 'flex-end',
            gap: '12px',
          }}
        >
          <div className="control-group" style={{ width: '150px' }}>
            <label className="control-label" htmlFor="thresh-p95">
              P95 Threshold (ms)
            </label>
            <input
              id="thresh-p95"
              type="number"
              min={10}
              max={5000}
              className="input-field mono"
              value={p95Thresh}
              onChange={(e) => setP95Thresh(Number(e.target.value))}
            />
          </div>
          <div className="control-group" style={{ width: '150px' }}>
            <label className="control-label" htmlFor="thresh-5xx">
              Max 5xx Ratio (%)
            </label>
            <input
              id="thresh-5xx"
              type="number"
              min={0.5}
              max={100}
              step={0.5}
              className="input-field mono"
              value={err5Thresh}
              onChange={(e) => setErr5Thresh(Number(e.target.value))}
            />
          </div>
          <div className="control-group" style={{ width: '150px' }}>
            <label className="control-label" htmlFor="thresh-429">
              Max 429 Ratio (%)
            </label>
            <input
              id="thresh-429"
              type="number"
              min={1}
              max={100}
              step={1}
              className="input-field mono"
              value={rate429Thresh}
              onChange={(e) => setRate429Thresh(Number(e.target.value))}
            />
          </div>
          <button type="submit" className="btn btn-primary" disabled={busy}>
            Apply SLO Thresholds
          </button>
        </form>
      </section>

      {/* Prometheus /metrics Live Output */}
      <section className="rack-module" aria-label="Prometheus Metrics Preview">
        <div className="module-header">
          <h2 className="section-title">
            <Terminal size={15} />
            <span>Live Prometheus Output (/metrics &amp; /api/metrics)</span>
          </h2>
          <div className="btn-row">
            <button
              type="button"
              className="btn"
              disabled={refreshing}
              onClick={() => void handleRefreshMetrics()}
            >
              <RefreshCw size={12} />
              <span>{refreshing ? 'Fetching...' : 'Refresh /metrics'}</span>
            </button>
            <button type="button" className="btn" onClick={() => void handleCopy()}>
              <Copy size={12} />
              <span>{copied ? 'Copied' : 'Copy'}</span>
            </button>
          </div>
        </div>
        <div className="module-body">
          <pre className="raw-terminal">{metricsText}</pre>
        </div>
      </section>
    </>
  );
};
