package services

import (
	"testing"

	"api-trade/config"
)

func TestNewAIServiceGPTModeDoesNotConfigureClaudeFallback(t *testing.T) {
	svc := NewAIService(&config.Config{
		AIModel:   "gpt",
		OpenAIKey: "openai-key",
		ClaudeKey: "anthropic-key",
	})
	if svc.primaryName != "gpt" || svc.primary == nil || svc.fallback != nil {
		t.Fatalf("GPT mode should configure GPT only: %+v", svc)
	}
}
