import React from 'react';
import { StateSnapshot } from '../types/pulsegate';

interface TopBarProps {
  state: StateSnapshot;
}

export const TopBar: React.FC<TopBarProps> = ({ state }) => {
  const circuit = state.globalCircuit;
  const circuitPillClass =
    circuit === 'OPEN' ? 'pill-danger' : circuit === 'HALF_OPEN' ? 'pill-warn' : 'pill-ok';

  const algoLabel =
    state.policy.algorithm === 'sliding_window' ? 'SLIDING_WINDOW' : 'TOKEN_BUCKET';

  return (
    <header className="console-topbar">
      <div className="topbar-telemetry">
        <div className="topbar-item">
          <span className="topbar-label">AGG RPS</span>
          <span className="topbar-value">{state.metricsSummary.aggregateRps.toFixed(1)} req/s</span>
        </div>

        <span className="topbar-sep" aria-hidden="true" />

        <div className="topbar-item">
          <span className="topbar-label">LIMITER</span>
          <span className="topbar-value" style={{ color: 'var(--accent-primary)' }}>
            {algoLabel}
          </span>
        </div>

        <span className="topbar-sep" aria-hidden="true" />

        <div className="topbar-item">
          <span className="topbar-label">CIRCUIT</span>
          <span className={`status-pill ${circuitPillClass}`}>
            <span className="dot" aria-hidden="true" />
            <span>{circuit}</span>
          </span>
        </div>
      </div>

      <div className="topbar-right">
        <a
          className="credit-link"
          href="https://github.com/TejdeepKodati/pulsegate"
          target="_blank"
          rel="noopener noreferrer"
        >
          made with <span className="credit-heart" aria-hidden="true">{'\u2665'}</span> by Tejdeep
        </a>
      </div>
    </header>
  );
};
