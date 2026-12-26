CREATE TABLE IF NOT EXISTS bitget_executions (
    client_oid VARCHAR(32) PRIMARY KEY,
    analysis_id VARCHAR(36) NOT NULL,
    symbol VARCHAR(40) NOT NULL,
    status VARCHAR(20) NOT NULL,
    exchange_order_id VARCHAR(64),
    created_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_bitget_executions_analysis_id
    ON bitget_executions (analysis_id);

CREATE INDEX IF NOT EXISTS idx_bitget_executions_symbol
    ON bitget_executions (symbol);
