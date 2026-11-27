import React, { useCallback, useEffect, useState } from 'react';
import {
  fetchState,
  resetEngine,
  simulateBurst,
  toggleUpstream,
  updatePolicy,
} from './api/client';
import { MobileSwitcher, Sidebar } from './components/Sidebar';
import { TopBar } from './components/TopBar';
import { TrafficView } from './components/TrafficView';
import { UpstreamMeshView } from './components/UpstreamMeshView';
import { TracesHmacView } from './components/TracesHmacView';
import { PolicyAlertsView } from './components/PolicyAlertsView';
import { PolicyPatch, StateSnapshot, ViewId } from './types/pulsegate';

const CLIENT_KEY = 'client:ops-probe-01';

export const App: React.FC = () => {
  const [activeView, setActiveView] = useState<ViewId>('traffic');
  const [state, setState] = useState<StateSnapshot | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [lastBurstInfo, setLastBurstInfo] = useState<string | null>(null);

  const loadInitial = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const snap = await fetchState();
      setState(snap);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to reach PulseGate engine');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadInitial();
  }, [loadInitial]);

  useEffect(() => {
    window.scrollTo({ top: 0, behavior: 'auto' });
  }, [activeView]);

  const handleUpdatePolicy = async (patch: PolicyPatch) => {
    if (!state) return;
    setBusy(true);
    setError(null);
    try {
      const next = await updatePolicy(patch);
      setState(next);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Policy update failed');
    } finally {
      setBusy(false);
    }
  };

  const handleSelectPreset = async (clusterPreset: string) => {
    await handleUpdatePolicy({ clusterPreset, resetLimiter: true });
    setLastBurstInfo(`Preset "${clusterPreset}" applied and rate-limit buckets re-armed.`);
  };

  const handleSimulateBurst = async (count: number) => {
    if (!state) return;
    setBusy(true);
    setError(null);
    try {
      const res = await simulateBurst({
        count,
        clientKey: CLIENT_KEY,
        policy: state.policy,
        upstreams: state.upstreams,
      });
      setState(res.state);
      setLastBurstInfo(
        `Batch ${res.simulatedCount} req -> 2xx: ${res.outcomes.ok2xx} | 429: ${res.outcomes.throttled429} | 5xx: ${res.outcomes.failed5xx}`
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Burst simulation failed');
    } finally {
      setBusy(false);
    }
  };

  const handleReset = async () => {
    setBusy(true);
    setError(null);
    try {
      const next = await resetEngine();
      setState(next);
      setLastBurstInfo('Telemetry buffer and limiter counters reset.');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Reset failed');
    } finally {
      setBusy(false);
    }
  };

  const handleInjectFaultAndVerify = async (nodeId: string) => {
    if (!state) return;
    setBusy(true);
    setError(null);
    try {
      const toggled = await toggleUpstream({
        id: nodeId,
        action: 'inject_fault',
        faultRate: 0.95,
        tripCircuit: true,
        policy: state.policy,
        upstreams: state.upstreams,
      });
      const sim = await simulateBurst({
        count: 15,
        clientKey: 'client:mesh-failover-probe',
        policy: toggled.policy,
        upstreams: toggled.upstreams,
      });
      setState(sim.state);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Fault injection failed');
    } finally {
      setBusy(false);
    }
  };

  const handleRecoverAndVerify = async (nodeId: string) => {
    if (!state) return;
    setBusy(true);
    setError(null);
    try {
      const recovered = await toggleUpstream({
        id: nodeId,
        action: 'recover',
        policy: state.policy,
        upstreams: state.upstreams,
      });
      const sim = await simulateBurst({
        count: 10,
        clientKey: 'client:mesh-recovery-probe',
        policy: recovered.policy,
        upstreams: recovered.upstreams,
      });
      setState(sim.state);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Node recovery failed');
    } finally {
      setBusy(false);
    }
  };

  const handleUpstreamAction = async (
    nodeId: string,
    action: 'trip_circuit' | 'reset_circuit' | 'probe'
  ) => {
    if (!state) return;
    setBusy(true);
    setError(null);
    try {
      const next = await toggleUpstream({
        id: nodeId,
        action,
        policy: state.policy,
        upstreams: state.upstreams,
      });
      setState(next);
    } catch (err) {
      setError(err instanceof Error ? err.message : `Upstream action ${action} failed`);
    } finally {
      setBusy(false);
    }
  };

  if (loading && !state) {
    return (
      <div
        style={{
          minHeight: '100vh',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          background: 'var(--bg-canvas)',
          color: 'var(--text-muted)',
          fontFamily: 'var(--font-mono)',
          fontSize: '13px',
        }}
      >
        INITIALIZING PULSEGATE CONTROL PLANE...
      </div>
    );
  }

  if (!state) {
    return (
      <div
        style={{
          minHeight: '100vh',
          display: 'flex',
          flexDirection: 'column',
          gap: '12px',
          alignItems: 'center',
          justifyContent: 'center',
          background: 'var(--bg-canvas)',
          padding: '24px',
        }}
      >
        <div className="alert-banner">
          <span>Engine connection error: {error ?? 'No response from /api/state'}</span>
          <button type="button" className="btn btn-primary" onClick={() => void loadInitial()}>
            Retry
          </button>
        </div>
      </div>
    );
  }

  return (
    <div className="console-shell">
      <Sidebar
        activeView={activeView}
        onSelectView={setActiveView}
        activePreset={state.policy.clusterPreset}
        onSelectPreset={(p) => void handleSelectPreset(p)}
        clientKey={CLIENT_KEY}
        busy={busy}
      />

      <div className="console-main">
        <TopBar state={state} />
        <MobileSwitcher activeView={activeView} onSelectView={setActiveView} />

        <main className="console-workspace">
          {error && (
            <div className="alert-banner" role="alert">
              <span>{error}</span>
              <button type="button" className="btn" onClick={() => setError(null)}>
                Dismiss
              </button>
            </div>
          )}

          {activeView === 'traffic' && (
            <TrafficView
              state={state}
              busy={busy}
              lastBurstInfo={lastBurstInfo}
              onUpdatePolicy={handleUpdatePolicy}
              onSimulateBurst={handleSimulateBurst}
              onReset={handleReset}
            />
          )}

          {activeView === 'mesh' && (
            <UpstreamMeshView
              state={state}
              busy={busy}
              onInjectFaultAndVerify={handleInjectFaultAndVerify}
              onRecoverAndVerify={handleRecoverAndVerify}
              onUpstreamAction={handleUpstreamAction}
              onRunVerificationBurst={() => handleSimulateBurst(20)}
            />
          )}

          {activeView === 'traces' && <TracesHmacView state={state} />}

          {activeView === 'policy' && (
            <PolicyAlertsView
              state={state}
              busy={busy}
              onUpdatePolicy={handleUpdatePolicy}
            />
          )}
        </main>
      </div>
    </div>
  );
};

export default App;
