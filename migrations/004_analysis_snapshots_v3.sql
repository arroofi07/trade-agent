-- Apply explicitly before enabling ANALYSIS_V3_ENABLED. No legacy data is changed.
CREATE TABLE IF NOT EXISTS analysis_snapshots_v3 (
    id VARCHAR(36) PRIMARY KEY,
    symbol VARCHAR(40) NOT NULL,
    timeframe VARCHAR(10) NOT NULL,
    strategy_version VARCHAR(40) NOT NULL,
    prompt_version VARCHAR(40) NOT NULL,
    as_of TIMESTAMPTZ NOT NULL,
    payload JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_analysis_snapshots_v3_symbol_time
    ON analysis_snapshots_v3(symbol, as_of DESC);
