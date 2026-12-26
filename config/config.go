package config

import (
	"fmt"
	"log"
	"math"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

// Config menyimpan semua konfigurasi aplikasi
type Config struct {
	AnalysisV3Enabled      bool
	BitgetTestnetAutoTrade bool
	BitgetLiveAutoTrade    bool
	BitgetAPIKey           string
	BitgetAPISecret        string
	BitgetPassphrase       string
	BitgetLiveAPIKey       string
	BitgetLiveAPISecret    string
	BitgetLivePassphrase   string
	BitgetAutomationToken  string
	BitgetRiskPercent      float64
	BitgetDailyLossLimit   float64
	BitgetMaxLeverage      int
	BitgetMaxPositions     int
	Port                   string
	OpenAIKey              string
	OpenAIModel            string
	OpenAIReasoningEffort  string // OPENAI_REASONING_EFFORT: minimal|low|medium|high (GPT-5), default low
	ClaudeKey              string // ANTHROPIC_API_KEY
	ClaudeModel            string // CLAUDE_MODEL (opsional, default claude-sonnet-4-6)
	ClaudeBaseURL          string // ANTHROPIC_BASE_URL (opsional, untuk proxy)
	AIModel                string // AI_MODEL: "claude" | "gpt", default "gpt"
	DatabaseURL            string
	Database               DatabaseSettings
}

// Load membaca konfigurasi dari file .env
func Load() *Config {
	if err := godotenv.Load(); err != nil {
		log.Println("⚠️  Tidak ada file .env, menggunakan environment variable system")
	}

	cfg := &Config{
		AnalysisV3Enabled:      getEnv("ANALYSIS_V3_ENABLED", "false") == "true",
		BitgetTestnetAutoTrade: getEnv("BITGET_TESTNET_AUTO_TRADE", "false") == "true",
		BitgetLiveAutoTrade:    getEnv("BITGET_LIVE_AUTO_TRADE", "false") == "true",
		BitgetAPIKey:           getEnv("BITGET_DEMO_API_KEY", ""),
		BitgetAPISecret:        getEnv("BITGET_DEMO_API_SECRET", ""),
		BitgetPassphrase:       getEnv("BITGET_DEMO_PASSPHRASE", ""),
		BitgetLiveAPIKey:       getEnv("BITGET_API_KEY", ""),
		BitgetLiveAPISecret:    getEnv("BITGET_API_SECRET", ""),
		BitgetLivePassphrase:   getEnv("BITGET_PASSPHRASE", ""),
		BitgetAutomationToken:  getEnv("BITGET_AUTOMATION_TOKEN", ""),
		Port:                   getEnv("PORT", "3000"),
		OpenAIKey:              getEnv("OPENAI_API_KEY", ""),
		OpenAIModel:            getEnv("OPENAI_MODEL", "gpt-6-luna"),
		OpenAIReasoningEffort:  getEnv("OPENAI_REASONING_EFFORT", "low"),
		ClaudeKey:              getEnv("ANTHROPIC_API_KEY", ""),
		ClaudeModel:            getEnv("CLAUDE_MODEL", ""),
		ClaudeBaseURL:          getEnv("ANTHROPIC_BASE_URL", ""),
		AIModel:                getEnv("AI_MODEL", "gpt"),
		DatabaseURL:            getEnv("DATABASE_URL", ""),
	}
	var err error
	cfg.BitgetRiskPercent, err = getFloatEnv("BITGET_RISK_PERCENT", 10)
	if err != nil || cfg.BitgetRiskPercent <= 0 || cfg.BitgetRiskPercent > 10 {
		log.Fatal("BITGET_RISK_PERCENT must be greater than 0 and at most 10")
	}
	cfg.BitgetDailyLossLimit, err = getFloatEnv("BITGET_DAILY_LOSS_LIMIT_USDT", 25)
	if err != nil || cfg.BitgetDailyLossLimit <= 0 {
		log.Fatal("BITGET_DAILY_LOSS_LIMIT_USDT must be greater than 0")
	}
	cfg.BitgetMaxLeverage, err = getIntEnv("BITGET_MAX_LEVERAGE", 15)
	if err != nil || cfg.BitgetMaxLeverage < 1 || cfg.BitgetMaxLeverage > 15 {
		log.Fatal("BITGET_MAX_LEVERAGE must be between 1 and 15")
	}
	cfg.BitgetMaxPositions, err = getIntEnv("BITGET_MAX_POSITIONS", 2)
	if err != nil || cfg.BitgetMaxPositions < 1 || cfg.BitgetMaxPositions > 2 {
		log.Fatal("BITGET_MAX_POSITIONS must be 1 or 2")
	}

	var dbErr error
	cfg.Database, dbErr = DatabaseSettingsFromEnv()
	if dbErr != nil {
		log.Fatal(dbErr)
	}

	// Validasi config kritis
	if cfg.AIModel == "claude" && cfg.ClaudeKey == "" {
		log.Println("⚠️  ANTHROPIC_API_KEY belum diset! Fitur analisis Claude tidak akan berfungsi.")
	}
	if cfg.AIModel == "gpt" && cfg.OpenAIKey == "" {
		log.Println("⚠️  OPENAI_API_KEY belum diset! Fitur analisis GPT tidak akan berfungsi.")
	}
	if cfg.DatabaseURL == "" {
		log.Fatal("❌ DATABASE_URL wajib diisi!")
	}
	if cfg.BitgetTestnetAutoTrade && cfg.BitgetLiveAutoTrade {
		log.Fatal("enable either BITGET_TESTNET_AUTO_TRADE or BITGET_LIVE_AUTO_TRADE, not both")
	}
	if cfg.BitgetTestnetAutoTrade || cfg.BitgetLiveAutoTrade {
		if !cfg.AnalysisV3Enabled {
			log.Fatal("Bitget execution requires ANALYSIS_V3_ENABLED=true")
		}
		if cfg.BitgetAutomationToken == "" {
			log.Fatal("Bitget execution requires BITGET_AUTOMATION_TOKEN")
		}
		if len(cfg.BitgetAutomationToken) < 32 {
			log.Fatal("BITGET_AUTOMATION_TOKEN must be at least 32 characters")
		}
	}
	if cfg.BitgetTestnetAutoTrade {
		if cfg.BitgetAPIKey == "" || cfg.BitgetAPISecret == "" || cfg.BitgetPassphrase == "" {
			log.Fatal("Bitget demo execution requires BITGET_DEMO_API_KEY, BITGET_DEMO_API_SECRET, and BITGET_DEMO_PASSPHRASE")
		}
	}
	if cfg.BitgetLiveAutoTrade {
		if cfg.BitgetLiveAPIKey == "" || cfg.BitgetLiveAPISecret == "" || cfg.BitgetLivePassphrase == "" {
			log.Fatal("Bitget live execution requires BITGET_API_KEY, BITGET_API_SECRET, and BITGET_PASSPHRASE")
		}
		if cfg.BitgetAPIKey != "" && cfg.BitgetLiveAPIKey == cfg.BitgetAPIKey {
			log.Fatal("Bitget live execution cannot reuse BITGET_DEMO_API_KEY")
		}
		log.Println("Bitget LIVE futures execution is enabled; orders will use real funds")
	}

	return cfg
}

func getEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}

func getFloatEnv(key string, fallback float64) (float64, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return 0, fmt.Errorf("%s must be a finite number", key)
	}
	return parsed, nil
}

func getIntEnv(key string, fallback int) (int, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return parsed, nil
}
