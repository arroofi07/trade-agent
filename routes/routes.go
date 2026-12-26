package routes

import (
	"api-trade/config"
	"api-trade/database"
	"api-trade/handlers"
	"api-trade/services"
	"api-trade/services/analysisv3"
	"api-trade/services/bitget"
	"context"
	"log"
	"time"

	"github.com/gofiber/fiber/v3"
)

// Setup mendaftarkan semua route ke instance Fiber
func Setup(app *fiber.App, cfg *config.Config) {
	// Inisialisasi semua service
	// V1 tetap menggunakan data market spot Indodax.
	marketSvc := services.NewIndodaxService()
	// V2 futures analysis uses Bitget USDT perpetual market data.
	v2MarketSvc := services.NewBitgetFuturesMarketService()
	indicatorSvc := services.NewIndicatorService()
	gptSvc := services.NewGPTService(cfg)
	// V2 services
	patternSvc := services.NewPatternService()
	quantSvc := services.NewQuantService()
	aiSvc := services.NewAIService(cfg)

	// Inisialisasi handler
	cryptoHandler := handlers.NewCryptoHandler(marketSvc, v2MarketSvc, indicatorSvc, gptSvc, patternSvc, quantSvc, aiSvc)

	// ==========================================
	// Health Check
	// ==========================================
	app.Get("/health", cryptoHandler.Health)
	app.Get("/ready", func(c fiber.Ctx) error {
		if database.DB != nil {
			sqlDB, err := database.DB.DB()
			if err == nil {
				ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
				defer cancel()
				if sqlDB.PingContext(ctx) == nil {
					return c.JSON(fiber.Map{"status": "ready"})
				}
			}
		}
		return c.Status(503).JSON(fiber.Map{"status": "unavailable"})
	})
	// Kompatibilitas klien yang memanggil /trending tanpa prefix /api
	app.Get("/trending", cryptoHandler.GetTrending)

	// ==========================================
	// API Routes
	// ==========================================
	api := app.Group("/api")
	// Alias di /api (tanpa /crypto) — daftarkan di sini agar jelas dan konsisten
	api.Get("/analyze-v2/:symbol", cryptoHandler.AnalyzeV2)
	api.Get("/price/:symbol", cryptoHandler.GetPrice)
	api.Get("/trending", cryptoHandler.GetTrending)
	api.Get("/analyze/:symbol", cryptoHandler.Analyze)
	api.Get("/scan-opportunities", cryptoHandler.ScanOpportunities)

	crypto := api.Group("/crypto")
	if cfg.AnalysisV3Enabled {
		v3 := &handlers.AnalysisV3Handler{Service: analysisv3.New(analysisv3.NewBitget(), services.NewV3Validator(cfg), database.V3Store{DB: database.DB})}
		if cfg.BitgetTestnetAutoTrade || cfg.BitgetLiveAutoTrade {
			settings := bitget.Settings{
				RiskPercent: cfg.BitgetRiskPercent, DailyLossLimit: cfg.BitgetDailyLossLimit,
				MaxLeverage: cfg.BitgetMaxLeverage, MaxOpenPositions: cfg.BitgetMaxPositions,
				Live: cfg.BitgetLiveAutoTrade,
			}
			if cfg.BitgetLiveAutoTrade {
				settings.APIKey, settings.APISecret, settings.Passphrase = cfg.BitgetLiveAPIKey, cfg.BitgetLiveAPISecret, cfg.BitgetLivePassphrase
			} else {
				settings.APIKey, settings.APISecret, settings.Passphrase = cfg.BitgetAPIKey, cfg.BitgetAPISecret, cfg.BitgetPassphrase
			}
			executor, err := bitget.NewExecutor(settings, database.BitgetJournal{DB: database.DB})
			if err != nil {
				log.Printf("Bitget execution disabled: %v", err)
			} else {
				v3.Executor = executor
				v3.AutomationToken = cfg.BitgetAutomationToken
			}
		}
		crypto.Get("/analyze-v3/:symbol", v3.Analyze)
		crypto.Post("/analyze-v3/:symbol/execute", v3.ExecuteSymbol)
		crypto.Get("/scan-opportunities-v3", v3.Scan)
		crypto.Post("/scan-opportunities-v3/execute", v3.ExecuteScan)
	}

	// GET /api/crypto/analyze/:symbol?timeframe=1h
	// Analisis teknikal lengkap dengan AI (v1, backward compatible)
	crypto.Get("/analyze/:symbol", cryptoHandler.Analyze)

	// GET /api/crypto/analyze-v2/:symbol?timeframe=1h
	// Analisis v2: patterns + quant scoring + MTF + Claude AI
	crypto.Get("/analyze-v2/:symbol", cryptoHandler.AnalyzeV2)

	// GET /api/crypto/price/:symbol
	// Harga realtime
	crypto.Get("/price/:symbol", cryptoHandler.GetPrice)

	// GET /api/crypto/klines/:symbol?timeframe=1h&limit=100
	// Data candlestick
	crypto.Get("/klines/:symbol", cryptoHandler.GetKlines)

	// GET /api/crypto/indicators/:symbol?timeframe=1h
	// Semua indikator teknikal (tanpa AI)
	crypto.Get("/indicators/:symbol", cryptoHandler.GetIndicators)

	// GET /api/crypto/trending?limit=20
	// Pair IDR teratas menurut volume (IDR)
	crypto.Get("/trending", cryptoHandler.GetTrending)
	// GET /api/crypto/scan-opportunities?timeframe=1h&universe_limit=20&top=5&min_confidence=65
	crypto.Get("/scan-opportunities", cryptoHandler.ScanOpportunities)
	// POST /api/crypto/scan-opportunities/store?timeframe=1h&store=true
	// Cocok untuk dipanggil oleh scheduler eksternal (cron).
	crypto.Post("/scan-opportunities/store", cryptoHandler.ScanOpportunities)

	// GET /api/crypto/history/:symbol?limit=20
	// History analisis dari Supabase
	crypto.Get("/history/:symbol", cryptoHandler.GetHistory)
	// GET /api/crypto/performance/:symbol?timeframe=1h&days=30
	crypto.Get("/performance/:symbol", cryptoHandler.GetPerformance)
	// POST /api/crypto/label-outcomes/:symbol?timeframe=1h&limit=100
	crypto.Post("/label-outcomes/:symbol", cryptoHandler.LabelOutcomes)
}
