package analysisv3

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"api-trade/models"
)

type fakeMarket struct {
	mu        sync.Mutex
	calls     map[string]int
	missingTF string
	invalidTF string
	down      bool
	symbols   []string
	blocked   string
	volume    float64
}

func (m *fakeMarket) Instrument(ctx context.Context, s string) (Instrument, error) {
	if err := ctx.Err(); err != nil {
		return Instrument{}, err
	}
	symbol, e := normalizeSymbol(s)
	if e != nil {
		return Instrument{}, e
	}
	return Instrument{"bitget", "linear_perpetual", symbol, "USDT", "USDT", "0.01"}, nil
}
func (m *fakeMarket) Ticker(ctx context.Context, s string) (Ticker, error) {
	if s == m.blocked {
		<-ctx.Done()
		return Ticker{}, ctx.Err()
	}
	price := 117.8702
	if m.down {
		price = 182.1298
	}
	vol := m.volume
	if vol == 0 {
		vol = 1000000
	}
	return Ticker{Symbol: s, Last: price, Bid: price - 0.01, Ask: price + 0.01, Volume24h: vol, AsOf: fixtureTime}, nil
}
func (m *fakeMarket) Candles(ctx context.Context, s, tf string, at time.Time) ([]models.KlineData, error) {
	m.mu.Lock()
	if m.calls == nil {
		m.calls = map[string]int{}
	}
	m.calls[tf]++
	m.mu.Unlock()
	if tf == m.missingTF {
		return nil, errors.New("fixture upstream error")
	}
	rows := fixtureCandles(tf, at)
	if m.down {
		for i := range rows {
			p := 200 - float64(i)*0.05 - float64(i*i)*0.0002
			rows[i].Open = p + 0.1
			rows[i].Close = p
			rows[i].High = p + 0.5
			rows[i].Low = p - 0.5
		}
	}
	if tf == m.invalidTF {
		rows = rows[:len(rows)-1]
	}
	return rows, nil
}
func (m *fakeMarket) Universe(ctx context.Context, limit int, _ string) ([]string, error) {
	if m.symbols == nil {
		return []string{"BTCUSDT"}, nil
	}
	return m.symbols[:min(limit, len(m.symbols))], nil
}

type fakeValidator struct {
	calls       atomic.Int32
	verdict     string
	unavailable bool
}

func (v *fakeValidator) Validate(ctx context.Context, a *Analysis) Validation {
	v.calls.Add(1)
	if v.unavailable {
		return Validation{Status: "ai_unavailable"}
	}
	return Validation{Status: "validated", Verdict: v.verdict, Provider: "fixture", Reason: "fixture validation"}
}

type fakeStore struct {
	calls atomic.Int32
	fail  bool
}

func (s *fakeStore) Save(ctx context.Context, a *Analysis) error {
	s.calls.Add(1)
	if s.fail {
		return errors.New("fixture storage failure")
	}
	return ctx.Err()
}
func fixtureService(m *fakeMarket, v Validator, store Store) *Service {
	s := New(m, v, store)
	s.now = func() time.Time { return fixtureTime }
	return s
}

func TestPipelineAllPrimaryTimeframesAndDirections(t *testing.T) {
	for _, down := range []bool{false, true} {
		for _, tf := range timeframes {
			t.Run(tf+map[bool]string{true: "short", false: "long"}[down], func(t *testing.T) {
				m := &fakeMarket{down: down}
				v := &fakeValidator{verdict: "approve"}
				store := &fakeStore{}
				s := fixtureService(m, v, store)
				a, e := s.Analyze(context.Background(), "BTC", tf)
				if e != nil {
					t.Fatal(e)
				}
				want := "LONG"
				if down {
					want = "SHORT"
				}
				if a.Signal != want || a.Plan == nil {
					t.Fatalf("want %s: signal=%s reasons=%v frames=%+v", want, a.Signal, a.Reasons, a.Frames)
				}
				if a.CalibrationStatus != "uncalibrated" || a.Persistence != "saved" || a.Plan.Signal != a.Signal {
					t.Fatalf("%+v", a)
				}
				for _, frameTF := range timeframes {
					if m.calls[frameTF] != 1 {
						t.Fatalf("missing timeframe %s: %v", frameTF, m.calls)
					}
				}
				if v.calls.Load() != 1 || store.calls.Load() != 1 {
					t.Fatal("unexpected calls")
				}
			})
		}
	}
}

func TestAIAndRiskGates(t *testing.T) {
	for _, tt := range []struct {
		name, verdict, want string
		unavailable         bool
	}{{"approve", "approve", "LONG", false}, {"reject", "reject", "WAIT", false}, {"insufficient", "insufficient_data", "WAIT", false}, {"outage", "", "LONG", true}, {"malformed", "reverse", "LONG", false}} {
		t.Run(tt.name, func(t *testing.T) {
			v := &fakeValidator{verdict: tt.verdict, unavailable: tt.unavailable}
			s := fixtureService(&fakeMarket{}, v, nil)
			a, e := s.Analyze(context.Background(), "BTC", "1h")
			if e != nil {
				t.Fatal(e)
			}
			if a.Signal != tt.want {
				t.Fatalf("%+v", a)
			}
			if (a.Plan == nil) != (a.Signal == "WAIT") {
				t.Fatal("plan and direction differ")
			}
			if a.Strength != strength(a.DirectionScore) {
				t.Fatal("AI changed strength")
			}
		})
	}
	for _, m := range []*fakeMarket{{missingTF: "4h"}, {invalidTF: "1d"}} {
		v := &fakeValidator{verdict: "approve"}
		s := fixtureService(m, v, nil)
		a, e := s.Analyze(context.Background(), "BTC", "1h")
		if e != nil {
			t.Fatal(e)
		}
		if a.Signal != "LONG" || a.Plan == nil || v.calls.Load() != 1 {
			t.Fatalf("v2 keeps primary long when another timeframe is incomplete: %+v", a)
		}
	}
	{
		v := &fakeValidator{verdict: "approve"}
		s := fixtureService(&fakeMarket{volume: 1}, v, nil)
		a, e := s.Analyze(context.Background(), "BTC", "1h")
		if e != nil {
			t.Fatal(e)
		}
		if a.Signal != "WAIT" || a.Plan != nil || v.calls.Load() != 0 {
			t.Fatalf("gate bypass: %+v", a)
		}
	}
	s := fixtureService(&fakeMarket{missingTF: "1h"}, nil, nil)
	if _, e := s.Analyze(context.Background(), "BTC", "1h"); e == nil {
		t.Fatal("primary source failure must return error")
	}
	s = fixtureService(&fakeMarket{}, nil, &fakeStore{fail: true})
	a, e := s.Analyze(context.Background(), "BTC", "1h")
	if e != nil || a.Persistence != "failed" || a.Signal != "LONG" {
		t.Fatalf("persistence failure handling: %+v %v", a, e)
	}
}

func TestMTFOppositeVotesAndDailyConflict(t *testing.T) {
	s := fixtureService(&fakeMarket{}, nil, nil)
	for _, tf := range timeframes {
		a, e := s.Analyze(context.Background(), "BTC", tf)
		if e != nil {
			t.Fatal(e)
		}
		daily := a.Frames["1d"]
		daily.Signal = "SHORT"
		a.Frames["1d"] = daily
		s.applyDecision(a)
		if a.Signal == "WAIT" || a.Plan == nil || a.DailyBias != "BEARISH" {
			t.Fatal("v2 keeps the primary direction when daily bias disagrees")
		}
	}
	a, _ := s.Analyze(context.Background(), "BTC", "1h")
	a.Supporting = nil
	a.Opposing = nil
	for _, tf := range []string{"15m", "4h"} {
		f := a.Frames[tf]
		f.Signal = "SHORT"
		a.Frames[tf] = f
	}
	s.applyDecision(a)
	if a.Signal != "LONG" || a.Plan == nil || len(a.Supporting) != 1 || len(a.Opposing) != 2 {
		t.Fatalf("counted votes in wrong direction: %+v", a)
	}
	a, _ = s.Analyze(context.Background(), "BTC", "1h")
	for _, tf := range []string{"15m", "4h"} {
		f := a.Frames[tf]
		f.Signal = "WAIT"
		a.Frames[tf] = f
	}
	daily := a.Frames["1d"]
	daily.Signal = "WAIT"
	a.Frames["1d"] = daily
	s.applyDecision(a)
	if a.Signal != "LONG" || a.Plan == nil || len(a.Opposing) != 0 {
		t.Fatalf("neutral higher/lower frames blocked primary long: %+v", a)
	}
}

func TestScanParityCacheAndPartial(t *testing.T) {
	m := &fakeMarket{}
	v := &fakeValidator{verdict: "approve"}
	store := &fakeStore{}
	s := fixtureService(m, v, store)
	individual, e := s.Analyze(context.Background(), "BTC", "1h")
	if e != nil {
		t.Fatal(e)
	}
	o := ScanOptions{Timeframe: "1h", UniverseLimit: 20, Top: 5, MinStrength: 30, SignalMode: "all", SortBy: "strength", Universe: "popular"}
	scan, e := s.Scan(context.Background(), o)
	if e != nil {
		t.Fatal(e)
	}
	if len(scan.Candidates) != 1 {
		t.Fatalf("scan %+v", scan)
	}
	if scan.WaitSummary == nil || scan.NearMisses == nil {
		t.Fatal("scan omitted wait diagnostics")
	}
	a := scan.Candidates[0]
	if a.Signal != individual.Signal || a.Strength != individual.Strength || !reflect.DeepEqual(a.Plan, individual.Plan) || !reflect.DeepEqual(a.Frames, individual.Frames) {
		t.Fatal("scan differs from individual analysis")
	}
	stored := store.calls.Load()
	called := v.calls.Load()
	a.Signal = "CORRUPTED" // caller mutation must not affect cache
	cached, e := s.Scan(context.Background(), o)
	if e != nil || !cached.CacheHit || cached.Candidates[0].Signal != "LONG" || !cached.AsOf.Equal(scan.AsOf) || store.calls.Load() != stored || v.calls.Load() != called {
		t.Fatal("cache isolation or timestamp failure")
	}
	o.SortBy = "volume"
	different, e := s.Scan(context.Background(), o)
	if e != nil || different.CacheHit {
		t.Fatal("sort omitted from cache key")
	}
	m = &fakeMarket{symbols: []string{"BTCUSDT", "ETHUSDT"}, blocked: "ETHUSDT"}
	s = fixtureService(m, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	partial, e := s.Scan(ctx, o)
	if e != nil {
		t.Fatal(e)
	}
	if !partial.Partial || partial.Scanned != 1 || len(partial.Skipped) != 1 || partial.Skipped[0].Symbol != "ETHUSDT" || !strings.Contains(partial.Skipped[0].Reason, "deadline") {
		t.Fatalf("partial %+v", partial)
	}
	if len(s.cache) != 0 {
		t.Fatal("partial scan cached")
	}
}

func TestPrepareExecutionRestoresSoftAIWait(t *testing.T) {
	v := &fakeValidator{verdict: "insufficient_data"}
	s := fixtureService(&fakeMarket{}, v, nil)
	a, e := s.Analyze(context.Background(), "BTC", "1h")
	if e != nil || a.Signal != "WAIT" || a.Plan != nil {
		t.Fatalf("%+v %v", a, e)
	}
	ready := s.PrepareExecution(context.Background(), a)
	if ready.Signal != "LONG" || ready.Plan == nil || ready.AI.Verdict != "insufficient_data" {
		t.Fatalf("%+v", ready)
	}
}

func TestPrepareExecutionRetriesUnavailableAI(t *testing.T) {
	v := &fakeValidator{unavailable: true}
	s := fixtureService(&fakeMarket{}, v, nil)
	a, e := s.Analyze(context.Background(), "BTC", "1h")
	if e != nil || a.Signal != "LONG" || a.AI.Status != "ai_unavailable" {
		t.Fatalf("%+v %v", a, e)
	}
	v.unavailable = false
	v.verdict = "approve"
	ready := s.PrepareExecution(context.Background(), a)
	if ready.Signal != "LONG" || ready.AI.Status != "validated" || ready.AI.Verdict != "approve" {
		t.Fatalf("%+v", ready)
	}
	if a.AI.Status != "ai_unavailable" {
		t.Fatal("prepare mutated original analysis")
	}
}

func TestInvalidTimeframeAndCancellation(t *testing.T) {
	s := fixtureService(&fakeMarket{}, nil, nil)
	for _, tf := range []string{"5m", "2h", "garbage"} {
		if _, e := s.Analyze(context.Background(), "BTC", tf); e == nil {
			t.Fatal(tf)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := s.Analyze(ctx, "BTC", "1h"); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
