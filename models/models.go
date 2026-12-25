package models

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// FlexibleRiskReward mem-parse risk_reward dari JSON berupa angka atau string (LLM kadang mengembalikan teks).
type FlexibleRiskReward float64

func (f FlexibleRiskReward) Float64() float64 { return float64(f) }

func (f *FlexibleRiskReward) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || string(b) == "null" {
		*f = 0
		return nil
	}
	var n float64
	if err := json.Unmarshal(b, &n); err == nil {
		if math.IsNaN(n) || math.IsInf(n, 0) {
			*f = 0
		} else {
			*f = FlexibleRiskReward(n)
		}
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*f = FlexibleRiskReward(parseRiskRewardFromString(s))
	return nil
}

// parseRiskRewardFromString mengambil satu angka rasio dari string seperti "2.5" atau "1:1.5/1:2.5/1:4.0".
func parseRiskRewardFromString(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}
	parts := strings.Split(s, "/")
	var nums []float64
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if i := strings.LastIndex(p, ":"); i >= 0 {
			p = p[i+1:]
		}
		p = strings.TrimSpace(p)
		if v, err := strconv.ParseFloat(p, 64); err == nil {
			nums = append(nums, v)
		}
	}
	if len(nums) > 0 {
		sum := 0.0
		for _, n := range nums {
			sum += n
		}
		return sum / float64(len(nums))
	}
	// Fallback: ambil angka desimal pertama dari teks bebas
	re := regexp.MustCompile(`-?\d+\.?\d*`)
	for _, m := range re.FindAllString(s, -1) {
		if v, err := strconv.ParseFloat(m, 64); err == nil && v > 0 {
			return v
		}
	}
	return 2.5
}

// =============================================
// BINANCE DATA MODELS
// =============================================

// KlineData merepresentasikan satu candlestick dari Binance
type KlineData struct {
	OpenTime  int64
	Open      float64
	High      float64
	Low       float64
	Close     float64
	Volume    float64
	CloseTime int64
}

// TickerData merepresentasikan data 24hr ticker dari Binance
type TickerData struct {
	Symbol             string `json:"symbol"`
	PriceChange        string `json:"priceChange"`
	PriceChangePercent string `json:"priceChangePercent"`
	LastPrice          string `json:"lastPrice"`
	HighPrice          string `json:"highPrice"`
	LowPrice           string `json:"lowPrice"`
	Volume             string `json:"volume"`
	QuoteVolume        string `json:"quoteVolume"`
}

// =============================================
// INDICATOR MODELS
// =============================================

// IndicatorResult menyimpan hasil kalkulasi semua indikator teknikal
type IndicatorResult struct {
	// Existing indicators
	SMA20      float64 `json:"sma20"`
	SMA50      float64 `json:"sma50"`
	RSI14      float64 `json:"rsi14"`
	MACD       float64 `json:"macd"`
	MACDSignal float64 `json:"macd_signal"`
	MACDHist   float64 `json:"macd_histogram"`
	BBUpper    float64 `json:"bb_upper"`
	BBMiddle   float64 `json:"bb_middle"`
	BBLower    float64 `json:"bb_lower"`
	// Enhanced indicators
	EMA9      float64 `json:"ema9"`
	EMA21     float64 `json:"ema21"`
	StochRSIK float64 `json:"stoch_rsi_k"` // Stochastic RSI %K
	StochRSID float64 `json:"stoch_rsi_d"` // Stochastic RSI %D (signal)
	WilliamsR float64 `json:"williams_r"`  // Williams %R (-100..0)
	ATR       float64 `json:"atr"`         // Average True Range
	VWAP      float64 `json:"vwap"`        // Volume Weighted Average Price
	OBV       float64 `json:"obv"`         // On-Balance Volume
	// v3 additions
	ADX         float64 `json:"adx"`          // Average Directional Index (trend strength 0-100)
	FundingRate float64 `json:"funding_rate"` // Binance Futures funding rate (0 jika tidak tersedia)
}

// =============================================
// RESPONSE MODELS
// =============================================

// AnalysisResponse adalah response utama endpoint /analyze
type AnalysisResponse struct {
	Symbol     string          `json:"symbol"`
	Timeframe  string          `json:"timeframe"`
	Price      float64         `json:"price"`
	Change24h  float64         `json:"change_24h_percent"`
	High24h    float64         `json:"high_24h"`
	Low24h     float64         `json:"low_24h"`
	Volume     float64         `json:"volume"`
	Indicators IndicatorResult `json:"indicators"`
	// Futures Signal
	Signal     string    `json:"signal"`     // LONG | SHORT | WAIT
	Confidence int       `json:"confidence"` // 0-100
	Reasoning  string    `json:"reasoning"`
	Entry      float64   `json:"entry"`       // Rekomendasi harga entry
	StopLoss   float64   `json:"stop_loss"`   // Stop loss
	TP1        float64   `json:"tp1"`         // Take profit 1 (konservatif)
	TP2        float64   `json:"tp2"`         // Take profit 2 (moderat)
	TP3        float64   `json:"tp3"`         // Take profit 3 (agresif)
	Leverage   int       `json:"leverage"`    // Leverage rekomendasi (max 20x)
	RiskReward float64   `json:"risk_reward"` // Rasio risk/reward
	AnalyzedAt time.Time `json:"analyzed_at"`
}

// PriceResponse adalah response untuk endpoint /price
type PriceResponse struct {
	Symbol    string  `json:"symbol"`
	Price     float64 `json:"price"`
	Change24h float64 `json:"change_24h_percent"`
	High24h   float64 `json:"high_24h"`
	Low24h    float64 `json:"low_24h"`
	Volume    float64 `json:"volume"`
}

// TrendingCoin adalah data untuk endpoint /trending
type TrendingCoin struct {
	Symbol    string  `json:"symbol"`
	Price     float64 `json:"price"`
	Change24h float64 `json:"change_24h_percent"`
	Volume    float64 `json:"volume_usd"`
}

// KlineResponse adalah response untuk endpoint /klines
type KlineResponse struct {
	Symbol    string      `json:"symbol"`
	Timeframe string      `json:"timeframe"`
	Klines    []KlineData `json:"klines"`
}

// =============================================
// DATABASE MODEL (GORM)
// =============================================

// AnalysisHistory menyimpan history analisis ke Supabase
type AnalysisHistory struct {
	ID         uint    `json:"id" gorm:"primaryKey;autoIncrement"`
	Symbol     string  `json:"symbol" gorm:"not null;index;size:20"`
	Timeframe  string  `json:"timeframe" gorm:"not null;size:10"`
	Price      float64 `json:"price" gorm:"not null"`
	Change24h  float64 `json:"change_24h"`
	Volume     float64 `json:"volume"`
	Signal     string  `json:"signal" gorm:"not null;size:10"` // BUY, SELL, HOLD
	Confidence int     `json:"confidence"`
	Reasoning  string  `json:"reasoning" gorm:"type:text"`
	// Indikator
	RSI14      float64 `json:"rsi14"`
	SMA20      float64 `json:"sma20"`
	SMA50      float64 `json:"sma50"`
	MACD       float64 `json:"macd"`
	MACDSignal float64 `json:"macd_signal"`
	BBUpper    float64 `json:"bb_upper"`
	BBLower    float64 `json:"bb_lower"`
	// Timestamps
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName override nama tabel Supabase
func (AnalysisHistory) TableName() string {
	return "analysis_history"
}

// =============================================
// V2 MODELS - Pattern Recognition
// =============================================

// PatternResult menyimpan hasil analisis candlestick pattern dan level harga
type PatternResult struct {
	CandlePatterns   []string  `json:"candle_patterns"`   // e.g. ["BullishEngulfing", "Hammer"]
	PatternBias      string    `json:"pattern_bias"`      // BULLISH | BEARISH | NEUTRAL
	SupportLevels    []float64 `json:"support_levels"`    // level support terdekat
	ResistanceLevels []float64 `json:"resistance_levels"` // level resistance terdekat
	// v3 additions
	RSIDivergence  string `json:"rsi_divergence"`  // BULLISH | BEARISH | NONE
	MACDDivergence string `json:"macd_divergence"` // BULLISH | BEARISH | NONE
	// Pivot Points (Classic Floor Trader)
	PivotPoint float64 `json:"pivot"`
	R1         float64 `json:"r1"`
	R2         float64 `json:"r2"`
	S1         float64 `json:"s1"`
	S2         float64 `json:"s2"`
	// Fibonacci Retracement
	Fib236 float64 `json:"fibonacci_236"`
	Fib382 float64 `json:"fibonacci_382"`
	Fib500 float64 `json:"fibonacci_500"`
	Fib618 float64 `json:"fibonacci_618"`
	Fib786 float64 `json:"fibonacci_786"`
}

// =============================================
// V2 MODELS - Quantitative Scoring
// =============================================

// QuantScore menyimpan skor kuantitatif matematis 0-100
type QuantScore struct {
	Total           int    `json:"total"`            // 0-100
	TrendScore      int    `json:"trend_score"`      // 0-30
	MomentumScore   int    `json:"momentum_score"`   // 0-25
	VolumeScore     int    `json:"volume_score"`     // 0-20
	VolatilityScore int    `json:"volatility_score"` // 0-15
	PatternScore    int    `json:"pattern_score"`    // 0-10
	Signal          string `json:"signal"`           // LONG | SHORT | WAIT
	Grade           string `json:"grade"`            // A+ | A | B+ | B | C | D
	MarketRegime    string `json:"market_regime"`    // TRENDING | RANGING | TRANSITION
}

// =============================================
// V2 MODELS - Multi-Timeframe Analysis
// =============================================

// TimeframeAnalysis menyimpan hasil analisis satu timeframe
type TimeframeAnalysis struct {
	Timeframe  string          `json:"timeframe"`
	Signal     string          `json:"signal"`
	QuantScore int             `json:"quant_score"`
	Indicators IndicatorResult `json:"indicators"`
}

// MTFAnalysis menyimpan konfluensi analisis multi-timeframe
type MTFAnalysis struct {
	TF15m           TimeframeAnalysis `json:"timeframe_15m"`
	TF1h            TimeframeAnalysis `json:"timeframe_1h"`
	TF4h            TimeframeAnalysis `json:"timeframe_4h"`
	TF1d            TimeframeAnalysis `json:"timeframe_1d"`     // macro filter only, tidak masuk confluence count
	DailyBias       string            `json:"daily_bias"`       // BULLISH | BEARISH | NEUTRAL (dari TF1d)
	Confluence      string            `json:"confluence"`       // STRONG_LONG | LONG | NEUTRAL | SHORT | STRONG_SHORT
	ConfluenceCount int               `json:"confluence_count"` // 0-3 timeframes yang setuju (15m, 1h, 4h)
}

// =============================================
// V2 MODELS - AI Analysis
// =============================================

// AIAnalysisResult adalah hasil analisis AI (Claude atau GPT-4o)
type AIAnalysisResult struct {
	Model      string  `json:"model"`      // "claude-sonnet-4-6" atau "gpt-4o"
	Signal     string  `json:"signal"`     // LONG | SHORT | WAIT
	Confidence int     `json:"confidence"` // 0-100
	Reasoning  string  `json:"reasoning"`
	Entry      float64 `json:"entry"`
	StopLoss   float64 `json:"stop_loss"`
	TP1        float64 `json:"tp1"`
	TP2        float64 `json:"tp2"`
	TP3        float64 `json:"tp3"`
	Leverage   int                `json:"leverage"`
	RiskReward FlexibleRiskReward `json:"risk_reward"`
}

// =============================================
// V2 MODELS - Full Response
// =============================================

// AnalysisResponseV2 adalah response endpoint /api/crypto/analyze-v2/:symbol
type AnalysisResponseV2 struct {
	Symbol    string  `json:"symbol"`
	Timeframe string  `json:"timeframe"`
	Price     float64 `json:"price"`
	Change24h float64 `json:"change_24h_percent"`
	High24h   float64 `json:"high_24h"`
	Low24h    float64 `json:"low_24h"`
	Volume    float64 `json:"volume"`
	// Analysis layers
	Indicators      IndicatorResult  `json:"indicators"`
	Patterns        PatternResult    `json:"patterns"`
	QuantScore      QuantScore       `json:"quant_score"`
	MTF             MTFAnalysis      `json:"mtf_analysis"`
	AIAnalysis      AIAnalysisResult `json:"ai_analysis"`
	FinalSignal     string           `json:"final_signal"`
	FinalConfidence int              `json:"final_confidence"`
	AnalyzedAt      time.Time        `json:"analyzed_at"`
}

// =============================================
// V2 DATABASE MODEL (GORM)
// =============================================

// AnalysisHistoryV2 menyimpan history analisis v2 ke Supabase
type AnalysisHistoryV2 struct {
	ID          uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	Symbol      string    `json:"symbol" gorm:"not null;index;size:20"`
	Timeframe   string    `json:"timeframe" gorm:"not null;size:10"`
	Price       float64   `json:"price" gorm:"not null"`
	Change24h   float64   `json:"change_24h"`
	Volume      float64   `json:"volume"`
	Signal      string    `json:"signal" gorm:"not null;size:10"`
	Confidence  int       `json:"confidence"`
	QuantTotal  int       `json:"quant_total"`
	QuantSignal string    `json:"quant_signal" gorm:"size:10"`
	AIModel     string    `json:"ai_model" gorm:"size:30"`
	Reasoning   string    `json:"reasoning" gorm:"type:text"`
	Confluence  string    `json:"confluence" gorm:"size:20"`
	RSI14       float64   `json:"rsi14"`
	EMA9        float64   `json:"ema9"`
	EMA21       float64   `json:"ema21"`
	ATR         float64   `json:"atr"`
	OBV         float64   `json:"obv"`
	PatternBias string    `json:"pattern_bias" gorm:"size:10"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TableName override nama tabel untuk v2
func (AnalysisHistoryV2) TableName() string {
	return "analysis_history_v2"
}

// SignalOutcome menyimpan hasil evaluasi pasca-sinyal untuk horizon tertentu.
type SignalOutcome struct {
	ID          uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	AnalysisID  uint      `json:"analysis_id" gorm:"not null;uniqueIndex"`
	Symbol      string    `json:"symbol" gorm:"not null;index;size:20"`
	Timeframe   string    `json:"timeframe" gorm:"not null;size:10"`
	Signal      string    `json:"signal" gorm:"not null;size:10"`
	EntryPrice  float64   `json:"entry_price" gorm:"not null"`
	Confidence  int       `json:"confidence"`
	Return1h    float64   `json:"return_1h" gorm:"column:return_1h"`
	Return4h    float64   `json:"return_4h" gorm:"column:return_4h"`
	Return24h   float64   `json:"return_24h" gorm:"column:return_24h"`
	MFE         float64   `json:"mfe"`
	MAE         float64   `json:"mae"`
	Label       string    `json:"label" gorm:"size:10"` // WIN | LOSS | NEUTRAL | PENDING
	EvaluatedAt time.Time `json:"evaluated_at"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (SignalOutcome) TableName() string {
	return "signal_outcomes"
}

type ConfidenceBucket struct {
	Range        string  `json:"range"`
	TotalSignals int     `json:"total_signals"`
	WinRate      float64 `json:"win_rate"`
	AvgReturn4h  float64 `json:"avg_return_4h"`
}

type PerformanceResponse struct {
	Symbol             string             `json:"symbol"`
	Timeframe          string             `json:"timeframe,omitempty"`
	LookbackDays       int                `json:"lookback_days"`
	TotalSignals       int                `json:"total_signals"`
	Wins               int                `json:"wins"`
	Losses             int                `json:"losses"`
	Neutrals           int                `json:"neutrals"`
	WinRate            float64            `json:"win_rate"`
	ExpectancyReturn4h float64            `json:"expectancy_return_4h"`
	AvgMFE             float64            `json:"avg_mfe"`
	AvgMAE             float64            `json:"avg_mae"`
	Buckets            []ConfidenceBucket `json:"confidence_buckets"`
	GeneratedAt        time.Time          `json:"generated_at"`
}

type ScanCandidate struct {
	Symbol          string  `json:"symbol"`
	Price           float64 `json:"price"`
	Change24h       float64 `json:"change_24h_percent"`
	Volume          float64 `json:"volume"`
	FinalSignal     string  `json:"final_signal"`
	FinalConfidence int     `json:"final_confidence"`
	QuantScore      int     `json:"quant_score"`
	AIModel         string  `json:"ai_model"`
	Reasoning       string  `json:"reasoning"`
}

type ScanResponse struct {
	Timeframe      string          `json:"timeframe"`
	UniverseSize   int             `json:"universe_size"`
	Scanned        int             `json:"scanned"`
	TradableCount  int             `json:"tradable_count"`
	MinConfidence  int             `json:"min_confidence"`
	SignalMode     string          `json:"signal_mode"`
	SortBy         string          `json:"sort_by"`
	CacheHit       bool            `json:"cache_hit"`
	Candidates     []ScanCandidate `json:"candidates"`
	SkippedSymbols []string        `json:"skipped_symbols"`
	ScannedAt      time.Time       `json:"scanned_at"`
}

type ScanSnapshot struct {
	ID            uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	Timeframe     string    `json:"timeframe" gorm:"not null;size:10"`
	UniverseSize  int       `json:"universe_size"`
	Scanned       int       `json:"scanned"`
	TradableCount int       `json:"tradable_count"`
	MinConfidence int       `json:"min_confidence"`
	SignalMode    string    `json:"signal_mode" gorm:"size:10"`
	Payload       string    `json:"payload" gorm:"type:text"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (ScanSnapshot) TableName() string {
	return "scan_snapshots"
}

// =============================================
// GPT INTERNAL MODELS

// =============================================

// GPTAnalysisResult adalah hasil parsing response GPT untuk futures trading
type GPTAnalysisResult struct {
	Signal     string  `json:"signal"`     // LONG | SHORT | WAIT
	Confidence int     `json:"confidence"` // 0-100
	Reasoning  string  `json:"reasoning"`
	Entry      float64 `json:"entry"`       // Harga entry rekomendasi
	StopLoss   float64 `json:"stop_loss"`   // Stop loss
	TP1        float64 `json:"tp1"`         // Take profit 1
	TP2        float64 `json:"tp2"`         // Take profit 2
	TP3        float64 `json:"tp3"`         // Take profit 3
	Leverage   int                `json:"leverage"`    // Leverage rekomendasi
	RiskReward FlexibleRiskReward `json:"risk_reward"` // Risk/Reward ratio
}

// ErrorResponse untuk response error API
type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}
