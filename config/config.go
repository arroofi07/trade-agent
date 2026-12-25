package config

import (
	"log"
	"os"

	"github.com/joho/godotenv"
)

// Config menyimpan semua konfigurasi aplikasi
type Config struct {
	AnalysisV3Enabled     bool
	Port                  string
	OpenAIKey             string
	OpenAIModel           string
	OpenAIReasoningEffort string // OPENAI_REASONING_EFFORT: minimal|low|medium|high (GPT-5), default low
	ClaudeKey             string // ANTHROPIC_API_KEY
	ClaudeModel           string // CLAUDE_MODEL (opsional, default claude-sonnet-4-6)
	ClaudeBaseURL         string // ANTHROPIC_BASE_URL (opsional, untuk proxy)
	AIModel               string // AI_MODEL: "claude" | "gpt", default "claude"
	DatabaseURL           string
	Database              DatabaseSettings
}

// Load membaca konfigurasi dari file .env
func Load() *Config {
	if err := godotenv.Load(); err != nil {
		log.Println("⚠️  Tidak ada file .env, menggunakan environment variable system")
	}

	cfg := &Config{
		AnalysisV3Enabled:     getEnv("ANALYSIS_V3_ENABLED", "false") == "true",
		Port:                  getEnv("PORT", "3000"),
		OpenAIKey:             getEnv("OPENAI_API_KEY", ""),
		OpenAIModel:           getEnv("OPENAI_MODEL", "gpt-4o"),
		OpenAIReasoningEffort: getEnv("OPENAI_REASONING_EFFORT", "low"),
		ClaudeKey:             getEnv("ANTHROPIC_API_KEY", ""),
		ClaudeModel:           getEnv("CLAUDE_MODEL", ""),
		ClaudeBaseURL:         getEnv("ANTHROPIC_BASE_URL", ""),
		AIModel:               getEnv("AI_MODEL", "claude"),
		DatabaseURL:           getEnv("DATABASE_URL", ""),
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

	return cfg
}

func getEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}
