package analysisv3

import (
	"api-trade/models"
	"math"
	"testing"
	"time"
)

var fixtureTime = time.Date(2026, 12, 21, 12, 7, 0, 0, time.UTC)

func fixtureCandles(tf string, at time.Time) []models.KlineData {
	d, _ := Duration(tf)
	end := at.Truncate(d)
	out := make([]models.KlineData, 200)
	for i := range out {
		start := end.Add(time.Duration(i-200) * d)
		p := 100 + float64(i)*0.05 + float64(i*i)*0.0002
		out[i] = models.KlineData{OpenTime: start.UnixMilli(), CloseTime: start.Add(d).UnixMilli(), Open: p - 0.1, Close: p, High: p + 0.5, Low: p - 0.5, Volume: 1000}
	}
	return out
}

func TestCandleValidation(t *testing.T) {
	for _, tf := range timeframes {
		rows, q := ClosedCandles(fixtureCandles(tf, fixtureTime), tf, fixtureTime)
		if q.Status != "valid" || len(rows) != 100 {
			t.Fatalf("%s: %+v", tf, q)
		}
	}
	for _, tt := range []struct {
		name   string
		change func([]models.KlineData) []models.KlineData
		want   string
	}{
		{"running", func(r []models.KlineData) []models.KlineData {
			c := r[len(r)-1]
			c.OpenTime = c.CloseTime
			c.CloseTime += time.Hour.Milliseconds()
			return append(r, c)
		}, "valid"},
		{"duplicate", func(r []models.KlineData) []models.KlineData { return append(r, r[0]) }, "valid"},
		{"conflict", func(r []models.KlineData) []models.KlineData { c := r[0]; c.Volume++; return append(r, c) }, "invalid"},
		{"gap", func(r []models.KlineData) []models.KlineData { return append(r[:50], r[51:]...) }, "invalid"},
		{"stale", func(r []models.KlineData) []models.KlineData { return r[:len(r)-1] }, "invalid"},
		{"short", func(r []models.KlineData) []models.KlineData { return r[150:] }, "invalid"},
		{"v2_listing", func(r []models.KlineData) []models.KlineData { return r[len(r)-89:] }, "valid"},
		{"high", func(r []models.KlineData) []models.KlineData { r[4].High = r[4].Low; return r }, "invalid"},
		{"nan", func(r []models.KlineData) []models.KlineData { r[4].Close = math.NaN(); return r }, "invalid"},
		{"negative_volume", func(r []models.KlineData) []models.KlineData { r[4].Volume = -1; return r }, "invalid"},
		{"zero_volume", func(r []models.KlineData) []models.KlineData {
			for i := range r {
				r[i].Volume = 0
			}
			return r
		}, "invalid"},
		{"empty", func(r []models.KlineData) []models.KlineData { return nil }, "missing"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, q := ClosedCandles(tt.change(fixtureCandles("1h", fixtureTime)), "1h", fixtureTime)
			if q.Status != tt.want {
				t.Fatalf("%+v", q)
			}
		})
	}
}

func TestRunningCandleLastCloseIsCompletedBoundary(t *testing.T) {
	rows := fixtureCandles("1h", fixtureTime)
	running := rows[len(rows)-1]
	running.OpenTime = running.CloseTime
	running.CloseTime += time.Hour.Milliseconds()
	closed, q := ClosedCandles(append(rows, running), "1h", fixtureTime)
	if q.Status != "valid" || q.LastClose == nil {
		t.Fatalf("%+v", q)
	}
	if q.LastClose.After(fixtureTime) {
		t.Fatalf("running candle reported a future last_close: %s", q.LastClose.Format(time.RFC3339))
	}
	if closed[len(closed)-1].OpenTime != fixtureTime.Truncate(time.Hour).UnixMilli() {
		t.Fatal("running candle was dropped")
	}
}

func TestRiskPlan(t *testing.T) {
	quote := Ticker{Last: 100, Bid: 99.9, Ask: 100.1, Volume24h: 1000000}
	for _, signal := range []string{"LONG", "SHORT"} {
		p, e := BuildPlan(signal, quote, 1, "0.1")
		if e != nil {
			t.Fatal(e)
		}
		side := 1.0
		if signal == "SHORT" {
			side = -1
		}
		if side*(p.Entry-p.StopLoss) <= 0 {
			t.Fatal(p)
		}
		for i, target := range p.Targets {
			closeTo(t, "rr", p.RiskReward[i], side*(target-p.Entry)/math.Abs(p.Entry-p.StopLoss), 1e-12)
		}
		closeTo(t, "first rr", p.RiskReward[0], 1.5, 1e-10)
	}
	for _, tt := range []struct {
		name  string
		quote Ticker
		atr   float64
		tick  string
	}{
		{"collapsed_tick", quote, 1, "1000"},
		{"no_atr", quote, 0, "0.1"},
		{"nan_atr", quote, math.NaN(), "0.1"},
		{"low_volatility", quote, 0.01, "0.1"},
		{"high_volatility", quote, 5, "0.1"},
		{"volume", Ticker{Last: 100, Bid: 99, Ask: 101}, 1, "0.1"},
		{"crossed_quote", Ticker{Last: 100, Bid: 101, Ask: 99, Volume24h: 1000000}, 1, "0.1"},
		{"tick", quote, 1, "0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, e := BuildPlan("LONG", tt.quote, tt.atr, tt.tick); e == nil {
				t.Fatal("invalid plan accepted")
			}
		})
	}
	if _, e := BuildPlan("WAIT", quote, 1, "0.1"); e == nil {
		t.Fatal("WAIT must not have a plan")
	}
	p, e := BuildPlan("LONG", Ticker{Last: 1e-6, Bid: 0.999e-6, Ask: 1.001e-6, Volume24h: 1000000}, 1e-8, "0.000000001")
	if e != nil || p.StopLoss == 0 {
		t.Fatalf("tiny asset %v %v", p, e)
	}
}
