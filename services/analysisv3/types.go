// Package analysisv3 implements the isolated, uncalibrated futures pipeline.
// Legacy services intentionally retain their original behavior.
package analysisv3

import (
	"context"
	"fmt"
	"time"

	"api-trade/models"
)

const StrategyVersion = "futures-v3.5"
const PromptVersion = "validator-v3.2"
const MinExecuteStrength = 57 // execute only when signal_strength > 56

var timeframes = []string{"15m", "1h", "4h", "1d"}

func Duration(tf string) (time.Duration, bool) {
	d, ok := map[string]time.Duration{"15m": 15 * time.Minute, "1h": time.Hour, "4h": 4 * time.Hour, "1d": 24 * time.Hour}[tf]
	return d, ok
}

type Error struct {
	Code    string
	Message string
	Status  int
}

func (e *Error) Error() string                       { return e.Message }
func failure(code, message string, status int) error { return &Error{code, message, status} }

type Instrument struct {
	Exchange       string `json:"exchange"`
	MarketType     string `json:"market_type"`
	Symbol         string `json:"symbol"`
	QuoteCurrency  string `json:"quote_currency"`
	SettleCurrency string `json:"settle_currency"`
	TickSize       string `json:"tick_size"`
}

type Ticker struct {
	Symbol        string    `json:"symbol"`
	Last          float64   `json:"last"`
	Bid           float64   `json:"bid"`
	Ask           float64   `json:"ask"`
	Volume24h     float64   `json:"volume_24h_usdt"`
	Mark          *float64  `json:"mark_price"`
	Index         *float64  `json:"index_price"`
	Funding       *float64  `json:"funding_rate"`
	NextFunding   *int64    `json:"next_funding_at_ms"`
	AsOf          time.Time `json:"as_of"`
	Missing       []string  `json:"missing"`
	Invalid       []string  `json:"invalid"`
	Change24h     *float64  `json:"-"`
	High24h       *float64  `json:"-"`
	Low24h        *float64  `json:"-"`
	BaseVolume24h *float64  `json:"-"`
}

type Market interface {
	Instrument(context.Context, string) (Instrument, error)
	Ticker(context.Context, string) (Ticker, error)
	Candles(context.Context, string, string, time.Time) ([]models.KlineData, error)
	Universe(context.Context, int, string) ([]string, error)
}

type Quality struct {
	Status      string     `json:"status"`
	Reasons     []string   `json:"reasons"`
	CandleCount int        `json:"candle_count"`
	LastClose   *time.Time `json:"last_close"`
}

// Override the legacy numeric funding field: missing v3 funding must remain null.
type IndicatorValues struct {
	*models.IndicatorResult
	Funding *float64 `json:"funding_rate"`
}

type Frame struct {
	Timeframe      string                `json:"timeframe"`
	Quality        Quality               `json:"quality"`
	Indicators     *IndicatorValues      `json:"indicators"`
	Patterns       *models.PatternResult `json:"patterns"`
	Signal         string                `json:"signal"`
	DirectionScore int                   `json:"direction_score"`
	Strength       int                   `json:"signal_strength"`
}

type TradePlan struct {
	Signal     string     `json:"signal"`
	Entry      float64    `json:"entry"`
	StopLoss   float64    `json:"stop_loss"`
	Targets    [3]float64 `json:"targets"`
	RiskReward [3]float64 `json:"risk_reward"`
	RRBasis    string     `json:"rr_basis"`
	EntryBasis string     `json:"entry_basis"`
}

type Validation struct {
	Status   string `json:"status"`
	Provider string `json:"provider,omitempty"`
	Verdict  string `json:"verdict,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

type Validator interface {
	Validate(context.Context, *Analysis) Validation
}
type Store interface {
	Save(context.Context, *Analysis) error
}

type Analysis struct {
	ID                string           `json:"analysis_id"`
	Instrument        Instrument       `json:"instrument"`
	Timeframe         string           `json:"timeframe"`
	AsOf              time.Time        `json:"as_of"`
	AnalyzedAt        time.Time        `json:"analyzed_at"`
	StrategyVersion   string           `json:"strategy_version"`
	PromptVersion     string           `json:"prompt_version"`
	CalibrationStatus string           `json:"calibration_status"`
	Ticker            Ticker           `json:"ticker"`
	Frames            map[string]Frame `json:"timeframes"`
	DirectionScore    int              `json:"direction_score"`
	Strength          int              `json:"signal_strength"`
	Grade             string           `json:"grade"`
	DailyBias         string           `json:"daily_bias"`
	Supporting        []string         `json:"supporting_timeframes"`
	Opposing          []string         `json:"opposing_timeframes"`
	Reasons           []string         `json:"reasons"`
	AI                Validation       `json:"ai"`
	Signal            string           `json:"final_signal"`
	Plan              *TradePlan       `json:"trade_plan"`
	Persistence       string           `json:"persistence"`
}

func (a *Analysis) wait(reason string) {
	a.Signal = "WAIT"
	a.Plan = nil
	a.Reasons = append(a.Reasons, reason)
}

type ScanOptions struct {
	Timeframe     string `json:"timeframe"`
	UniverseLimit int    `json:"universe_limit"`
	Top           int    `json:"top"`
	MinStrength   int    `json:"min_strength"`
	SignalMode    string `json:"signal_mode"`
	SortBy        string `json:"sort_by"`
	Universe      string `json:"universe"`
	ForExecution  bool   `json:"-"`
}

func (o ScanOptions) Validate() error {
	if _, ok := Duration(o.Timeframe); !ok {
		return failure("INVALID_TIMEFRAME", "supported: 15m, 1h, 4h, 1d", 400)
	}
	if o.UniverseLimit < 1 || o.UniverseLimit > 100 || o.Top < 1 || o.Top > 40 || o.MinStrength < 0 || o.MinStrength > 100 {
		return failure("INVALID_QUERY", "universe_limit: 1..100, top: 1..40, min_strength: 0..100", 400)
	}
	if o.SignalMode != "all" && o.SignalMode != "long" && o.SignalMode != "short" {
		return failure("INVALID_QUERY", "signal_mode: all, long, short", 400)
	}
	if o.SortBy != "strength" && o.SortBy != "volume" {
		return failure("INVALID_QUERY", "sort_by: strength, volume", 400)
	}
	if o.Universe != "popular" && o.Universe != "gainer" && o.Universe != "loser" && o.Universe != "new" {
		return failure("INVALID_QUERY", "universe: popular, gainer, loser, new", 400)
	}
	return nil
}
func (o ScanOptions) key() string {
	return fmt.Sprintf("%s|%s|%d|%d|%d|%s|%s|%s|exec=%t", StrategyVersion, o.Timeframe, o.UniverseLimit, o.Top, o.MinStrength, o.SignalMode, o.SortBy, o.Universe, o.ForExecution)
}

type Skipped struct {
	Symbol string `json:"symbol"`
	Reason string `json:"reason"`
}

type NearMiss struct {
	Symbol   string   `json:"symbol"`
	Primary  string   `json:"primary_signal"`
	Strength int      `json:"signal_strength"`
	Reasons  []string `json:"reasons"`
}

type Scan struct {
	Options       ScanOptions    `json:"options"`
	AsOf          time.Time      `json:"as_of"`
	CompletedAt   time.Time      `json:"completed_at"`
	UniverseSize  int            `json:"universe_size"`
	Scanned       int            `json:"scanned"`
	TradableCount int            `json:"tradable_count"`
	Candidates    []*Analysis    `json:"candidates"`
	Skipped       []Skipped      `json:"skipped"`
	WaitSummary   map[string]int `json:"wait_summary"`
	NearMisses    []NearMiss     `json:"near_misses"`
	Partial       bool           `json:"partial"`
	CacheHit      bool           `json:"cache_hit"`
}
