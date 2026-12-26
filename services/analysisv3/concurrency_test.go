package analysisv3

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type blockingMarket struct {
	*fakeMarket
	active  atomic.Int32
	maximum atomic.Int32
	started chan struct{}
	release chan struct{}
}

func (m *blockingMarket) Ticker(ctx context.Context, symbol string) (Ticker, error) {
	select {
	case <-m.release:
		return m.fakeMarket.Ticker(ctx, symbol)
	default:
	}
	n := m.active.Add(1)
	defer m.active.Add(-1)
	for {
		old := m.maximum.Load()
		if n <= old || m.maximum.CompareAndSwap(old, n) {
			break
		}
	}
	m.started <- struct{}{}
	select {
	case <-ctx.Done():
		return Ticker{}, ctx.Err()
	case <-m.release:
		return m.fakeMarket.Ticker(ctx, symbol)
	}
}

func TestSharedAnalysisConcurrencyBound(t *testing.T) {
	m := &blockingMarket{fakeMarket: &fakeMarket{}, started: make(chan struct{}, 8), release: make(chan struct{})}
	s := New(m, nil, nil)
	s.now = func() time.Time { return fixtureTime }
	var wg sync.WaitGroup
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := s.Analyze(ctx, "BTC", "1h"); e != nil {
				t.Error(e)
			}
		}()
	}
	for i := 0; i < 4; i++ {
		select {
		case <-m.started:
		case <-ctx.Done():
			t.Fatal("workers did not start")
		}
	}
	select {
	case <-m.started:
		t.Fatal("more than four analyses entered")
	case <-time.After(20 * time.Millisecond):
	}
	close(m.release)
	wg.Wait()
	if m.maximum.Load() > 4 {
		t.Fatal(m.maximum.Load())
	}
}

type validatorFunc func(context.Context, *Analysis) Validation

func (f validatorFunc) Validate(ctx context.Context, a *Analysis) Validation { return f(ctx, a) }

func TestQuoteExpirationAfterAI(t *testing.T) {
	clock := fixtureTime
	v := validatorFunc(func(context.Context, *Analysis) Validation {
		clock = clock.Add(31 * time.Second)
		return Validation{Status: "validated", Verdict: "approve"}
	})
	s := New(&fakeMarket{}, v, nil)
	s.now = func() time.Time { return clock }
	a, e := s.Analyze(context.Background(), "BTC", "1h")
	if e != nil {
		t.Fatal(e)
	}
	if a.Signal != "WAIT" || a.Plan != nil || !contains(a.Reasons, "stale_ticker") {
		t.Fatalf("expired quote %+v", a)
	}
}

type refreshingMarket struct {
	*fakeMarket
	now func() time.Time
}

func (m *refreshingMarket) Ticker(ctx context.Context, symbol string) (Ticker, error) {
	ticker, err := m.fakeMarket.Ticker(ctx, symbol)
	if err != nil {
		return ticker, err
	}
	ticker.AsOf = m.now()
	return ticker, nil
}

func TestQuoteRefreshAfterAIKeepsTradeCandidate(t *testing.T) {
	clock := fixtureTime
	market := &refreshingMarket{fakeMarket: &fakeMarket{}, now: func() time.Time { return clock }}
	v := validatorFunc(func(context.Context, *Analysis) Validation {
		clock = clock.Add(31 * time.Second)
		return Validation{Status: "validated", Verdict: "approve"}
	})
	s := New(market, v, nil)
	s.now = func() time.Time { return clock }
	a, e := s.Analyze(context.Background(), "BTC", "1h")
	if e != nil {
		t.Fatal(e)
	}
	if a.Signal != "LONG" || a.Plan == nil || contains(a.Reasons, "stale_ticker") {
		t.Fatalf("refreshed quote %+v", a)
	}
	if !a.Ticker.AsOf.Equal(clock) {
		t.Fatalf("ticker was not refreshed: %+v", a.Ticker)
	}
}

func TestCanceledAnalysisDoesNotReturnActiveTrade(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v := validatorFunc(func(context.Context, *Analysis) Validation { cancel(); return Validation{Status: "ai_unavailable"} })
	s := fixtureService(&fakeMarket{}, v, nil)
	if a, e := s.Analyze(ctx, "BTC", "1h"); !errors.Is(e, context.Canceled) || a != nil {
		t.Fatalf("%+v %v", a, e)
	}
}
