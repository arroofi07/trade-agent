package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http/httptest"
	"testing"
	"time"

	"api-trade/models"
	"api-trade/services/analysisv3"
	"api-trade/services/bitget"
	"github.com/gofiber/fiber/v3"
)

type handlerMarket struct{}

func (handlerMarket) Instrument(context.Context, string) (analysisv3.Instrument, error) {
	return analysisv3.Instrument{Exchange: "bitget", MarketType: "linear_perpetual", Symbol: "BTCUSDT", QuoteCurrency: "USDT", SettleCurrency: "USDT", TickSize: "0.01"}, nil
}
func (handlerMarket) Ticker(context.Context, string) (analysisv3.Ticker, error) {
	return analysisv3.Ticker{Symbol: "BTCUSDT", Last: 117.8702, Bid: 117.86, Ask: 117.88, Volume24h: 1000000, AsOf: time.Now()}, nil
}
func (handlerMarket) Candles(_ context.Context, _ string, tf string, at time.Time) ([]models.KlineData, error) {
	d, _ := analysisv3.Duration(tf)
	end := at.Truncate(d)
	out := make([]models.KlineData, 200)
	for i := range out {
		p := 100 + float64(i)*0.05 + float64(i*i)*0.0002
		start := end.Add(time.Duration(i-200) * d)
		out[i] = models.KlineData{OpenTime: start.UnixMilli(), CloseTime: start.Add(d).UnixMilli(), Open: p - 0.1, Close: p, High: p + 0.5, Low: p - 0.5, Volume: 1000}
	}
	return out, nil
}
func (handlerMarket) Universe(context.Context, int, string) ([]string, error) {
	return []string{"BTCUSDT"}, nil
}

type partialHandlerMarket struct{ handlerMarket }

func (partialHandlerMarket) Candles(context.Context, string, string, time.Time) ([]models.KlineData, error) {
	return nil, errors.New("market unavailable")
}

func TestAnalysisV3HTTPContract(t *testing.T) {
	app := fiber.New()
	h := &AnalysisV3Handler{Service: analysisv3.New(handlerMarket{}, nil, nil)}
	app.Get("/analyze/:symbol", h.Analyze)
	app.Get("/scan", h.Scan)
	for _, tt := range []struct {
		path   string
		status int
	}{{"/analyze/BTC", 200}, {"/analyze/BTC?timeframe=5m", 400}, {"/scan?min_strength=invalid", 400}, {"/scan?universe_limit=0", 400}, {"/scan?universe_limit=101", 400}, {"/scan?top=41", 400}, {"/scan?sort_by=confidence", 400}, {"/scan?signal_mode=buy", 400}, {"/scan?universe=meme", 400}, {"/scan?timeframe=2h", 400}, {"/scan", 200}, {"/scan?universe=gainer&universe_limit=40&top=10", 200}} {
		res, err := app.Test(httptest.NewRequest("GET", tt.path, nil))
		if err != nil {
			t.Fatal(err)
		}
		var payload map[string]any
		err = json.NewDecoder(res.Body).Decode(&payload)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != tt.status {
			t.Fatalf("%s: %d %+v", tt.path, res.StatusCode, payload)
		}
		if tt.path == "/analyze/BTC" {
			if payload["final_signal"] != "LONG" || payload["calibration_status"] != "uncalibrated" || payload["trade_plan"] == nil {
				t.Fatal(payload)
			}
			for _, absent := range []string{"confidence", "final_confidence", "leverage"} {
				if _, ok := payload[absent]; ok {
					t.Fatalf("misleading field %s", absent)
				}
			}
			if payload["ai"].(map[string]any)["status"] != "ai_unavailable" {
				t.Fatal(payload)
			}
		}
	}
}

type handlerExecutor struct{ calls int }

func (e *handlerExecutor) Execute(context.Context, []*analysisv3.Analysis) []bitget.Execution {
	e.calls++
	return []bitget.Execution{{Status: "submitted"}}
}

func TestExecuteScanRequiresBearer(t *testing.T) {
	executor := &handlerExecutor{}
	app := fiber.New()
	h := &AnalysisV3Handler{
		Service: analysisv3.New(handlerMarket{}, nil, nil), Executor: executor,
		AutomationToken: "0123456789abcdef0123456789abcdef",
	}
	app.Post("/scan/execute", h.ExecuteScan)
	for _, tc := range []struct {
		authorization string
		status        int
	}{
		{"", 401}, {"Bearer wrong", 401},
		{"Bearer 0123456789abcdef0123456789abcdef", 200},
	} {
		req := httptest.NewRequest("POST", "/scan/execute", nil)
		req.Header.Set("Authorization", tc.authorization)
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != tc.status {
			t.Fatalf("authorization %q: got %d, want %d", tc.authorization, res.StatusCode, tc.status)
		}
	}
	if executor.calls != 1 {
		t.Fatalf("executor called %d times", executor.calls)
	}
}

func TestExecuteScanRejectsPartialScan(t *testing.T) {
	executor := &handlerExecutor{}
	app := fiber.New()
	h := &AnalysisV3Handler{
		Service: analysisv3.New(partialHandlerMarket{}, nil, nil), Executor: executor,
		AutomationToken: "0123456789abcdef0123456789abcdef",
	}
	app.Post("/scan/execute", h.ExecuteScan)
	req := httptest.NewRequest("POST", "/scan/execute", nil)
	req.Header.Set("Authorization", "Bearer 0123456789abcdef0123456789abcdef")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 503 || executor.calls != 0 {
		t.Fatalf("status=%d executor_calls=%d", res.StatusCode, executor.calls)
	}
}

type mixedPartialMarket struct{ handlerMarket }

func (mixedPartialMarket) Universe(context.Context, int, string) ([]string, error) {
	return []string{"BTCUSDT", "ETHUSDT"}, nil
}
func (m mixedPartialMarket) Instrument(ctx context.Context, symbol string) (analysisv3.Instrument, error) {
	inst, err := m.handlerMarket.Instrument(ctx, symbol)
	if err != nil {
		return inst, err
	}
	if symbol == "ETHUSDT" || symbol == "ETH" {
		return analysisv3.Instrument{}, errors.New("market unavailable")
	}
	return inst, nil
}

func TestExecuteScanRunsCompletedCandidatesWhenPartial(t *testing.T) {
	executor := &handlerExecutor{}
	app := fiber.New()
	h := &AnalysisV3Handler{
		Service: analysisv3.New(mixedPartialMarket{}, nil, nil), Executor: executor,
		AutomationToken: "0123456789abcdef0123456789abcdef",
	}
	app.Post("/scan/execute", h.ExecuteScan)
	req := httptest.NewRequest("POST", "/scan/execute", nil)
	req.Header.Set("Authorization", "Bearer 0123456789abcdef0123456789abcdef")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || executor.calls != 1 {
		t.Fatalf("status=%d executor_calls=%d", res.StatusCode, executor.calls)
	}
}

func TestExecuteSymbolRequiresBearerAndRunsAnalysis(t *testing.T) {
	executor := &handlerExecutor{}
	app := fiber.New()
	h := &AnalysisV3Handler{
		Service: analysisv3.New(handlerMarket{}, nil, nil), Executor: executor,
		AutomationToken: "0123456789abcdef0123456789abcdef",
	}
	app.Post("/analyze/:symbol/execute", h.ExecuteSymbol)
	req := httptest.NewRequest("POST", "/analyze/BTC/execute", nil)
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 || executor.calls != 0 {
		t.Fatalf("unauthenticated status=%d calls=%d", res.StatusCode, executor.calls)
	}
	req = httptest.NewRequest("POST", "/analyze/BTC/execute", nil)
	req.Header.Set("Authorization", "Bearer 0123456789abcdef0123456789abcdef")
	res, err = app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || executor.calls != 0 {
		t.Fatalf("strength below 57 must not execute: status=%d executor_calls=%d", res.StatusCode, executor.calls)
	}
}

type strongHandlerMarket struct{ handlerMarket }

func (strongHandlerMarket) Ticker(context.Context, string) (analysisv3.Ticker, error) {
	last := 100 + 199*0.08 + 1.2*math.Sin(199.0/3+2.4)
	return analysisv3.Ticker{Symbol: "BTCUSDT", Last: last, Bid: last - 0.05, Ask: last + 0.05, Volume24h: 1000000, AsOf: time.Now()}, nil
}
func (strongHandlerMarket) Candles(_ context.Context, _ string, tf string, at time.Time) ([]models.KlineData, error) {
	d, _ := analysisv3.Duration(tf)
	end := at.Truncate(d)
	out := make([]models.KlineData, 200)
	for i := range out {
		p := 100 + float64(i)*0.08 + 1.2*math.Sin(float64(i)/3+2.4)
		start := end.Add(time.Duration(i-200) * d)
		out[i] = models.KlineData{OpenTime: start.UnixMilli(), CloseTime: start.Add(d).UnixMilli(), Open: p - 0.12, Close: p, High: p + 0.3, Low: p - 0.3, Volume: 2000 + float64(i)*8}
	}
	return out, nil
}

func TestExecuteSymbolRunsWhenStrengthAbove56(t *testing.T) {
	executor := &handlerExecutor{}
	app := fiber.New()
	h := &AnalysisV3Handler{
		Service: analysisv3.New(strongHandlerMarket{}, nil, nil), Executor: executor,
		AutomationToken: "0123456789abcdef0123456789abcdef",
	}
	app.Post("/analyze/:symbol/execute", h.ExecuteSymbol)
	req := httptest.NewRequest("POST", "/analyze/BTC/execute", nil)
	req.Header.Set("Authorization", "Bearer 0123456789abcdef0123456789abcdef")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("status=%d", res.StatusCode)
	}
	if executor.calls != 1 {
		var payload map[string]any
		_ = json.NewDecoder(res.Body).Decode(&payload)
		t.Fatalf("executor_calls=%d payload=%v", executor.calls, payload)
	}
}
