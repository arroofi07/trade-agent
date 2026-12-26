package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	"api-trade/config"
	"api-trade/services/analysisv3"
	"github.com/anthropics/anthropic-sdk-go"
	openai "github.com/sashabaranov/go-openai"
)

const validatorV3Prompt = `Validate the supplied futures candidate using only the supplied market data.
You may approve or reject it, but must never reverse LONG/SHORT, set confidence, change trade levels, or recommend leverage.
signal_strength is an uncalibrated heuristic, NOT a probability of profit. Evaluate trend, momentum, divergence, timeframe support and missing/invalid data.
as_of is the analysis cutoff. quality.last_close is the last completed candle close and must not be treated as a future timestamp. The latest candle in each timeframe may still be running, matching V2.
Use insufficient_data only when required primary-timeframe evidence is actually missing or invalid. Optional gaps such as next_funding, or a still-running latest candle, are not enough by themselves to reject validation.
Explain briefly in Indonesian without revealing private reasoning.
Return exactly one JSON object with these two required fields and no other fields:
{"verdict":"approve|reject|insufficient_data","reason":"brief explanation"}`

type v3Provider struct {
	name string
	call func(context.Context, string) (string, error)
}
type V3Validator struct {
	providers      []v3Provider
	attemptTimeout time.Duration
}

func NewV3Validator(cfg *config.Config) *V3Validator {
	v := &V3Validator{attemptTimeout: 25 * time.Second}
	var gpt, claude *v3Provider
	if cfg.OpenAIKey != "" {
		s := NewGPTService(cfg)
		gpt = &v3Provider{name: s.model, call: func(ctx context.Context, payload string) (string, error) {
			r, err := s.client.CreateChatCompletion(ctx, openAIChatRequest(s.model, []openai.ChatCompletionMessage{{Role: "system", Content: validatorV3Prompt}, {Role: "user", Content: payload}}, &openai.ChatCompletionResponseFormat{Type: openai.ChatCompletionResponseFormatTypeJSONObject}, gptMaxOutputTokens(s.model, 500, s.reasoningEffort), s.reasoningEffort))
			if err != nil {
				return "", err
			}
			if len(r.Choices) != 1 || r.Choices[0].Message.Refusal != "" {
				return "", errors.New("incomplete or refused validator response")
			}
			text := extractAssistantText(r.Choices[0].Message)
			if r.Choices[0].FinishReason != openai.FinishReasonStop {
				if _, parseErr := parseV3Verdict(text); parseErr != nil {
					return "", errors.New("incomplete or refused validator response")
				}
			}
			return text, nil
		}}
	}
	if cfg.ClaudeKey != "" {
		s := NewClaudeService(cfg)
		claude = &v3Provider{name: s.model, call: func(ctx context.Context, payload string) (string, error) {
			r, err := s.client.Messages.New(ctx, anthropic.MessageNewParams{Model: anthropic.Model(s.model), MaxTokens: 600, System: []anthropic.TextBlockParam{{Text: validatorV3Prompt}}, Messages: []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(payload))}})
			if err != nil {
				return "", err
			}
			if string(r.StopReason) != "end_turn" {
				return "", errors.New("incomplete validator response")
			}
			var content strings.Builder
			for _, block := range r.Content {
				if block.Type == "text" {
					content.WriteString(block.Text)
				}
			}
			return content.String(), nil
		}}
	}
	ordered := []*v3Provider{claude, gpt}
	if cfg.AIModel == "gpt" {
		ordered = []*v3Provider{gpt, claude}
	}
	for _, p := range ordered {
		if p != nil {
			v.providers = append(v.providers, *p)
		}
	}
	return v
}

func parseV3Verdict(raw string) (analysisv3.Validation, error) {
	var result struct {
		Verdict string `json:"verdict"`
		Reason  string `json:"reason"`
	}
	raw = strings.TrimSpace(stripMarkdownJSON(raw))
	if start, end := strings.Index(raw, "{"), strings.LastIndex(raw, "}"); start >= 0 && end > start {
		raw = raw[start : end+1]
	}
	if len(raw) > 8192 {
		return analysisv3.Validation{}, errors.New("oversized validator output")
	}
	dec := json.NewDecoder(bytes.NewBufferString(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&result); err != nil {
		return analysisv3.Validation{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return analysisv3.Validation{}, errors.New("trailing validator output")
	}
	if result.Verdict != "approve" && result.Verdict != "reject" && result.Verdict != "insufficient_data" {
		return analysisv3.Validation{}, errors.New("invalid verdict")
	}
	if strings.TrimSpace(result.Reason) == "" || len(result.Reason) > 2000 {
		return analysisv3.Validation{}, errors.New("invalid verdict reason")
	}
	return analysisv3.Validation{Status: "validated", Verdict: result.Verdict, Reason: strings.TrimSpace(result.Reason)}, nil
}

func (v *V3Validator) Validate(ctx context.Context, a *analysisv3.Analysis) analysisv3.Validation {
	payload, err := json.Marshal(a)
	if err != nil {
		return analysisv3.Validation{Status: "ai_unavailable"}
	}
	for _, p := range v.providers {
		if ctx.Err() != nil {
			break
		}
		attempt, cancel := context.WithTimeout(ctx, v.attemptTimeout)
		raw, err := p.call(attempt, string(payload))
		attemptErr := attempt.Err()
		cancel()
		if err == nil && attemptErr != nil {
			err = attemptErr
		}
		if err == nil {
			result, parseErr := parseV3Verdict(raw)
			if parseErr == nil {
				result.Provider = p.name
				return result
			}
			err = parseErr
		}
		// Do not log API response bodies, prompts, credentials, or raw SDK errors.
		slog.Warn("v3_validator_failed", "analysis_id", a.ID, "provider", p.name, "timeout", errors.Is(err, context.DeadlineExceeded))
	}
	return analysisv3.Validation{Status: "ai_unavailable"}
}
