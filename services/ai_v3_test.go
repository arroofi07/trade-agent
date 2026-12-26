package services

import (
	"api-trade/config"
	"api-trade/services/analysisv3"
	"context"
	"errors"
	"testing"
	"time"
)

func TestStrictV3Verdict(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, `{"verdict":"LONG","reason":"x"}`, `{"verdict":"approve","reason":""}`, `{"verdict":"approve","reason":"x","signal":"SHORT"}`, "```json\n{}\n```", `{"verdict":"approve","reason":"x"} {}`} {
		if _, e := parseV3Verdict(raw); e == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, verdict := range []string{"approve", "reject", "insufficient_data"} {
		got, e := parseV3Verdict(`{"verdict":"` + verdict + `","reason":"Fixture."}`)
		if e != nil || got.Verdict != verdict {
			t.Fatal(got, e)
		}
	}
	got, e := parseV3Verdict("```json\n{\"verdict\":\"approve\",\"reason\":\"Fixture.\"}\n```")
	if e != nil || got.Verdict != "approve" {
		t.Fatal(got, e)
	}
}

func TestV3ValidatorFallback(t *testing.T) {
	for _, mode := range []string{"error", "malformed", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			fallbackCalls := 0
			v := &V3Validator{attemptTimeout: 10 * time.Millisecond, providers: []v3Provider{
				{name: "primary", call: func(ctx context.Context, p string) (string, error) {
					switch mode {
					case "error":
						return "", errors.New("fixture")
					case "timeout":
						<-ctx.Done()
						return "", ctx.Err()
					default:
						return `{"signal":"SHORT"}`, nil
					}
				}},
				{name: "fallback", call: func(ctx context.Context, p string) (string, error) {
					fallbackCalls++
					return `{"verdict":"approve","reason":"Fixture."}`, nil
				}},
			}}
			got := v.Validate(context.Background(), &analysisv3.Analysis{})
			if got.Status != "validated" || got.Provider != "fallback" || fallbackCalls != 1 {
				t.Fatalf("%+v", got)
			}
		})
	}
	v := &V3Validator{attemptTimeout: time.Second, providers: []v3Provider{{name: "one", call: func(context.Context, string) (string, error) { return "", errors.New("fixture") }}, {name: "two", call: func(context.Context, string) (string, error) { return "", errors.New("fixture") }}}}
	if got := v.Validate(context.Background(), &analysisv3.Analysis{}); got.Status != "ai_unavailable" {
		t.Fatal(got)
	}
}

func TestV3ValidatorGPTModeUsesClaudeFallback(t *testing.T) {
	v := NewV3Validator(&config.Config{
		AIModel:     "gpt",
		OpenAIKey:   "openai-key",
		OpenAIModel: "gpt-test",
		ClaudeKey:   "anthropic-key",
	})
	if len(v.providers) != 2 || v.providers[0].name != "gpt-test" {
		t.Fatalf("GPT mode should try GPT first and keep Claude fallback, got providers: %+v", v.providers)
	}
}

func TestV3RejectionIsNotProviderFailure(t *testing.T) {
	v := &V3Validator{attemptTimeout: time.Second, providers: []v3Provider{{name: "primary", call: func(context.Context, string) (string, error) {
		return `{"verdict":"reject","reason":"Fixture contradiction."}`, nil
	}}, {name: "fallback", call: func(context.Context, string) (string, error) {
		t.Fatal("rejection must not retry until approved")
		return "", nil
	}}}}
	got := v.Validate(context.Background(), &analysisv3.Analysis{})
	if got.Verdict != "reject" {
		t.Fatal(got)
	}
}
