import React, { useMemo, useState } from 'react';
import { MetricsSummary, Percentiles, TraceRecord } from '../types/pulsegate';

interface LatencyChartProps {
  traces: TraceRecord[];
  percentiles: Percentiles;
  summary: MetricsSummary;
}

export const LatencyChart: React.FC<LatencyChartProps> = ({
  traces,
  percentiles,
  summary,
}) => {
  const [hovered, setHovered] = useState<TraceRecord | null>(null);

  const samples = useMemo(() => {
    // Traces arrive newest-first; reverse oldest->newest for chronological oscilloscope plot.
    return [...traces].slice(0, 60).reverse();
  }, [traces]);

  const width = 680;
  const height = 220;
  const padLeft = 44;
  const padRight = 14;
  const padTop = 16;
  const padBottom = 26;
  const plotW = width - padLeft - padRight;
  const plotH = height - padTop - padBottom;

  const maxLatency = useMemo(() => {
    let peak = Math.max(percentiles.p99 || 0, 80);
    for (const s of samples) {
      if (s.latencyMs > peak) peak = s.latencyMs;
    }
    return Math.ceil(peak / 20) * 20;
  }, [samples, percentiles.p99]);

  const yFor = (ms: number) => {
    const clamped = Math.max(0, Math.min(ms, maxLatency));
    return padTop + plotH - (clamped / maxLatency) * plotH;
  };

  const colorFor = (status: number) => {
    if (status === 429) return '#FB923C';
    if (status >= 500) return '#EF4444';
    return '#10B981';
  };

  const total = Math.max(summary.totalRequests, 1);
  const w2xx = (summary.total2xx / total) * 100;
  const w429 = (summary.total429 / total) * 100;
  const w5xx = (summary.total5xx / total) * 100;

  const activeSample = hovered ?? (samples.length > 0 ? samples[samples.length - 1] : null);

  return (
    <div className="rack-module">
      <div className="module-header">
        <h2 className="section-title">Latency Oscilloscope &amp; Status Distribution</h2>
        <div className="mono" style={{ fontSize: '12px', color: 'var(--text-muted)' }}>
          {activeSample ? (
            <span>
              <strong style={{ color: 'var(--text-primary)' }}>{activeSample.id}</strong> ·{' '}
              {activeSample.upstreamId} ·{' '}
              <span style={{ color: colorFor(activeSample.statusCode) }}>{activeSample.statusCode}</span> ·{' '}
              {activeSample.latencyMs.toFixed(1)}ms
            </span>
          ) : (
            'NO SAMPLES'
          )}
        </div>
      </div>

      <div className="module-body">
        <div style={{ width: '100%', overflow: 'hidden' }}>
          <svg
            viewBox={`0 0 ${width} ${height}`}
            width="100%"
            height="220"
            role="img"
            aria-label="Request latency histogram across recent 60 traces"
            style={{
              display: 'block',
              background: '#111315',
              border: '1px solid #2B313B',
              borderRadius: '4px',
            }}
          >
            {/* Horizontal reference grid lines */}
            {[0, 0.25, 0.5, 0.75, 1].map((frac) => {
              const val = Math.round(maxLatency * frac);
              const y = yFor(val);
              return (
                <g key={frac}>
                  <line
                    x1={padLeft}
                    y1={y}
                    x2={width - padRight}
                    y2={y}
                    stroke="#232830"
                    strokeWidth="1"
                  />
                  <text
                    x={padLeft - 6}
                    y={y + 4}
                    textAnchor="end"
                    fill="#9CA3AF"
                    fontSize="10"
                    fontFamily="JetBrains Mono, monospace"
                  >
                    {val}
                  </text>
                </g>
              );
            })}

            {/* P95 reference threshold line */}
            {percentiles.count > 0 && (
              <g>
                <line
                  x1={padLeft}
                  y1={yFor(percentiles.p95)}
                  x2={width - padRight}
                  y2={yFor(percentiles.p95)}
                  stroke="#F59E0B"
                  strokeWidth="1"
                  strokeDasharray="4 3"
                />
                <text
                  x={width - padRight - 2}
                  y={Math.max(yFor(percentiles.p95) - 4, padTop + 10)}
                  textAnchor="end"
                  fill="#F59E0B"
                  fontSize="10"
                  fontFamily="JetBrains Mono, monospace"
                >
                  p95 {percentiles.p95.toFixed(1)}ms
                </text>
              </g>
            )}

            {/* Sample bars */}
            {samples.map((s, idx) => {
              const slotW = plotW / Math.max(samples.length, 20);
              const barW = Math.max(Math.min(slotW * 0.65, 14), 3);
              const x = padLeft + idx * slotW + (slotW - barW) / 2;
              const y = yFor(s.latencyMs);
              const barH = Math.max(padTop + plotH - y, 2);
              const fill = colorFor(s.statusCode);
              const isSelected = activeSample?.id === s.id;

              return (
                <g key={s.id}>
                  <rect
                    x={x}
                    y={y}
                    width={barW}
                    height={barH}
                    rx="1"
                    fill={fill}
                    opacity={isSelected ? 1 : 0.82}
                    stroke={isSelected ? '#F3F4F6' : 'none'}
                    strokeWidth={isSelected ? 1 : 0}
                    style={{ cursor: 'crosshair' }}
                    onMouseEnter={() => setHovered(s)}
                  />
                </g>
              );
            })}

            {/* Axis caption */}
            <text
              x={padLeft}
              y={height - 7}
              fill="#9CA3AF"
              fontSize="10"
              fontFamily="JetBrains Mono, monospace"
            >
              OLDER TRACE &larr; LAST {samples.length} REQUESTS &rarr; NEWEST (ms)
            </text>
          </svg>
        </div>

        {/* Status Distribution Bar */}
        <div className="control-group">
          <div className="control-label-row">
            <span className="control-label">Status Class Breakdown (All Recorded Traffic)</span>
            <span className="mono" style={{ fontSize: '12px', color: 'var(--text-muted)' }}>
              Total: <strong style={{ color: 'var(--text-primary)' }}>{summary.totalRequests}</strong>
            </span>
          </div>
          <div className="dist-bar" aria-label="Status code distribution">
            <div className="dist-seg-ok" style={{ width: `${w2xx}%` }} title={`2xx: ${summary.total2xx}`} />
            <div className="dist-seg-warn" style={{ width: `${w429}%` }} title={`429: ${summary.total429}`} />
            <div className="dist-seg-danger" style={{ width: `${w5xx}%` }} title={`5xx: ${summary.total5xx}`} />
          </div>
          <div className="signal-meta" style={{ justifyContent: 'space-between' }}>
            <span style={{ color: 'var(--status-ok)' }}>
              2xx OK: {summary.total2xx} ({summary.ratio2xxPct.toFixed(1)}%)
            </span>
            <span style={{ color: 'var(--status-warn)' }}>
              429 THROTTLED: {summary.total429} ({summary.ratio429Pct.toFixed(1)}%)
            </span>
            <span style={{ color: 'var(--status-danger)' }}>
              5xx FAILED: {summary.total5xx} ({summary.ratio5xxPct.toFixed(1)}%)
            </span>
          </div>
        </div>
      </div>
    </div>
  );
};
