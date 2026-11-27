-- PulseGate Control Plane & Audit Schema

CREATE TABLE IF NOT EXISTS gateway_policies (
    id                  BIGSERIAL PRIMARY KEY,
    cluster_preset      VARCHAR(64) NOT NULL UNIQUE,
    algorithm           VARCHAR(32) NOT NULL CHECK (algorithm IN ('token_bucket', 'sliding_window')),
    capacity            INTEGER NOT NULL CHECK (capacity > 0),
    refill_rate         DOUBLE PRECISION NOT NULL CHECK (refill_rate > 0),
    window_ms           BIGINT NOT NULL CHECK (window_ms >= 100),
    lb_algorithm        VARCHAR(32) NOT NULL CHECK (lb_algorithm IN ('ewma', 'weighted_round_robin')),
    failure_threshold   INTEGER NOT NULL CHECK (failure_threshold > 0),
    cooldown_ms         BIGINT NOT NULL CHECK (cooldown_ms >= 200),
    half_open_probes    INTEGER NOT NULL CHECK (half_open_probes > 0),
    max_retries         INTEGER NOT NULL DEFAULT 2 CHECK (max_retries >= 0),
    replay_window_sec   BIGINT NOT NULL DEFAULT 300 CHECK (replay_window_sec > 0),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS request_audit_logs (
    id                  BIGSERIAL PRIMARY KEY,
    trace_id            VARCHAR(64) NOT NULL,
    client_key          VARCHAR(128) NOT NULL,
    http_method         VARCHAR(16) NOT NULL,
    request_path        TEXT NOT NULL,
    upstream_id         VARCHAR(64) NOT NULL,
    status_code         INTEGER NOT NULL,
    latency_ms          DOUBLE PRECISION NOT NULL,
    limiter_decision    VARCHAR(32) NOT NULL,
    limiter_algorithm   VARCHAR(32) NOT NULL,
    circuit_state       VARCHAR(16) NOT NULL,
    retries             INTEGER NOT NULL DEFAULT 0,
    hmac_verified       BOOLEAN NOT NULL DEFAULT FALSE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_created_at
    ON request_audit_logs (created_at DESC);

CREATE INDEX IF NOT EXISTS idx_audit_logs_upstream_status
    ON request_audit_logs (upstream_id, status_code);

CREATE INDEX IF NOT EXISTS idx_audit_logs_client_key
    ON request_audit_logs (client_key, created_at DESC);

INSERT INTO gateway_policies (
    cluster_preset,
    algorithm,
    capacity,
    refill_rate,
    window_ms,
    lb_algorithm,
    failure_threshold,
    cooldown_ms,
    half_open_probes,
    max_retries,
    replay_window_sec
) VALUES
    ('balanced_edge', 'token_bucket', 25, 8.0, 2000, 'ewma', 4, 8000, 2, 2, 300),
    ('burst_guard', 'sliding_window', 15, 6.0, 2000, 'ewma', 4, 8000, 2, 2, 300),
    ('strict_mesh', 'token_bucket', 12, 4.0, 2000, 'weighted_round_robin', 2, 10000, 2, 2, 300)
ON CONFLICT (cluster_preset) DO NOTHING;
