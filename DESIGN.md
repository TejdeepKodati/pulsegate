# PulseGate Design Specification

## Visual Concept
**Precision Rack-Mount Signal Console**: An industrial graphite telemetry and traffic-control plane modeled after hardware network analyzers and service-mesh control planes. Instead of decorative SaaS cards or glowing gradients, the interface relies on crisp 1px structural rules, tabular monospace readouts, and an unmistakable distinction between healthy traffic, rate-limited drops, and tripped circuit breakers.

## Palette (Semantic Roles)
- **Canvas Background (`--bg-canvas`)**: `#111315` (deep industrial graphite)
- **Rail / Header Surface (`--bg-rail`)**: `#16191D` (recessed hardware panel)
- **Workspace Surface (`--bg-surface`)**: `#1C2026` (elevated operational module)
- **Muted / Input Surface (`--bg-muted`)**: `#232830` (interactive controls & table zebra stripes)
- **Hairline Border (`--border-subtle`)**: `#2B313B` (crisp 1px structural dividers)
- **Primary Text (`--text-primary`)**: `#F3F4F6` (high-contrast legible copy, >12:1 on canvas)
- **Muted Text (`--text-muted`)**: `#9CA3AF` (secondary metadata & timestamps, >5.5:1 on surface)
- **Primary Signal Accent (`--accent-primary`)**: `#F59E0B` (signal amber for active controls, burst highlights, and primary CTAs; paired with `#111315` text)
- **Healthy / Success (`--status-ok`)**: `#10B981` (closed circuit, 2xx responses, healthy upstream)
- **Warning / Throttled (`--status-warn`)**: `#FB923C` (half-open probe, 429 rate-limited traffic)
- **Fault / Danger (`--status-danger`)**: `#EF4444` (open circuit breaker, 5xx upstream failure)

## Typography
- **Display, Metrics & Code**: `JetBrains Mono` (400, 500, 600, 700) with `font-variant-numeric: tabular-nums` for RPS counters, latency percentiles (p50/p95/p99), token bucket state, and trace IDs.
- **Body & Controls**: `IBM Plex Sans` (400, 500, 600) for clear, compact operational labels, descriptions, and navigation.
- **Type Scale**: Page title `20px / 600`, Section header `15px / 600`, Metric KPI readout `26px / 700`, Body/table `13.5px / 400`, Micro badge/timestamp `12px / 500`.

## Layout and Navigation Model
- **Desktop (>= 1024px)**: Fixed left navigation rail (`236px` wide) housing product mark, 4 operational view links (`Traffic & Limiters`, `Upstream Mesh`, `Latency & Traces`, `Policy & Alerts`), and quick cluster preset switches. Right main column has a sticky top status bar (`56px` height) displaying live aggregate RPS, active rate-limit algorithm, global circuit state, and the exact top-right credit link `made with ♥ by Tejdeep` pointing to the GitHub repository.
- **Mobile (< 1024px)**: Left rail collapses into a compact top horizontal view switcher below the sticky header; all tables scroll horizontally inside contained wrappers (`overflow-x: auto`) and split panes stack cleanly without clipping or horizontal page overflow.
- **Density & Proportions**: Dense operational grid (`8px` / `16px` rhythm), sharp `4px` corners (`border-radius: 4px`), no drop shadows, 1px borders encoding hierarchy. Interactive controls (rate-limit slider, burst injector, upstream fault toggle) live directly alongside the SVG latency histogram and live request trace log.

## Why This Fits PulseGate
API gateways and distributed rate limiters are operated by backend and platform engineers diagnosing throughput bottlenecks, 429 spikes, and upstream failovers. A low-glare graphite oscilloscope console with tabular monospace metrics and high-contrast amber/emerald/red signal states makes traffic behavior scannable in milliseconds without visual fatigue.
