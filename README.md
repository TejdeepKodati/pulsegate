# PulseGate

**PulseGate** is a high-throughput distributed API gateway, sharded rate limiter, circuit breaker, and real-time telemetry console built in **Go 1.22** with a **React 18 + TypeScript + Vite** operational control plane.

## Architecture Overview

PulseGate separates the low-latency data plane (`internal/*`) from presentation and deployment entrypoints (`cmd/pulsegate` for standalone/container execution and `api/index.go` for stateless serverless deployment):

```text
Client Request
  │
  ├─► Sharded Limiter (internal/limiter) ──[429 + Retry-After]──► Telemetry Ring
  │     • FNV-1a sharded Token Bucket or Sliding Window Log
  │
  ├─► HMAC-SHA256 & Redaction (internal/security) ──[401 Replay/Sig]
  │     • X-Pulse-Signature + X-Pulse-Timestamp (±300s window)
  │
  ├─► Balancer + Retry + Circuit Breaker (internal/balancer + internal/breaker)
  │     • EWMA latency-aware scoring or Smooth Weighted Round-Robin
  │     • 3-state circuit breaker (CLOSED / OPEN / HALF_OPEN)
  │     • Bounded retries with exponential backoff + jitter
  │
  └─► Telemetry & Alerting (internal/telemetry)
        • Lock-protected ring buffer, exact p50/p95/p99, /metrics Prometheus exposition
```

## Key Design Trade-Offs

### 1. Token Bucket vs. Sliding Window Log
| Dimension | Sharded Token Bucket | Sharded Sliding Window Log |
| :--- | :--- | :--- |
| **Memory per Key** | O(1) — stores only `tokens` + `lastRefill` | O(N) — stores timestamps up to `capacity` |
| **Burst Behavior** | Permits configured burst up to `capacity`, smoothing steady refill (`refillRate`) | Strictly enforces `<= capacity` requests across any rolling `windowMs` |
| **Lock Contention** | Mitigated via 32 FNV-1a shards (`sync.Mutex` per shard) | Same 32-shard topology; slices compacted on cutoff eviction |
| **Best Fit** | High-throughput edge APIs tolerating brief spikes | Strict compliance or downstream-protective endpoints |

### 2. 3-State Circuit Breaker (`CLOSED` / `OPEN` / `HALF_OPEN`)
- **CLOSED**: Traffic passes freely; consecutive upstream errors increment until `failureThreshold` is reached, tripping to `OPEN` and writing an immutable audit event.
- **OPEN**: Requests fail fast without hitting the degraded upstream until `cooldownMs` elapses.
- **HALF_OPEN**: Automatically admits up to `halfOpenMaxProbes` probe requests. All probes succeeding restores `CLOSED`; any failed probe immediately re-trips `OPEN` and resets cooldown.

### 3. EWMA Latency-Aware vs. Smooth Weighted Round-Robin
- **EWMA (`alpha = 0.3`)**: Continuously weights recent upstream latency samples (`ewma = 0.3 * sample + 0.7 * ewma`) combined with active request count and node weight. Naturally shifts load away from slow/degraded zones before circuits even trip.
- **Weighted Round-Robin**: Deterministic Nginx-style smooth WRR proportional distribution when predictable capacity splitting across heterogeneous instance sizes is required.

### 4. Stateless Serverless Hydration (`api/index.go`)
- Because serverless runtimes can cold-start across requests, `/api/simulate` and `/api/upstream/toggle` accept optional `policy` and `upstreams` state snapshots from the UI and hydrate the Go engine before executing traffic, ensuring consistent live simulations on both persistent servers and serverless deployments.

## HTTP API & Gateway Endpoints

| Endpoint | Method | Purpose |
| :--- | :--- | :--- |
| `/api/health`, `/health` | `GET` | Liveness status, version, uptime |
| `/api/state` | `GET` | Complete engine snapshot (policy, limiter, upstreams, traces, quantiles, alerts, audit log) |
| `/api/simulate` | `POST` | Runs a traffic burst (`count`, optional `policy` & `upstreams`) through the real Go pipeline |
| `/api/policy` | `GET`, `POST` | Reads or updates limiter, balancer, breaker, or cluster preset (`balanced_edge`, `burst_guard`, `strict_mesh`) |
| `/api/upstream/toggle` | `POST` | Injects faults (`inject_fault`), recovers nodes (`recover`), trips/resets circuits, or triggers probes |
| `/api/hmac/verify` | `POST` | Signs (`action: "sign"`) or verifies (`action: "verify"`) HMAC-SHA256 requests with replay window & secret redaction |
| `/api/metrics`, `/metrics` | `GET` | Prometheus 0.0.4 text exposition |
| `/proxy/*` | `*` | Live HTTP reverse proxy enforcing rate limiting, optional HMAC check, retries, and circuit breaking |

## Local Development

### Prerequisites
- Go 1.22+
- Node.js 20+

### Run Backend & Frontend Separately (Hot Reload)
```bash
# Terminal 1: Start Go gateway engine on :8081
go run ./cmd/pulsegate

# Terminal 2: Start Vite UI on :5173 (proxies /api, /metrics, /health -> :8081)
cd frontend
npm install
npm run dev
```

### Build Single-Binary Production Bundle
```bash
cd frontend && npm ci && npm run build && cd ..
go build -o pulsegate ./cmd/pulsegate
./pulsegate
```
Open `http://localhost:8081`.

## Docker Compose Deployment

Launches **PulseGate** (`:8081`), **PostgreSQL 16** (`:5432`, auto-seeded via `migrations/001_init.sql`), and **Redis 7** (`:6379`):

```bash
docker compose up --build
```

## Verification, Tests & Benchmarks

Run all Go unit & concurrency tests:
```bash
go vet ./...
go test -v ./...
# On Linux/macOS or 64-bit CGO toolchains:
go test -race -v ./...
```

Run frontend typecheck & production build:
```bash
cd frontend && npm ci && npm run build
```

### Observed Benchmark Results (Windows `amd64`, AMD Ryzen 7 4800H)

Command: `go test -bench=. -benchmem -run=^$ ./internal/...`

| Benchmark | Iterations | Latency / Op | Bytes / Op | Allocs / Op |
| :--- | ---: | ---: | ---: | ---: |
| `BenchmarkCircuitBreakerAllow-16` | 22,067,869 | **53.84 ns/op** | 0 B/op | 0 allocs/op |
| `BenchmarkTokenBucketParallel-16` | 6,174,204 | **194.1 ns/op** | 16 B/op | 1 allocs/op |
| `BenchmarkSlidingWindowParallel-16` | 6,121,948 | **195.7 ns/op** | 16 B/op | 1 allocs/op |
| `BenchmarkBalancerSelectEWMA-16` | 5,999,730 | **200.8 ns/op** | 80 B/op | 1 allocs/op |
| `BenchmarkHMACVerify-16` | 882,787 | **1,376 ns/op** | 976 B/op | 15 allocs/op |

## License

MIT
