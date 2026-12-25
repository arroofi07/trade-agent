package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"api-trade/database"
	"api-trade/models"
	"api-trade/services"

	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CryptoHandler menyimpan semua dependencies untuk handler crypto
type CryptoHandler struct {
	market    services.MarketService // bisa Binance atau CoinGecko
	indicator *services.IndicatorService
	gpt       *services.GPTService
	// V2 services
	pattern *services.PatternService
	quant   *services.QuantService
	ai      *services.AIService
	db      *gorm.DB
}

type scanCacheEntry struct {
	resp      models.ScanResponse
	expiresAt time.Time
}

var scanCache = struct {
	sync.RWMutex
	data map[string]scanCacheEntry
}{
	data: make(map[string]scanCacheEntry),
}

// NewCryptoHandler membuat instance handler baru
func NewCryptoHandler(
	market services.MarketService,
	indicator *services.IndicatorService,
	gpt *services.GPTService,
	pattern *services.PatternService,
	quant *services.QuantService,
	ai *services.AIService,
) *CryptoHandler {
	return &CryptoHandler{
		market:    market,
		indicator: indicator,
		gpt:       gpt,
		pattern:   pattern,
		quant:     quant,
		ai:        ai,
		db:        database.DB,
	}
}

// =============================================
// GET /api/crypto/analyze/:symbol
// =============================================

// Analyze melakukan analisis teknikal lengkap menggunakan AI
func (h *CryptoHandler) Analyze(c fiber.Ctx) error {
	symbol := strings.ToUpper(c.Params("symbol"))
	timeframe := c.Query("timeframe", "1h")

	// 1. Ambil harga realtime
	ticker, err := h.market.GetTicker(symbol)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(models.ErrorResponse{
			Error:   "MARKET_ERROR",
			Message: err.Error(),
		})
	}

	// 2. Ambil klines untuk kalkulasi indikator
	klines, err := h.market.GetKlines(symbol, timeframe, 100)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(models.ErrorResponse{
			Error:   "KLINES_ERROR",
			Message: err.Error(),
		})
	}

	// 3. Hitung indikator teknikal
	indicators, err := h.indicator.Calculate(klines)
	if err != nil {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(models.ErrorResponse{
			Error:   "INDICATOR_ERROR",
			Message: err.Error(),
		})
	}

	// Parse harga dari ticker
	price, _ := strconv.ParseFloat(ticker.LastPrice, 64)
	change, _ := strconv.ParseFloat(ticker.PriceChangePercent, 64)
	high, _ := strconv.ParseFloat(ticker.HighPrice, 64)
	low, _ := strconv.ParseFloat(ticker.LowPrice, 64)
	volume, _ := strconv.ParseFloat(ticker.QuoteVolume, 64)

	// 4. Kirim ke GPT untuk analisis futures
	gptResult, err := h.gpt.AnalyzeCrypto(symbol, timeframe, price, change, volume, indicators)
	if err != nil {
		// Jika GPT gagal, kembalikan data teknikal tanpa sinyal AI
		return c.Status(fiber.StatusOK).JSON(models.AnalysisResponse{
			Symbol:     symbol,
			Timeframe:  timeframe,
			Price:      price,
			Change24h:  change,
			High24h:    high,
			Low24h:     low,
			Volume:     volume,
			Indicators: *indicators,
			Signal:     "WAIT",
			Confidence: 0,
			Reasoning:  "GPT tidak tersedia: " + err.Error(),
			AnalyzedAt: time.Now(),
		})
	}

	// 5. Simpan history ke Supabase
	history := models.AnalysisHistory{
		Symbol:     symbol,
		Timeframe:  timeframe,
		Price:      price,
		Change24h:  change,
		Volume:     volume,
		Signal:     gptResult.Signal,
		Confidence: gptResult.Confidence,
		Reasoning:  gptResult.Reasoning,
		RSI14:      indicators.RSI14,
		SMA20:      indicators.SMA20,
		SMA50:      indicators.SMA50,
		MACD:       indicators.MACD,
		MACDSignal: indicators.MACDSignal,
		BBUpper:    indicators.BBUpper,
		BBLower:    indicators.BBLower,
	}
	go func() {
		h.db.Create(&history)
	}()

	// 6. Kembalikan response futures lengkap
	return c.JSON(models.AnalysisResponse{
		Symbol:     symbol,
		Timeframe:  timeframe,
		Price:      price,
		Change24h:  change,
		High24h:    high,
		Low24h:     low,
		Volume:     volume,
		Indicators: *indicators,
		Signal:     gptResult.Signal,
		Confidence: gptResult.Confidence,
		Reasoning:  gptResult.Reasoning,
		Entry:      gptResult.Entry,
		StopLoss:   gptResult.StopLoss,
		TP1:        gptResult.TP1,
		TP2:        gptResult.TP2,
		TP3:        gptResult.TP3,
		Leverage:   gptResult.Leverage,
		RiskReward: float64(gptResult.RiskReward),
		AnalyzedAt: time.Now(),
	})
}

// =============================================
// GET /api/crypto/price/:symbol
// =============================================

// GetPrice mengambil harga realtime dari Binance
func (h *CryptoHandler) GetPrice(c fiber.Ctx) error {
	symbol := strings.ToUpper(c.Params("symbol"))

	ticker, err := h.market.GetTicker(symbol)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(models.ErrorResponse{
			Error:   "MARKET_ERROR",
			Message: err.Error(),
		})
	}

	price, _ := strconv.ParseFloat(ticker.LastPrice, 64)
	change, _ := strconv.ParseFloat(ticker.PriceChangePercent, 64)
	high, _ := strconv.ParseFloat(ticker.HighPrice, 64)
	low, _ := strconv.ParseFloat(ticker.LowPrice, 64)
	volume, _ := strconv.ParseFloat(ticker.QuoteVolume, 64)

	return c.JSON(models.PriceResponse{
		Symbol:    ticker.Symbol,
		Price:     price,
		Change24h: change,
		High24h:   high,
		Low24h:    low,
		Volume:    volume,
	})
}

// =============================================
// GET /api/crypto/klines/:symbol
// =============================================

// GetKlines mengambil data candlestick dari Binance
func (h *CryptoHandler) GetKlines(c fiber.Ctx) error {
	symbol := strings.ToUpper(c.Params("symbol"))
	timeframe := c.Query("timeframe", "1h")
	limitStr := c.Query("limit", "100")
	limit, _ := strconv.Atoi(limitStr)

	klines, err := h.market.GetKlines(symbol, timeframe, limit)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(models.ErrorResponse{
			Error:   "KLINES_ERROR",
			Message: err.Error(),
		})
	}

	return c.JSON(models.KlineResponse{
		Symbol:    symbol,
		Timeframe: timeframe,
		Klines:    klines,
	})
}

// =============================================
// GET /api/crypto/indicators/:symbol
// =============================================

// GetIndicators menghitung dan mengembalikan semua indikator teknikal
func (h *CryptoHandler) GetIndicators(c fiber.Ctx) error {
	symbol := strings.ToUpper(c.Params("symbol"))
	timeframe := c.Query("timeframe", "1h")

	klines, err := h.market.GetKlines(symbol, timeframe, 100)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(models.ErrorResponse{
			Error:   "KLINES_ERROR",
			Message: err.Error(),
		})
	}

	indicators, err := h.indicator.Calculate(klines)
	if err != nil {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(models.ErrorResponse{
			Error:   "INDICATOR_ERROR",
			Message: err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"symbol":     symbol,
		"timeframe":  timeframe,
		"indicators": indicators,
	})
}

// =============================================
// GET /api/crypto/trending
// =============================================

// GetTrending mengambil top 20 crypto movers
func (h *CryptoHandler) GetTrending(c fiber.Ctx) error {
	limitStr := c.Query("limit", "20")
	limit, _ := strconv.Atoi(limitStr)

	coins, err := h.market.GetTrending(limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(models.ErrorResponse{
			Error:   "TRENDING_ERROR",
			Message: err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"count": len(coins),
		"data":  coins,
	})
}

// =============================================
// GET /api/crypto/history/:symbol
// =============================================

// GetHistory mengambil history analisis dari Supabase
func (h *CryptoHandler) GetHistory(c fiber.Ctx) error {
	symbol := strings.ToUpper(c.Params("symbol"))
	limitStr := c.Query("limit", "20")
	limit, _ := strconv.Atoi(limitStr)
	if limit > 100 {
		limit = 100
	}

	var histories []models.AnalysisHistory
	result := h.db.
		Where("symbol = ?", symbol).
		Order("created_at DESC").
		Limit(limit).
		Find(&histories)

	if result.Error != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(models.ErrorResponse{
			Error:   "DB_ERROR",
			Message: result.Error.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"symbol": symbol,
		"count":  len(histories),
		"data":   histories,
	})
}

// =============================================
// GET /health
// =============================================

// Health mengembalikan status server
func (h *CryptoHandler) Health(c fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"status":  "ok",
		"service": "AI Crypto Analysis API",
		"version": "2.0.0",
		"time":    time.Now(),
	})
}

// =============================================
// GET /api/crypto/analyze-v2/:symbol
// =============================================

// AnalyzeV2 melakukan analisis lengkap: indicators + patterns + quant scoring + MTF + AI validation
func (h *CryptoHandler) AnalyzeV2(c fiber.Ctx) error {
	symbol := strings.ToUpper(c.Params("symbol"))
	timeframe := c.Query("timeframe", "1h")

	// 1. Ambil harga realtime
	ticker, err := h.market.GetTicker(symbol)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(models.ErrorResponse{
			Error:   "MARKET_ERROR",
			Message: err.Error(),
		})
	}

	price, _ := strconv.ParseFloat(ticker.LastPrice, 64)
	change, _ := strconv.ParseFloat(ticker.PriceChangePercent, 64)
	high, _ := strconv.ParseFloat(ticker.HighPrice, 64)
	low, _ := strconv.ParseFloat(ticker.LowPrice, 64)
	volume, _ := strconv.ParseFloat(ticker.QuoteVolume, 64)

	// 2. Ambil klines untuk timeframe utama (100 candle)
	klines, err := h.market.GetKlines(symbol, timeframe, 100)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(models.ErrorResponse{
			Error:   "KLINES_ERROR",
			Message: err.Error(),
		})
	}

	// 3. Hitung enhanced indicators
	indicators, err := h.indicator.Calculate(klines)
	if err != nil {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(models.ErrorResponse{
			Error:   "INDICATOR_ERROR",
			Message: err.Error(),
		})
	}

	// 4. Pattern recognition
	patterns := h.pattern.Analyze(klines)

	// 5. Quantitative scoring
	quantScore := h.quant.Score(indicators, patterns, price)

	// 6. Multi-timeframe analysis (15m, 4h, 1d concurrent) + funding rate fetch concurrent
	frCh := make(chan float64, 1)
	go func() {
		frCh <- fetchFundingRate(symbol)
	}()

	mtf := h.calcMTF(symbol, timeframe, *indicators, *quantScore)

	// Selesaikan funding rate fetch dan simpan ke indicators
	indicators.FundingRate = <-frCh

	// 7. AI validation (Claude primary, GPT fallback)
	aiResult, err := h.ai.Analyze(symbol, timeframe, price, change, volume, indicators, patterns, quantScore, mtf.DailyBias)
	if err != nil {
		// AI tidak tersedia: gunakan quant signal sebagai fallback
		aiResult = &models.AIAnalysisResult{
			Model:      "unavailable",
			Signal:     quantScore.Signal,
			Confidence: quantScore.Total,
			Reasoning:  "AI tidak tersedia, menggunakan sinyal kuantitatif. Error: " + err.Error(),
			Entry:      price,
			StopLoss:   calcDefaultSL(price, quantScore.Signal),
			TP1:        calcDefaultTP(price, quantScore.Signal, 1.5),
			TP2:        calcDefaultTP(price, quantScore.Signal, 2.5),
			TP3:        calcDefaultTP(price, quantScore.Signal, 4.0),
			Leverage:   calcDefaultLeverage(quantScore.Total),
			RiskReward: 2.5,
		}
	}

	// 8. Hitung sinyal final (quant 60% + AI 40%)
	finalSignal, finalConfidence := computeFinalSignal(quantScore, aiResult, mtf)

	// 8.1 Penalti confidence jika kualitas data volume lemah (umum di provider tanpa volume per-candle)
	finalConfidence = applyDataQualityPenalty(finalConfidence, indicators, price)

	// 8.2 Kalibrasi confidence berbasis performa historis outcome.
	finalConfidence = h.calibrateConfidence(symbol, timeframe, finalSignal, finalConfidence)

	// 8.3 Hard risk gate untuk mencegah entry di kondisi market yang buruk
	if ok, reason := passesRiskGate(finalSignal, aiResult, indicators, price, volume); !ok {
		finalSignal = "WAIT"
		if finalConfidence > 45 {
			finalConfidence = 45
		}
		if reason != "" {
			aiResult.Reasoning = strings.TrimSpace(aiResult.Reasoning + " | RiskGate: " + reason)
		}
	}

	// 9. Simpan ke database secara async
	go h.saveHistoryV2(symbol, timeframe, price, change, volume, indicators, patterns, quantScore, aiResult, finalSignal, finalConfidence)

	// 10. Return response lengkap
	return c.JSON(models.AnalysisResponseV2{
		Symbol:          symbol,
		Timeframe:       timeframe,
		Price:           price,
		Change24h:       change,
		High24h:         high,
		Low24h:          low,
		Volume:          volume,
		Indicators:      *indicators,
		Patterns:        *patterns,
		QuantScore:      *quantScore,
		MTF:             mtf,
		AIAnalysis:      *aiResult,
		FinalSignal:     finalSignal,
		FinalConfidence: finalConfidence,
		AnalyzedAt:      time.Now(),
	})
}

// ScanOpportunities melakukan scanning beberapa coin dan mengembalikan kandidat tradable.
func (h *CryptoHandler) ScanOpportunities(c fiber.Ctx) error {
	timeframe := c.Query("timeframe", "1h")
	universeLimit, err := strconv.Atoi(c.Query("universe_limit", "20"))
	if err != nil || universeLimit <= 0 {
		universeLimit = 20
	}
	if universeLimit > 50 {
		universeLimit = 50
	}
	topN, err := strconv.Atoi(c.Query("top", "5"))
	if err != nil || topN <= 0 {
		topN = 5
	}
	if topN > 20 {
		topN = 20
	}
	minConfidence, err := strconv.Atoi(c.Query("min_confidence", "65"))
	if err != nil {
		minConfidence = 65
	}
	if minConfidence < 0 {
		minConfidence = 0
	}
	if minConfidence > 100 {
		minConfidence = 100
	}
	signalMode := strings.ToLower(strings.TrimSpace(c.Query("signal_mode", "all")))
	if signalMode != "all" && signalMode != "long" && signalMode != "short" {
		signalMode = "all"
	}
	sortBy := strings.ToLower(strings.TrimSpace(c.Query("sort_by", "confidence")))
	if sortBy != "confidence" && sortBy != "volume" {
		sortBy = "confidence"
	}
	cacheTTL, err := strconv.Atoi(c.Query("cache_ttl_sec", "20"))
	if err != nil || cacheTTL < 0 {
		cacheTTL = 20
	}
	if cacheTTL > 120 {
		cacheTTL = 120
	}
	storeSnapshot := strings.ToLower(strings.TrimSpace(c.Query("store", "false"))) == "true"

	cacheKey := buildScanCacheKey(timeframe, universeLimit, topN, minConfidence, signalMode)
	if cacheTTL > 0 {
		if cached, ok := getScanCache(cacheKey); ok {
			cached.CacheHit = true
			return c.JSON(cached)
		}
	}

	coins, err := h.market.GetTrending(universeLimit)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(models.ErrorResponse{
			Error:   "MARKET_ERROR",
			Message: err.Error(),
		})
	}

	resp := models.ScanResponse{
		Timeframe:     timeframe,
		UniverseSize:  len(coins),
		MinConfidence: minConfidence,
		SignalMode:    signalMode,
		SortBy:        sortBy,
		ScannedAt:     time.Now(),
	}

	for _, coin := range coins {
		candidate, ok, scanErr := h.scanSingleCoin(coin.Symbol, timeframe, minConfidence, signalMode)
		if scanErr != nil {
			resp.SkippedSymbols = append(resp.SkippedSymbols, coin.Symbol)
			continue
		}
		resp.Scanned++
		if ok {
			resp.Candidates = append(resp.Candidates, candidate)
		}
	}

	sort.Slice(resp.Candidates, func(i, j int) bool {
		left := resp.Candidates[i]
		right := resp.Candidates[j]

		// Mode aman: default ranking tetap confidence. Volume dipakai sebagai tie-break.
		if sortBy == "volume" {
			if left.Volume != right.Volume {
				return left.Volume > right.Volume
			}
			return left.FinalConfidence > right.FinalConfidence
		}

		if left.FinalConfidence != right.FinalConfidence {
			return left.FinalConfidence > right.FinalConfidence
		}
		return left.Volume > right.Volume
	})
	if len(resp.Candidates) > topN {
		resp.Candidates = resp.Candidates[:topN]
	}
	resp.TradableCount = len(resp.Candidates)

	if cacheTTL > 0 {
		setScanCache(cacheKey, resp, time.Duration(cacheTTL)*time.Second)
	}
	if storeSnapshot {
		h.storeScanSnapshot(resp)
	}
	return c.JSON(resp)
}

// LabelOutcomes mengevaluasi hasil sinyal historis dan menyimpan return horizon 1h/4h/24h.
func (h *CryptoHandler) LabelOutcomes(c fiber.Ctx) error {
	symbol := strings.ToUpper(c.Params("symbol"))
	timeframe := c.Query("timeframe", "")
	limit, err := strconv.Atoi(c.Query("limit", "100"))
	if err != nil {
		limit = 100
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 300 {
		limit = 300
	}

	var histories []models.AnalysisHistoryV2
	q := h.db.Table("analysis_history_v2 AS h").
		Select("h.*").
		Joins("LEFT JOIN signal_outcomes o ON o.analysis_id = h.id").
		Where("h.symbol = ? AND o.id IS NULL", symbol)
	if timeframe != "" {
		q = q.Where("h.timeframe = ?", timeframe)
	}
	if err := q.Order("h.created_at ASC").Limit(limit).Scan(&histories).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(models.ErrorResponse{
			Error:   "DB_ERROR",
			Message: err.Error(),
		})
	}

	if len(histories) == 0 {
		return c.JSON(fiber.Map{
			"symbol":          symbol,
			"timeframe":       timeframe,
			"processed":       0,
			"stored":          0,
			"skipped":         0,
			"message":         "tidak ada record yang perlu dievaluasi",
			"evaluation_time": time.Now(),
		})
	}

	klinesCache := map[string][]models.KlineData{}
	stored := 0
	skipped := 0
	for _, rec := range histories {
		outcome, ok := h.evaluateOutcome(rec, klinesCache)
		if !ok {
			skipped++
			continue
		}
		if err := h.db.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "analysis_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"return_1h", "return_4h", "return_24h", "mfe", "mae", "label", "evaluated_at", "updated_at"}),
		}).Create(outcome).Error; err != nil {
			skipped++
			continue
		}
		stored++
	}

	return c.JSON(fiber.Map{
		"symbol":          symbol,
		"timeframe":       timeframe,
		"processed":       len(histories),
		"stored":          stored,
		"skipped":         skipped,
		"evaluation_time": time.Now(),
	})
}

// GetPerformance merangkum performa sinyal berdasarkan data outcome yang sudah dievaluasi.
func (h *CryptoHandler) GetPerformance(c fiber.Ctx) error {
	symbol := strings.ToUpper(c.Params("symbol"))
	timeframe := c.Query("timeframe", "")
	lookbackDays, err := strconv.Atoi(c.Query("days", "30"))
	if err != nil {
		lookbackDays = 30
	}
	if lookbackDays <= 0 {
		lookbackDays = 30
	}

	var outcomes []models.SignalOutcome
	q := h.db.Where("symbol = ? AND evaluated_at >= ?", symbol, time.Now().AddDate(0, 0, -lookbackDays))
	if timeframe != "" {
		q = q.Where("timeframe = ?", timeframe)
	}
	if err := q.Order("evaluated_at DESC").Find(&outcomes).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(models.ErrorResponse{
			Error:   "DB_ERROR",
			Message: err.Error(),
		})
	}

	resp := models.PerformanceResponse{
		Symbol:       symbol,
		Timeframe:    timeframe,
		LookbackDays: lookbackDays,
		GeneratedAt:  time.Now(),
	}
	if len(outcomes) == 0 {
		return c.JSON(resp)
	}

	type bucketState struct {
		total int
		wins  int
		sum   float64
	}
	buckets := map[string]*bucketState{
		"0-40":   {},
		"41-60":  {},
		"61-80":  {},
		"81-100": {},
	}

	sumRet := 0.0
	sumMFE := 0.0
	sumMAE := 0.0

	for _, o := range outcomes {
		resp.TotalSignals++
		sumRet += o.Return4h
		sumMFE += o.MFE
		sumMAE += o.MAE
		switch o.Label {
		case "WIN":
			resp.Wins++
		case "LOSS":
			resp.Losses++
		default:
			resp.Neutrals++
		}

		key := confidenceBucketKey(o.Confidence)
		st := buckets[key]
		st.total++
		if o.Label == "WIN" {
			st.wins++
		}
		st.sum += o.Return4h
	}

	if resp.TotalSignals > 0 {
		resp.WinRate = float64(resp.Wins) / float64(resp.TotalSignals) * 100
		resp.ExpectancyReturn4h = sumRet / float64(resp.TotalSignals)
		resp.AvgMFE = sumMFE / float64(resp.TotalSignals)
		resp.AvgMAE = sumMAE / float64(resp.TotalSignals)
	}

	for _, key := range []string{"0-40", "41-60", "61-80", "81-100"} {
		st := buckets[key]
		b := models.ConfidenceBucket{
			Range:        key,
			TotalSignals: st.total,
		}
		if st.total > 0 {
			b.WinRate = float64(st.wins) / float64(st.total) * 100
			b.AvgReturn4h = st.sum / float64(st.total)
		}
		resp.Buckets = append(resp.Buckets, b)
	}

	return c.JSON(resp)
}

// calcMTF menjalankan analisis multi-timeframe (15m & 4h) secara concurrent
func (h *CryptoHandler) calcMTF(symbol, primaryTF string, primaryIndicators models.IndicatorResult, primaryQuant models.QuantScore) models.MTFAnalysis {
	type tfResult struct {
		tf    string
		ind   *models.IndicatorResult
		quant *models.QuantScore
		err   error
	}

	// Fetch timeframe selain primary secara concurrent (termasuk 1d sebagai macro filter)
	otherTFs := []string{}
	for _, tf := range []string{"15m", "4h", "1d"} {
		if tf != primaryTF {
			otherTFs = append(otherTFs, tf)
		}
	}

	ch := make(chan tfResult, len(otherTFs))
	for _, tf := range otherTFs {
		go func(t string) {
			kl, err := h.market.GetKlines(symbol, t, 100)
			if err != nil {
				ch <- tfResult{tf: t, err: err}
				return
			}
			ind, err := h.indicator.Calculate(kl)
			if err != nil {
				ch <- tfResult{tf: t, err: err}
				return
			}
			pat := h.pattern.Analyze(kl)
			// Gunakan close candle terakhir agar scoring MTF merepresentasikan harga aktual timeframe terkait.
			estimatedPrice := 0.0
			if len(kl) > 0 {
				estimatedPrice = kl[len(kl)-1].Close
			}
			if estimatedPrice <= 0 {
				estimatedPrice = primaryIndicators.SMA20
			}
			if estimatedPrice <= 0 {
				estimatedPrice = ind.SMA20
			}
			q := h.quant.Score(ind, pat, estimatedPrice)
			ch <- tfResult{tf: t, ind: ind, quant: q}
		}(tf)
	}

	results := map[string]tfResult{}
	for i := 0; i < len(otherTFs); i++ {
		r := <-ch
		results[r.tf] = r
	}

	mtf := models.MTFAnalysis{}

	// Set primary timeframe data
	primaryTA := models.TimeframeAnalysis{
		Timeframe:  primaryTF,
		Signal:     primaryQuant.Signal,
		QuantScore: primaryQuant.Total,
		Indicators: primaryIndicators,
	}

	// Tentukan slot berdasarkan primary timeframe
	switch primaryTF {
	case "15m":
		mtf.TF15m = primaryTA
	case "4h":
		mtf.TF4h = primaryTA
	case "1d":
		mtf.TF1d = primaryTA
	default: // 1h (default)
		mtf.TF1h = primaryTA
	}

	// Fill hasil concurrent fetch
	for tf, r := range results {
		var ta models.TimeframeAnalysis
		if r.err != nil || r.ind == nil {
			ta = models.TimeframeAnalysis{
				Timeframe:  tf,
				Signal:     "WAIT",
				QuantScore: 50,
			}
		} else {
			ta = models.TimeframeAnalysis{
				Timeframe:  tf,
				Signal:     r.quant.Signal,
				QuantScore: r.quant.Total,
				Indicators: *r.ind,
			}
		}
		switch tf {
		case "15m":
			mtf.TF15m = ta
		case "4h":
			mtf.TF4h = ta
		case "1d":
			mtf.TF1d = ta
		}
	}

	// Fill default jika masih kosong
	if mtf.TF15m.Timeframe == "" {
		mtf.TF15m = models.TimeframeAnalysis{Timeframe: "15m", Signal: "WAIT", QuantScore: 50}
	}
	if mtf.TF1h.Timeframe == "" {
		mtf.TF1h = models.TimeframeAnalysis{Timeframe: "1h", Signal: "WAIT", QuantScore: 50}
	}
	if mtf.TF4h.Timeframe == "" {
		mtf.TF4h = models.TimeframeAnalysis{Timeframe: "4h", Signal: "WAIT", QuantScore: 50}
	}
	if mtf.TF1d.Timeframe == "" {
		mtf.TF1d = models.TimeframeAnalysis{Timeframe: "1d", Signal: "WAIT", QuantScore: 50}
	}

	// Daily Bias: diambil dari quant signal 1d (macro filter — tidak masuk confluence count)
	switch mtf.TF1d.Signal {
	case "LONG":
		mtf.DailyBias = "BULLISH"
	case "SHORT":
		mtf.DailyBias = "BEARISH"
	default:
		mtf.DailyBias = "NEUTRAL"
	}

	// Hitung confluence dari 15m, 1h, 4h SAJA (1d hanya filter, bukan vote)
	signals := []string{mtf.TF15m.Signal, mtf.TF1h.Signal, mtf.TF4h.Signal}
	longCount, shortCount := 0, 0
	for _, sig := range signals {
		if sig == "LONG" {
			longCount++
		} else if sig == "SHORT" {
			shortCount++
		}
	}

	mtf.ConfluenceCount = longCount
	if shortCount > longCount {
		mtf.ConfluenceCount = shortCount
	}

	switch {
	case longCount == 3:
		mtf.Confluence = "STRONG_LONG"
	case longCount == 2:
		mtf.Confluence = "LONG"
	case shortCount == 3:
		mtf.Confluence = "STRONG_SHORT"
	case shortCount == 2:
		mtf.Confluence = "SHORT"
	default:
		mtf.Confluence = "NEUTRAL"
	}

	return mtf
}

// computeFinalSignal menggabungkan sinyal kuantitatif dan AI (quant 60% + AI 40%)
func computeFinalSignal(quant *models.QuantScore, ai *models.AIAnalysisResult, mtf models.MTFAnalysis) (string, int) {
	finalConfidence := int(float64(quant.Total)*0.6 + float64(ai.Confidence)*0.4)

	// Tentukan sinyal final
	var finalSignal string
	if ai.Signal == quant.Signal {
		// AI dan quant sepakat
		finalSignal = quant.Signal
	} else if ai.Confidence < 60 || ai.Model == "unavailable" {
		// AI tidak cukup yakin untuk override
		finalSignal = quant.Signal
	} else {
		// Kontradiksi sejati antara quant dan AI
		finalSignal = "WAIT"
		finalConfidence = finalConfidence / 2
	}

	// Downgrade confidence jika MTF confluence lemah
	if mtf.ConfluenceCount <= 1 && finalConfidence > 60 {
		finalConfidence = 60
	}

	// Filter daily macro bias: kurangi confidence jika berlawanan dengan trend harian
	if finalSignal != "WAIT" {
		switch {
		case mtf.DailyBias == "BEARISH" && finalSignal == "LONG":
			finalConfidence = int(float64(finalConfidence) * 0.90)
		case mtf.DailyBias == "BULLISH" && finalSignal == "SHORT":
			finalConfidence = int(float64(finalConfidence) * 0.90)
		case mtf.DailyBias == "BEARISH" && finalSignal == "SHORT":
			// Shortcut dengan daily bearish: sedikit boost
			if finalConfidence < 100 {
				finalConfidence = int(float64(finalConfidence) * 1.04)
				if finalConfidence > 100 {
					finalConfidence = 100
				}
			}
		case mtf.DailyBias == "BULLISH" && finalSignal == "LONG":
			if finalConfidence < 100 {
				finalConfidence = int(float64(finalConfidence) * 1.04)
				if finalConfidence > 100 {
					finalConfidence = 100
				}
			}
		}
	}

	if finalConfidence < 0 {
		finalConfidence = 0
	}
	if finalConfidence > 100 {
		finalConfidence = 100
	}

	return finalSignal, finalConfidence
}

func applyDataQualityPenalty(confidence int, ind *models.IndicatorResult, price float64) int {
	if ind == nil {
		return confidence
	}
	// OBV=0 dan VWAP==price sering menandakan provider tidak punya volume per-candle.
	if ind.OBV == 0 && ind.VWAP == price {
		confidence -= 15
	}
	if confidence < 0 {
		return 0
	}
	if confidence > 100 {
		return 100
	}
	return confidence
}

func passesRiskGate(signal string, ai *models.AIAnalysisResult, ind *models.IndicatorResult, price, volume float64) (bool, string) {
	if signal == "WAIT" {
		return true, ""
	}
	if volume > 0 && volume < 250000 {
		return false, "volume rendah (<$250k)"
	}
	if ind != nil && price > 0 && ind.ATR > 0 {
		atrPct := (ind.ATR / price) * 100
		if atrPct > 4.5 {
			return false, "volatilitas terlalu tinggi (ATR>4.5%)"
		}
		if atrPct < 0.1 {
			return false, "volatilitas terlalu rendah (ATR<0.1%)"
		}
	}
	rr := extractRiskReward(ai, signal)
	if rr > 0 && rr < 1.3 {
		return false, "risk-reward < 1.3"
	}
	return true, ""
}

func extractRiskReward(ai *models.AIAnalysisResult, signal string) float64 {
	if ai == nil {
		return 0
	}
	if ai.RiskReward > 0 {
		return float64(ai.RiskReward)
	}
	if ai.Entry <= 0 || ai.StopLoss <= 0 || ai.TP1 <= 0 {
		return 0
	}
	risk := math.Abs(ai.Entry - ai.StopLoss)
	if risk == 0 {
		return 0
	}
	reward := math.Abs(ai.TP1 - ai.Entry)
	if reward == 0 {
		return 0
	}
	if signal == "SHORT" && ai.TP1 > ai.Entry {
		return 0
	}
	if signal == "LONG" && ai.TP1 < ai.Entry {
		return 0
	}
	return reward / risk
}

// Helper: default stop loss jika AI tidak tersedia
func calcDefaultSL(price float64, signal string) float64 {
	if signal == "LONG" {
		return roundTo4(price * 0.98) // 2% below
	}
	return roundTo4(price * 1.02) // 2% above
}

// Helper: default take profit dengan ratio tertentu
func calcDefaultTP(price float64, signal string, rrRatio float64) float64 {
	risk := price * 0.02 // 2% risk
	if signal == "LONG" {
		return roundTo4(price + risk*rrRatio)
	}
	return roundTo4(price - risk*rrRatio)
}

// Helper: default leverage berdasarkan confidence
func calcDefaultLeverage(confidence int) int {
	switch {
	case confidence >= 80:
		return 10
	case confidence >= 65:
		return 7
	default:
		return 3
	}
}

func roundTo4(v float64) float64 {
	var m float64 = 10000
	return float64(int(v*m+0.5)) / m
}

// saveHistoryV2 menyimpan record analisis v2 ke Supabase secara async
func (h *CryptoHandler) saveHistoryV2(
	symbol, timeframe string,
	price, change, volume float64,
	ind *models.IndicatorResult,
	pat *models.PatternResult,
	quant *models.QuantScore,
	ai *models.AIAnalysisResult,
	finalSignal string,
	finalConfidence int,
) {
	record := models.AnalysisHistoryV2{
		Symbol:      symbol,
		Timeframe:   timeframe,
		Price:       price,
		Change24h:   change,
		Volume:      volume,
		Signal:      finalSignal,
		Confidence:  finalConfidence,
		QuantTotal:  quant.Total,
		QuantSignal: quant.Signal,
		AIModel:     ai.Model,
		Reasoning:   ai.Reasoning,
		RSI14:       ind.RSI14,
		EMA9:        ind.EMA9,
		EMA21:       ind.EMA21,
		ATR:         ind.ATR,
		OBV:         ind.OBV,
		PatternBias: pat.PatternBias,
	}
	h.db.Create(&record)
}

func (h *CryptoHandler) evaluateOutcome(rec models.AnalysisHistoryV2, cache map[string][]models.KlineData) (*models.SignalOutcome, bool) {
	kl, ok := cache[rec.Timeframe]
	if !ok {
		fetched, err := h.market.GetKlines(rec.Symbol, rec.Timeframe, 1000)
		if err != nil || len(fetched) < 20 {
			return nil, false
		}
		kl = fetched
		cache[rec.Timeframe] = kl
	}

	idx := findSignalCandleIndex(kl, rec.CreatedAt.UnixMilli())
	if idx < 0 {
		return nil, false
	}

	tfMin := timeframeToMinutes(rec.Timeframe)
	if tfMin <= 0 {
		return nil, false
	}

	h1Steps := maxInt(1, int(math.Ceil(60.0/float64(tfMin))))
	h4Steps := maxInt(1, int(math.Ceil(240.0/float64(tfMin))))
	h24Steps := maxInt(1, int(math.Ceil(1440.0/float64(tfMin))))
	maxSteps := minInt(h24Steps, len(kl)-idx-1)
	if maxSteps <= 0 {
		return nil, false
	}

	entry := rec.Price
	if entry <= 0 {
		entry = kl[idx].Close
	}

	r1h, has1h := futureReturn(kl, idx, h1Steps, entry)
	r4h, has4h := futureReturn(kl, idx, h4Steps, entry)
	r24h, has24h := futureReturn(kl, idx, h24Steps, entry)
	mfe, mae := adverseExcursion(rec.Signal, entry, kl[idx+1:idx+maxSteps+1])

	label := "PENDING"
	switch {
	case rec.Signal == "WAIT":
		label = "NEUTRAL"
	case has4h:
		label = classifyOutcome(rec.Signal, r4h)
	case has1h:
		label = classifyOutcome(rec.Signal, r1h)
	case has24h:
		label = classifyOutcome(rec.Signal, r24h)
	}

	outcome := &models.SignalOutcome{
		AnalysisID:  rec.ID,
		Symbol:      rec.Symbol,
		Timeframe:   rec.Timeframe,
		Signal:      rec.Signal,
		EntryPrice:  entry,
		Confidence:  rec.Confidence,
		Return1h:    orientReturn(rec.Signal, r1h),
		Return4h:    orientReturn(rec.Signal, r4h),
		Return24h:   orientReturn(rec.Signal, r24h),
		MFE:         mfe,
		MAE:         mae,
		Label:       label,
		EvaluatedAt: time.Now(),
	}
	return outcome, true
}

func (h *CryptoHandler) scanSingleCoin(symbol, timeframe string, minConfidence int, signalMode string) (models.ScanCandidate, bool, error) {
	ticker, err := h.market.GetTicker(symbol)
	if err != nil {
		return models.ScanCandidate{}, false, err
	}
	price, _ := strconv.ParseFloat(ticker.LastPrice, 64)
	change, _ := strconv.ParseFloat(ticker.PriceChangePercent, 64)
	volume, _ := strconv.ParseFloat(ticker.QuoteVolume, 64)

	klines, err := h.market.GetKlines(symbol, timeframe, 100)
	if err != nil {
		return models.ScanCandidate{}, false, err
	}

	indicators, err := h.indicator.Calculate(klines)
	if err != nil {
		return models.ScanCandidate{}, false, err
	}
	patterns := h.pattern.Analyze(klines)
	quantScore := h.quant.Score(indicators, patterns, price)
	mtf := h.calcMTF(symbol, timeframe, *indicators, *quantScore)
	aiResult, err := h.ai.Analyze(symbol, timeframe, price, change, volume, indicators, patterns, quantScore, mtf.DailyBias)
	if err != nil {
		aiResult = &models.AIAnalysisResult{
			Model:      "unavailable",
			Signal:     quantScore.Signal,
			Confidence: quantScore.Total,
			Reasoning:  "AI unavailable during scan: " + err.Error(),
			Entry:      price,
			StopLoss:   calcDefaultSL(price, quantScore.Signal),
			TP1:        calcDefaultTP(price, quantScore.Signal, 1.5),
			TP2:        calcDefaultTP(price, quantScore.Signal, 2.5),
			TP3:        calcDefaultTP(price, quantScore.Signal, 4.0),
			Leverage:   calcDefaultLeverage(quantScore.Total),
			RiskReward: 2.5,
		}
	}

	finalSignal, finalConfidence := computeFinalSignal(quantScore, aiResult, mtf)
	finalConfidence = applyDataQualityPenalty(finalConfidence, indicators, price)
	finalConfidence = h.calibrateConfidence(symbol, timeframe, finalSignal, finalConfidence)

	ok, reason := passesRiskGate(finalSignal, aiResult, indicators, price, volume)
	if !ok {
		finalSignal = "WAIT"
		if finalConfidence > 45 {
			finalConfidence = 45
		}
		if reason != "" {
			aiResult.Reasoning = strings.TrimSpace(aiResult.Reasoning + " | RiskGate: " + reason)
		}
	}

	candidate := models.ScanCandidate{
		Symbol:          symbol,
		Price:           price,
		Change24h:       change,
		Volume:          volume,
		FinalSignal:     finalSignal,
		FinalConfidence: finalConfidence,
		QuantScore:      quantScore.Total,
		AIModel:         aiResult.Model,
		Reasoning:       aiResult.Reasoning,
	}
	if signalMode == "long" && finalSignal != "LONG" {
		return candidate, false, nil
	}
	if signalMode == "short" && finalSignal != "SHORT" {
		return candidate, false, nil
	}
	tradable := (finalSignal == "LONG" || finalSignal == "SHORT") && finalConfidence >= minConfidence
	return candidate, tradable, nil
}

func buildScanCacheKey(timeframe string, universeLimit, topN, minConfidence int, signalMode string) string {
	return strings.Join([]string{
		strings.ToLower(strings.TrimSpace(timeframe)),
		strconv.Itoa(universeLimit),
		strconv.Itoa(topN),
		strconv.Itoa(minConfidence),
		signalMode,
	}, "|")
}

func getScanCache(key string) (models.ScanResponse, bool) {
	now := time.Now()
	scanCache.RLock()
	entry, ok := scanCache.data[key]
	scanCache.RUnlock()
	if !ok {
		return models.ScanResponse{}, false
	}
	if now.After(entry.expiresAt) {
		scanCache.Lock()
		delete(scanCache.data, key)
		scanCache.Unlock()
		return models.ScanResponse{}, false
	}
	return entry.resp, true
}

func setScanCache(key string, resp models.ScanResponse, ttl time.Duration) {
	scanCache.Lock()
	scanCache.data[key] = scanCacheEntry{
		resp:      resp,
		expiresAt: time.Now().Add(ttl),
	}
	scanCache.Unlock()
}

func (h *CryptoHandler) storeScanSnapshot(resp models.ScanResponse) {
	payload, err := json.Marshal(resp)
	if err != nil {
		return
	}
	record := models.ScanSnapshot{
		Timeframe:     resp.Timeframe,
		UniverseSize:  resp.UniverseSize,
		Scanned:       resp.Scanned,
		TradableCount: resp.TradableCount,
		MinConfidence: resp.MinConfidence,
		SignalMode:    resp.SignalMode,
		Payload:       string(payload),
	}
	h.db.Create(&record)
}

func futureReturn(kl []models.KlineData, idx, step int, entry float64) (float64, bool) {
	target := idx + step
	if step <= 0 || target >= len(kl) {
		return 0, false
	}
	return returnPct(entry, kl[target].Close), true
}

func (h *CryptoHandler) calibrateConfidence(symbol, timeframe, signal string, confidence int) int {
	if signal == "WAIT" {
		return confidence
	}
	low, high := confidenceRange(confidence)
	if low > high {
		return confidence
	}

	type stats struct {
		Total int64
		Wins  int64
	}
	var s stats
	err := h.db.Table("signal_outcomes").
		Select("COUNT(*) AS total, SUM(CASE WHEN label = 'WIN' THEN 1 ELSE 0 END) AS wins").
		Where("symbol = ? AND timeframe = ? AND signal = ? AND confidence BETWEEN ? AND ? AND evaluated_at >= ?",
			symbol, timeframe, signal, low, high, time.Now().AddDate(0, 0, -30)).
		Scan(&s).Error
	if err != nil || s.Total < 20 {
		return confidence
	}

	winRate := float64(s.Wins) / float64(s.Total) * 100
	calibrated := int(math.Round(float64(confidence)*0.6 + winRate*0.4))
	if calibrated < 0 {
		return 0
	}
	if calibrated > 100 {
		return 100
	}
	return calibrated
}

func confidenceRange(conf int) (int, int) {
	switch {
	case conf <= 40:
		return 0, 40
	case conf <= 60:
		return 41, 60
	case conf <= 80:
		return 61, 80
	default:
		return 81, 100
	}
}

func returnPct(entry, exit float64) float64 {
	if entry == 0 {
		return 0
	}
	return ((exit - entry) / entry) * 100
}

func orientReturn(signal string, ret float64) float64 {
	if signal == "SHORT" {
		return -ret
	}
	return ret
}

func classifyOutcome(signal string, rawRet4h float64) string {
	if signal == "WAIT" {
		return "NEUTRAL"
	}
	ret := orientReturn(signal, rawRet4h)
	switch {
	case ret >= 0.35:
		return "WIN"
	case ret <= -0.35:
		return "LOSS"
	default:
		return "NEUTRAL"
	}
}

func adverseExcursion(signal string, entry float64, candles []models.KlineData) (float64, float64) {
	if entry <= 0 || len(candles) == 0 {
		return 0, 0
	}
	mfe := -999.0
	mae := 999.0
	for _, c := range candles {
		var best float64
		var worst float64
		if signal == "SHORT" {
			best = returnPct(entry, c.Low) * -1
			worst = returnPct(entry, c.High) * -1
		} else {
			best = returnPct(entry, c.High)
			worst = returnPct(entry, c.Low)
		}
		if best > mfe {
			mfe = best
		}
		if worst < mae {
			mae = worst
		}
	}
	if mfe == -999.0 {
		mfe = 0
	}
	if mae == 999.0 {
		mae = 0
	}
	return mfe, mae
}

func confidenceBucketKey(confidence int) string {
	switch {
	case confidence <= 40:
		return "0-40"
	case confidence <= 60:
		return "41-60"
	case confidence <= 80:
		return "61-80"
	default:
		return "81-100"
	}
}

func findSignalCandleIndex(kl []models.KlineData, signalAtMs int64) int {
	for i, c := range kl {
		if c.CloseTime >= signalAtMs {
			return i
		}
	}
	return -1
}

func timeframeToMinutes(tf string) int {
	switch strings.ToLower(strings.TrimSpace(tf)) {
	case "1m":
		return 1
	case "5m":
		return 5
	case "15m":
		return 15
	case "30m":
		return 30
	case "1h":
		return 60
	case "2h":
		return 120
	case "4h":
		return 240
	case "1d":
		return 1440
	case "1w":
		return 10080
	default:
		return 0
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// =============================================
// FUNDING RATE FETCH (Binance Futures)
// =============================================

// fetchFundingRate mengambil funding rate terkini dari Binance Futures public API.
// Mengembalikan 0 jika pair tidak ditemukan atau terjadi error (graceful degradation).
func fetchFundingRate(indodaxSymbol string) float64 {
	binanceSymbol := indodaxToBinanceFutures(indodaxSymbol)
	url := fmt.Sprintf("https://fapi.binance.com/fapi/v1/premiumIndex?symbol=%s", binanceSymbol)

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0
	}

	var result struct {
		LastFundingRate string `json:"lastFundingRate"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return 0
	}

	rate, err := strconv.ParseFloat(result.LastFundingRate, 64)
	if err != nil {
		return 0
	}
	return rate
}

// indodaxToBinanceFutures mengkonversi symbol Indodax (misal BTCIDR) ke format Binance Futures (BTCUSDT).
func indodaxToBinanceFutures(symbol string) string {
	s := strings.ToUpper(symbol)
	// Hapus suffix IDR, USDT, atau USD
	for _, suffix := range []string{"IDR", "USDT", "USD"} {
		if strings.HasSuffix(s, suffix) {
			s = strings.TrimSuffix(s, suffix)
			break
		}
	}
	return s + "USDT"
}
