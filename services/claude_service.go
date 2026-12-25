package services

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"api-trade/config"
	"api-trade/models"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// ClaudeService menangani komunikasi dengan Anthropic Claude
type ClaudeService struct {
	client anthropic.Client
	model  string
}

// NewClaudeService membuat instance baru ClaudeService
func NewClaudeService(cfg *config.Config) *ClaudeService {
	opts := []option.RequestOption{
		option.WithAPIKey(cfg.ClaudeKey),
	}
	if cfg.ClaudeBaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.ClaudeBaseURL))
	}

	client := anthropic.NewClient(opts...)

	model := cfg.ClaudeModel
	if model == "" {
		model = "claude-sonnet-4-6"
	}

	return &ClaudeService{
		client: client,
		model:  model,
	}
}

// AnalyzeV2 memvalidasi sinyal kuantitatif dengan Claude AI
func (s *ClaudeService) AnalyzeV2(
	symbol string,
	timeframe string,
	price float64,
	change24h float64,
	volume float64,
	indicators *models.IndicatorResult,
	patterns *models.PatternResult,
	quant *models.QuantScore,
	dailyBias string,
) (*models.AIAnalysisResult, error) {

	systemPrompt := s.buildSystemPrompt(quant)
	userPrompt := s.buildEnhancedContext(symbol, timeframe, price, change24h, volume, indicators, patterns, quant, dailyBias)

	message, err := s.client.Messages.New(context.Background(), anthropic.MessageNewParams{
		Model:     anthropic.Model(s.model),
		MaxTokens: int64(600),
		System: []anthropic.TextBlockParam{
			{Text: systemPrompt},
		},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(userPrompt)),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("Claude API error: %w", err)
	}

	if len(message.Content) == 0 {
		return nil, fmt.Errorf("Claude tidak memberikan response")
	}

	rawContent := message.Content[0].Text
	cleaned := stripMarkdownJSON(rawContent)

	var result models.AIAnalysisResult
	if err := json.Unmarshal([]byte(cleaned), &result); err != nil {
		return nil, fmt.Errorf("gagal parse response Claude: %s | error: %w", rawContent, err)
	}

	// Set model name
	result.Model = s.model

	// Normalisasi signal
	result.Signal = normalizeSignal(result.Signal)

	// Clamp confidence
	if result.Confidence < 0 {
		result.Confidence = 0
	}
	if result.Confidence > 100 {
		result.Confidence = 100
	}

	// Clamp leverage
	if result.Leverage < 1 {
		result.Leverage = 1
	}
	if result.Leverage > 20 {
		result.Leverage = 20
	}

	return &result, nil
}

// buildSystemPrompt membuat system prompt dengan Chain-of-Thought framework
func (s *ClaudeService) buildSystemPrompt(quant *models.QuantScore) string {
	regimeNote := ""
	switch quant.MarketRegime {
	case "TRENDING":
		regimeNote = "\n⚡ REGIME TRENDING (ADX>25): Prioritaskan EMA/MACD alignment. RSI bisa overbought lama — jangan terlalu dini SHORT."
	case "RANGING":
		regimeNote = "\n⚡ REGIME RANGING (ADX<20): Prioritaskan RSI/StochRSI level. EMA crossover sering false signal di sideways."
	}

	return fmt.Sprintf(`Kamu adalah ahli analisis teknikal crypto yang bertugas MEMVALIDASI sinyal kuantitatif, bukan men-generate ulang dari nol.

SISTEM KUANTITATIF TELAH MENGHITUNG:
- Total Score: %d/100 | Signal: %s | Grade: %s | Market Regime: %s%s

FRAMEWORK VALIDASI (ikuti langkah ini):
1. TREND: EMA9 > EMA21 > SMA50? (bullish stack) atau terbalik?
2. REGIME: ADX > 25 = trending (trend reliable), ADX < 20 = ranging (oscillator lebih penting)
3. MOMENTUM: RSI di zona mana? Stoch RSI arah crossover?
4. DIVERGENCE: Ada RSI/MACD divergence? Ini sinyal PENTING jika ada — WAJIB sebutkan di reasoning!
5. VOLUME: OBV trending ke arah signal? Harga di atas/bawah VWAP?
6. MTF + DAILY: Daily bias mendukung signal atau berlawanan?
7. RISIKO: Skenario negatif apa yang bisa invalidasi setup ini?
8. KESIMPULAN: Confidence HARUS konsisten dengan quant score %d

ATURAN PENTING:
- Jika ada divergence BERLAWANAN dengan quant signal → confidence ≤60, sebutkan eksplisit
- Jika Daily Bias berlawanan dengan signal → kurangi confidence 10-15%%
- Jika 2+ indikator utama kontradiksi → confidence ≤60
- Jika market RANGING + quant signal LONG tapi RSI >65 → waspada false breakout
- JANGAN ubah LONG→SHORT atau SHORT→LONG tanpa alasan teknikal sangat kuat

MANAJEMEN RISIKO:
- Stop Loss: maks 1.5-3%% dari entry, di luar support/resistance terdekat
- TP1: RR 1:1.5 | TP2: RR 1:2.5 | TP3: RR 1:4.0
- Leverage: >80%% confidence → 10-20x, 65-80%% → 5-10x, <65%% → maks 5x

Balas HANYA dengan JSON valid:
{
  "signal": "LONG"|"SHORT"|"WAIT",
  "confidence": <0-100>,
  "reasoning": "<2-3 kalimat Bahasa Indonesia, sebutkan divergence jika ada>",
  "entry": <harga entry>,
  "stop_loss": <harga stop loss>,
  "tp1": <take profit 1>,
  "tp2": <take profit 2>,
  "tp3": <take profit 3>,
  "leverage": <rekomendasi>,
  "risk_reward": <rasio rata-rata>
}`, quant.Total, quant.Signal, quant.Grade, quant.MarketRegime, regimeNote, quant.Total)
}

// buildEnhancedContext memformat semua data teknikal + pattern + quant + konteks pasar untuk Claude
func (s *ClaudeService) buildEnhancedContext(
	symbol, timeframe string,
	price, change24h, volume float64,
	ind *models.IndicatorResult,
	pat *models.PatternResult,
	quant *models.QuantScore,
	dailyBias string,
) string {
	var sb strings.Builder

	fmt.Fprintf(&sb, "Validasi analisis untuk %s (Timeframe: %s)\n\n", symbol, timeframe)

	fmt.Fprintf(&sb, "📊 DATA PASAR:\n")
	fmt.Fprintf(&sb, "- Harga: $%.8f\n", price)
	fmt.Fprintf(&sb, "- Perubahan 24h: %.2f%%\n", change24h)
	fmt.Fprintf(&sb, "- Volume 24h: $%.2f\n\n", volume)

	fmt.Fprintf(&sb, "📈 INDIKATOR TREND:\n")
	fmt.Fprintf(&sb, "- EMA9: $%.8f | EMA21: $%.8f\n", ind.EMA9, ind.EMA21)
	fmt.Fprintf(&sb, "- SMA20: $%.8f | SMA50: $%.8f\n", ind.SMA20, ind.SMA50)
	fmt.Fprintf(&sb, "- MACD: %.8f | Signal: %.8f | Hist: %.8f\n", ind.MACD, ind.MACDSignal, ind.MACDHist)
	fmt.Fprintf(&sb, "- ADX(14): %.2f → Market Regime: %s\n\n", ind.ADX, quant.MarketRegime)

	fmt.Fprintf(&sb, "📉 INDIKATOR MOMENTUM:\n")
	fmt.Fprintf(&sb, "- RSI(14): %.2f\n", ind.RSI14)
	fmt.Fprintf(&sb, "- Stoch RSI %%K: %.2f | %%D: %.2f\n", ind.StochRSIK, ind.StochRSID)
	fmt.Fprintf(&sb, "- Williams %%R: %.2f\n\n", ind.WilliamsR)

	fmt.Fprintf(&sb, "📊 VOLATILITY & VOLUME:\n")
	fmt.Fprintf(&sb, "- ATR(14): %.8f\n", ind.ATR)
	fmt.Fprintf(&sb, "- BB Upper: $%.8f | Middle: $%.8f | Lower: $%.8f\n", ind.BBUpper, ind.BBMiddle, ind.BBLower)
	fmt.Fprintf(&sb, "- VWAP: $%.8f | OBV: %.4f\n\n", ind.VWAP, ind.OBV)

	if pat != nil {
		fmt.Fprintf(&sb, "🕯️ PATTERN RECOGNITION:\n")
		if len(pat.CandlePatterns) > 0 {
			fmt.Fprintf(&sb, "- Patterns: %s\n", strings.Join(pat.CandlePatterns, ", "))
		} else {
			fmt.Fprintf(&sb, "- Patterns: Tidak ada pattern signifikan\n")
		}
		fmt.Fprintf(&sb, "- Bias Pattern: %s\n", pat.PatternBias)

		// Tampilkan divergence jika ada (sinyal penting!)
		if pat.RSIDivergence != "NONE" {
			fmt.Fprintf(&sb, "- ⚠️  RSI DIVERGENCE: %s (harga & RSI bergerak berlawanan arah)\n", pat.RSIDivergence)
		}
		if pat.MACDDivergence != "NONE" {
			fmt.Fprintf(&sb, "- ⚠️  MACD DIVERGENCE: %s\n", pat.MACDDivergence)
		}

		if len(pat.SupportLevels) > 0 {
			fmt.Fprintf(&sb, "- Support: $%.8f", pat.SupportLevels[0])
			if len(pat.SupportLevels) > 1 {
				fmt.Fprintf(&sb, ", $%.8f", pat.SupportLevels[1])
			}
			fmt.Fprintf(&sb, "\n")
		}
		if len(pat.ResistanceLevels) > 0 {
			fmt.Fprintf(&sb, "- Resistance: $%.8f", pat.ResistanceLevels[0])
			if len(pat.ResistanceLevels) > 1 {
				fmt.Fprintf(&sb, ", $%.8f", pat.ResistanceLevels[1])
			}
			fmt.Fprintf(&sb, "\n")
		}
		fmt.Fprintf(&sb, "- Pivot: $%.8f | S1: $%.8f | R1: $%.8f\n", pat.PivotPoint, pat.S1, pat.R1)
		fmt.Fprintf(&sb, "- Fib 38.2%%: $%.8f | 50%%: $%.8f | 61.8%%: $%.8f\n\n", pat.Fib382, pat.Fib500, pat.Fib618)
	}

	if quant != nil {
		fmt.Fprintf(&sb, "🔢 SKOR KUANTITATIF:\n")
		fmt.Fprintf(&sb, "- Total: %d/100 (Grade: %s)\n", quant.Total, quant.Grade)
		fmt.Fprintf(&sb, "- Trend: %d/30 | Momentum: %d/25 | Volume: %d/20\n", quant.TrendScore, quant.MomentumScore, quant.VolumeScore)
		fmt.Fprintf(&sb, "- Volatility: %d/15 | Pattern: %d/10\n", quant.VolatilityScore, quant.PatternScore)
		fmt.Fprintf(&sb, "- Quant Signal: %s\n\n", quant.Signal)
	}

	// Konteks makro dan sentiment
	fmt.Fprintf(&sb, "🌍 KONTEKS MAKRO:\n")
	if dailyBias != "" && dailyBias != "NEUTRAL" {
		fmt.Fprintf(&sb, "- Daily Bias: %s (trend harian)\n", dailyBias)
	} else {
		fmt.Fprintf(&sb, "- Daily Bias: NEUTRAL\n")
	}
	if ind.FundingRate != 0 {
		frPct := ind.FundingRate * 100
		frStatus := "NEUTRAL"
		if frPct > 0.1 {
			frStatus = "LONG CROWDED (waspada long squeeze)"
		} else if frPct < -0.1 {
			frStatus = "SHORT CROWDED (waspada short squeeze)"
		}
		fmt.Fprintf(&sb, "- Funding Rate: %.4f%% → %s\n", frPct, frStatus)
	}
	fmt.Fprintf(&sb, "\n")

	fmt.Fprintf(&sb, "Berikan validasi dan rekomendasi trading futures:")

	return sb.String()
}

// normalizeSignal mengkonversi signal ke format standar LONG|SHORT|WAIT
func normalizeSignal(signal string) string {
	switch strings.ToUpper(signal) {
	case "LONG", "BUY":
		return "LONG"
	case "SHORT", "SELL":
		return "SHORT"
	default:
		return "WAIT"
	}
}
