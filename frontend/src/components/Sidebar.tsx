import React from 'react';
import { Activity, GitBranch, ListFilter, LucideIcon, ShieldAlert } from 'lucide-react';
import { ViewId } from '../types/pulsegate';

interface SidebarProps {
  activeView: ViewId;
  onSelectView: (view: ViewId) => void;
  activePreset: string;
  onSelectPreset: (preset: string) => void;
  clientKey: string;
  busy: boolean;
}

const NAV_ITEMS: Array<{ id: ViewId; label: string; icon: LucideIcon }> = [
  { id: 'traffic', label: 'Traffic & Limiters', icon: Activity },
  { id: 'mesh', label: 'Upstream Mesh', icon: GitBranch },
  { id: 'traces', label: 'Latency & Traces', icon: ListFilter },
  { id: 'policy', label: 'Policy & Alerts', icon: ShieldAlert },
];

const PRESETS: Array<{ id: string; name: string; spec: string }> = [
  { id: 'balanced_edge', name: 'Balanced Edge', spec: 'TB 25c · 8/s · EWMA' },
  { id: 'burst_guard', name: 'Burst Guard', spec: 'SW 15c · 2000ms · EWMA' },
  { id: 'strict_mesh', name: 'Strict Mesh', spec: 'TB 12c · 4/s · WRR · T2' },
];

export const Sidebar: React.FC<SidebarProps> = ({
  activeView,
  onSelectView,
  activePreset,
  onSelectPreset,
  clientKey,
  busy,
}) => {
  return (
    <aside className="console-rail" aria-label="Control Plane Navigation">
      <div className="rail-brand">
        <div className="brand-mark" aria-hidden="true">
          <svg width="16" height="16" viewBox="0 0 16 16" fill="none">
            <path
              d="M1.5 9H4.2L5.8 3.5L8.2 12.5L10.3 6.5L11.8 9H14.5"
              stroke="#F59E0B"
              strokeWidth="1.6"
              strokeLinecap="square"
              strokeLinejoin="miter"
            />
          </svg>
        </div>
        <div>
          <div className="brand-title">PulseGate</div>
          <div className="brand-sub">v1.4 // EDGE-GW</div>
        </div>
      </div>

      <div className="rail-section">
        <div className="rail-section-label">Operational Views</div>
        <nav className="rail-nav" aria-label="Primary Views">
          {NAV_ITEMS.map((item) => {
            const Icon = item.icon;
            const active = activeView === item.id;
            return (
              <button
                key={item.id}
                type="button"
                className={`rail-nav-btn ${active ? 'is-active' : ''}`}
                onClick={() => onSelectView(item.id)}
                aria-current={active ? 'page' : undefined}
              >
                <Icon size={15} strokeWidth={1.9} />
                <span>{item.label}</span>
              </button>
            );
          })}
        </nav>
      </div>

      <div className="rail-section">
        <div className="rail-section-label">Cluster Presets</div>
        <div className="rail-presets">
          {PRESETS.map((preset) => {
            const active = activePreset === preset.id;
            return (
              <button
                key={preset.id}
                type="button"
                disabled={busy}
                className={`preset-btn ${active ? 'is-active' : ''}`}
                onClick={() => onSelectPreset(preset.id)}
              >
                <span className="preset-name">
                  <span>{preset.name}</span>
                  {active && (
                    <span className="mono" style={{ color: 'var(--accent-primary)', fontSize: '10.5px' }}>
                      ACTIVE
                    </span>
                  )}
                </span>
                <span className="preset-desc">{preset.spec}</span>
              </button>
            );
          })}
        </div>
      </div>

      <div className="rail-footer">
        <div className="rail-meta-row">
          <span>PROBE KEY</span>
          <span style={{ color: 'var(--text-primary)' }}>{clientKey}</span>
        </div>
        <div className="rail-meta-row">
          <span>DATA PLANE</span>
          <span style={{ color: 'var(--status-ok)' }}>GO-CORE ACTIVE</span>
        </div>
      </div>
    </aside>
  );
};

export const MobileSwitcher: React.FC<{
  activeView: ViewId;
  onSelectView: (view: ViewId) => void;
}> = ({ activeView, onSelectView }) => {
  return (
    <nav className="mobile-switcher" aria-label="Mobile View Switcher">
      {NAV_ITEMS.map((item) => {
        const Icon = item.icon;
        const active = activeView === item.id;
        return (
          <button
            key={item.id}
            type="button"
            className={`mobile-tab ${active ? 'is-active' : ''}`}
            onClick={() => onSelectView(item.id)}
            aria-current={active ? 'page' : undefined}
          >
            <Icon size={14} strokeWidth={1.9} />
            <span>{item.label}</span>
          </button>
        );
      })}
    </nav>
  );
};
