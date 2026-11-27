import React, { useMemo, useState } from 'react';
import { KeyRound, Search, ShieldCheck, ShieldX } from 'lucide-react';
import { signHmacRequest, verifyHmacRequest } from '../api/client';
import { HmacVerifyResponse, StateSnapshot } from '../types/pulsegate';

interface TracesHmacViewProps {
  state: StateSnapshot;
}

export const TracesHmacView: React.FC<TracesHmacViewProps> = ({ state }) => {
  const [statusFilter, setStatusFilter] = useState<'ALL' | '2xx' | '429' | '5xx'>('ALL');
  const [upstreamFilter, setUpstreamFilter] = useState<string>('ALL');
  const [searchQuery, setSearchQuery] = useState<string>('');

  // HMAC Verifier State
  const [secret, setSecret] = useState('pg_demo_signing_key_9f8e7d');
  const [method, setMethod] = useState('POST');
  const [path, setPath] = useState('/proxy/v1/orders');
  const [body, setBody] = useState('{"orderId":"ord-8841","secret":"tok_live_9911"}');
  const [signature, setSignature] = useState('');
  const [timestamp, setTimestamp] = useState('');
  const [hmacBusy, setHmacBusy] = useState(false);
  const [hmacError, setHmacError] = useState<string | null>(null);
  const [verifyRes, setVerifyRes] = useState<HmacVerifyResponse | null>(null);

  const filteredTraces = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return state.traces.filter((t) => {
      if (statusFilter === '2xx' && (t.statusCode < 200 || t.statusCode >= 300)) return false;
      if (statusFilter === '429' && t.statusCode !== 429) return false;
      if (statusFilter === '5xx' && t.statusCode < 500) return false;
      if (upstreamFilter !== 'ALL' && t.upstreamId !== upstreamFilter) return false;
      if (q && !t.id.toLowerCase().includes(q) && !t.path.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [state.traces, statusFilter, upstreamFilter, searchQuery]);

  const handleSign = async () => {
    setHmacBusy(true);
    setHmacError(null);
    try {
      const signed = await signHmacRequest({ secret, method, path, body });
      setSignature(signed.signature);
      setTimestamp(signed.timestamp);
      const verified = await verifyHmacRequest({
        secret,
        method,
        path,
        body,
        signature: signed.signature,
        timestamp: signed.timestamp,
        replayWindowSec: state.policy.replayWindowSec,
      });
      setVerifyRes(verified);
    } catch (err) {
      setHmacError(err instanceof Error ? err.message : 'Sign failed');
    } finally {
      setHmacBusy(false);
    }
  };

  const handleVerify = async (overrideTs?: string) => {
    setHmacBusy(true);
    setHmacError(null);
    try {
      const tsToUse = overrideTs ?? timestamp;
      const verified = await verifyHmacRequest({
        secret,
        method,
        path,
        body,
        signature,
        timestamp: tsToUse,
        replayWindowSec: state.policy.replayWindowSec,
      });
      setVerifyRes(verified);
    } catch (err) {
      setHmacError(err instanceof Error ? err.message : 'Verify failed');
    } finally {
      setHmacBusy(false);
    }
  };

  const handleSimulateReplay = async () => {
    const staleTs = String(Math.floor(Date.now() / 1000) - 420);
    setTimestamp(staleTs);
    await handleVerify(staleTs);
  };

  return (
    <>
      <div className="view-header">
        <div>
          <h1 className="page-title">Latency, Traces &amp; HMAC Security</h1>
          <p className="page-subtitle">
            Inspect per-request routing traces and validate HMAC-SHA256 replay protection &amp; log redaction.
          </p>
        </div>
        <div className="mono" style={{ fontSize: '12px', color: 'var(--text-muted)' }}>
          p50 {state.percentiles.p50.toFixed(1)}ms · p95 {state.percentiles.p95.toFixed(1)}ms · p99{' '}
          {state.percentiles.p99.toFixed(1)}ms
        </div>
      </div>

      <div className="equal-split">
        {/* Filterable Trace Table */}
        <section className="rack-module" aria-label="Request Trace Inspector">
          <div className="module-header">
            <h2 className="section-title">Request Trace Log ({filteredTraces.length})</h2>
            <div className="btn-row" style={{ gap: '6px' }}>
              {(['ALL', '2xx', '429', '5xx'] as const).map((st) => (
                <button
                  key={st}
                  type="button"
                  className={`btn ${statusFilter === st ? 'btn-primary' : ''}`}
                  style={{ padding: '4px 9px', fontSize: '11.5px' }}
                  onClick={() => setStatusFilter(st)}
                >
                  {st}
                </button>
              ))}
            </div>
          </div>

          <div className="module-body" style={{ paddingBottom: '10px', gap: '10px' }}>
            <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
              <div style={{ flex: '1 1 180px', position: 'relative' }}>
                <Search
                  size={13}
                  style={{
                    position: 'absolute',
                    left: '10px',
                    top: '50%',
                    transform: 'translateY(-50%)',
                    color: 'var(--text-muted)',
                  }}
                />
                <input
                  type="text"
                  aria-label="Search trace ID or path"
                  className="input-field"
                  style={{ paddingLeft: '30px' }}
                  placeholder="Filter trace ID or /path..."
                  value={searchQuery}
                  onChange={(e) => setSearchQuery(e.target.value)}
                />
              </div>

              <select
                aria-label="Filter by upstream node"
                className="select-field"
                style={{ flex: '0 0 190px' }}
                value={upstreamFilter}
                onChange={(e) => setUpstreamFilter(e.target.value)}
              >
                <option value="ALL">All Upstreams</option>
                {state.upstreams.map((u) => (
                  <option key={u.id} value={u.id}>
                    {u.id}
                  </option>
                ))}
                <option value="gateway-limiter">gateway-limiter</option>
              </select>
            </div>
          </div>

          <div className="table-scroll" style={{ maxHeight: '460px', overflowY: 'auto' }}>
            <table className="data-table">
              <thead>
                <tr>
                  <th>Trace ID</th>
                  <th>Upstream</th>
                  <th>Status</th>
                  <th>Latency</th>
                  <th>Limiter</th>
                  <th>Path</th>
                </tr>
              </thead>
              <tbody>
                {filteredTraces.length === 0 ? (
                  <tr>
                    <td colSpan={6} style={{ color: 'var(--text-muted)', textAlign: 'center', padding: '18px' }}>
                      No matching traces for current filters.
                    </td>
                  </tr>
                ) : (
                  filteredTraces.slice(0, 60).map((t) => {
                    const cls =
                      t.statusCode === 429
                        ? 'pill-warn'
                        : t.statusCode >= 500
                        ? 'pill-danger'
                        : 'pill-ok';
                    return (
                      <tr key={t.id}>
                        <td className="mono">{t.id}</td>
                        <td className="mono">{t.upstreamId}</td>
                        <td>
                          <span className={`status-pill ${cls}`}>{t.statusCode}</span>
                        </td>
                        <td className="mono">{t.latencyMs.toFixed(1)} ms</td>
                        <td
                          className="mono"
                          style={{
                            color:
                              t.limiterDecision === 'ALLOW' ? 'var(--status-ok)' : 'var(--status-warn)',
                          }}
                        >
                          {t.limiterDecision}
                        </td>
                        <td className="mono" style={{ color: 'var(--text-muted)' }}>
                          {t.method} {t.path}
                        </td>
                      </tr>
                    );
                  })
                )}
              </tbody>
            </table>
          </div>
        </section>

        {/* Interactive HMAC-SHA256 Signer & Verifier */}
        <section className="rack-module" aria-label="HMAC Verification Tester">
          <div className="module-header">
            <h2 className="section-title">
              <KeyRound size={15} />
              <span>HMAC-SHA256 Verifier (/api/hmac/verify)</span>
            </h2>
            <span className="mono" style={{ fontSize: '11.5px', color: 'var(--text-muted)' }}>
              Replay Window: &plusmn;{state.policy.replayWindowSec}s
            </span>
          </div>

          <div className="module-body">
            <div className="control-group">
              <label className="control-label" htmlFor="hmac-secret">
                Signing Secret
              </label>
              <input
                id="hmac-secret"
                type="text"
                className="input-field mono"
                value={secret}
                onChange={(e) => setSecret(e.target.value)}
              />
            </div>

            <div style={{ display: 'grid', gridTemplateColumns: '110px 1fr', gap: '8px' }}>
              <div className="control-group">
                <label className="control-label" htmlFor="hmac-method">
                  Method
                </label>
                <select
                  id="hmac-method"
                  className="select-field mono"
                  value={method}
                  onChange={(e) => setMethod(e.target.value)}
                >
                  <option value="POST">POST</option>
                  <option value="GET">GET</option>
                  <option value="PUT">PUT</option>
                </select>
              </div>
              <div className="control-group">
                <label className="control-label" htmlFor="hmac-path">
                  Request Path
                </label>
                <input
                  id="hmac-path"
                  type="text"
                  className="input-field mono"
                  value={path}
                  onChange={(e) => setPath(e.target.value)}
                />
              </div>
            </div>

            <div className="control-group">
              <label className="control-label" htmlFor="hmac-body">
                Payload Body (Contains sample secret field to test redaction)
              </label>
              <textarea
                id="hmac-body"
                className="textarea-field"
                value={body}
                onChange={(e) => setBody(e.target.value)}
              />
            </div>

            <div style={{ display: 'grid', gridTemplateColumns: '1fr 140px', gap: '8px' }}>
              <div className="control-group">
                <label className="control-label" htmlFor="hmac-sig">
                  X-Pulse-Signature (Hex)
                </label>
                <input
                  id="hmac-sig"
                  type="text"
                  className="input-field mono"
                  placeholder="Click Sign Request or paste hex..."
                  value={signature}
                  onChange={(e) => setSignature(e.target.value)}
                />
              </div>
              <div className="control-group">
                <label className="control-label" htmlFor="hmac-ts">
                  X-Pulse-Timestamp
                </label>
                <input
                  id="hmac-ts"
                  type="text"
                  className="input-field mono"
                  placeholder="Unix sec"
                  value={timestamp}
                  onChange={(e) => setTimestamp(e.target.value)}
                />
              </div>
            </div>

            <div className="btn-row">
              <button
                type="button"
                className="btn btn-primary"
                disabled={hmacBusy}
                onClick={() => void handleSign()}
              >
                <span>Sign &amp; Verify</span>
              </button>
              <button
                type="button"
                className="btn"
                disabled={hmacBusy}
                onClick={() => void handleVerify()}
              >
                <span>Verify Current</span>
              </button>
              <button
                type="button"
                className="btn btn-danger"
                disabled={hmacBusy || !signature}
                onClick={() => void handleSimulateReplay()}
              >
                <span>Test Expired Replay (-420s)</span>
              </button>
            </div>

            {hmacError && <div className="alert-banner">{hmacError}</div>}

            {verifyRes && (
              <div
                style={{
                  border: `1px solid ${verifyRes.valid ? 'rgba(16,185,129,0.45)' : 'rgba(239,68,68,0.45)'}`,
                  borderRadius: '4px',
                  background: 'var(--bg-canvas)',
                  padding: '12px',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: '8px',
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span className={`status-pill ${verifyRes.valid ? 'pill-ok' : 'pill-danger'}`}>
                    {verifyRes.valid ? <ShieldCheck size={13} /> : <ShieldX size={13} />}
                    <span>{verifyRes.valid ? 'SIGNATURE VERIFIED' : `REJECTED: ${verifyRes.reason}`}</span>
                  </span>
                  <span className="mono" style={{ fontSize: '11.5px', color: 'var(--text-muted)' }}>
                    skew: {verifyRes.timestampSkew}s
                  </span>
                </div>

                <div className="mono" style={{ fontSize: '11.5px', color: 'var(--text-muted)' }}>
                  Redacted Log Preview:
                </div>
                <pre className="raw-terminal" style={{ maxHeight: '140px' }}>
                  {JSON.stringify(
                    {
                      headers: verifyRes.redactedHeaders,
                      body: verifyRes.redactedBody,
                      digest: verifyRes.canonicalDigest,
                    },
                    null,
                    2
                  )}
                </pre>
              </div>
            )}
          </div>
        </section>
      </div>
    </>
  );
};
