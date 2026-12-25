-- =============================================
-- Migration 003: Signal Outcomes (Post-Trade Labeling)
-- Jalankan manual di Supabase SQL Editor jika diperlukan
-- =============================================

CREATE TABLE IF NOT EXISTS signal_outcomes (
    id            BIGSERIAL PRIMARY KEY,
    analysis_id   BIGINT          NOT NULL UNIQUE REFERENCES analysis_history_v2(id) ON DELETE CASCADE,
    symbol        VARCHAR(20)     NOT NULL,
    timeframe     VARCHAR(10)     NOT NULL,
    signal        VARCHAR(10)     NOT NULL, -- LONG | SHORT | WAIT
    entry_price   DECIMAL(30, 10) NOT NULL,
    confidence    INTEGER         DEFAULT 0 CHECK (confidence >= 0 AND confidence <= 100),
    return_1h     DECIMAL(10, 4)  DEFAULT 0,
    return_4h     DECIMAL(10, 4)  DEFAULT 0,
    return_24h    DECIMAL(10, 4)  DEFAULT 0,
    mfe           DECIMAL(10, 4)  DEFAULT 0,
    mae           DECIMAL(10, 4)  DEFAULT 0,
    label         VARCHAR(10)     DEFAULT 'PENDING', -- WIN | LOSS | NEUTRAL | PENDING
    evaluated_at  TIMESTAMPTZ     DEFAULT NOW(),
    created_at    TIMESTAMPTZ     DEFAULT NOW(),
    updated_at    TIMESTAMPTZ     DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_outcomes_symbol_time ON signal_outcomes(symbol, timeframe, evaluated_at DESC);
CREATE INDEX IF NOT EXISTS idx_outcomes_label       ON signal_outcomes(label);

CREATE OR REPLACE FUNCTION update_signal_outcomes_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trigger_signal_outcomes_updated_at ON signal_outcomes;
CREATE TRIGGER trigger_signal_outcomes_updated_at
    BEFORE UPDATE ON signal_outcomes
    FOR EACH ROW
    EXECUTE FUNCTION update_signal_outcomes_updated_at();
