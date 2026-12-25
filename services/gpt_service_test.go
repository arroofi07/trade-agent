package services

import (
	"testing"

	openai "github.com/sashabaranov/go-openai"
)

func TestOpenAIChatRequestUsesCompatibleTokenLimit(t *testing.T) {
	tests := []struct {
		model                   string
		wantMaxTokens           int
		wantMaxCompletionTokens int
		wantTemperature         float32
	}{
		{model: "gpt-6-luna", wantMaxCompletionTokens: 500, wantTemperature: 0},
		{model: "gpt-5-mini", wantMaxCompletionTokens: 500, wantTemperature: 0},
		{model: "gpt-4o", wantMaxTokens: 500, wantTemperature: 0.1},
	}

	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			req := openAIChatRequest(tt.model, []openai.ChatCompletionMessage{}, nil, 500, "low")
			if req.MaxTokens != tt.wantMaxTokens ||
				req.MaxCompletionTokens != tt.wantMaxCompletionTokens ||
				req.Temperature != tt.wantTemperature {
				t.Fatalf("unexpected token/temperature settings: MaxTokens=%d MaxCompletionTokens=%d Temperature=%v",
					req.MaxTokens, req.MaxCompletionTokens, req.Temperature)
			}
		})
	}
}
