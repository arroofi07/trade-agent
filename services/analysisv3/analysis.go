package analysisv3

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type cachedScan struct {
	payload []byte
	until   time.Time
}

type Service struct {
	market    Market
	validator Validator
	store     Store
	now       func() time.Time
	slots     chan struct{}
	cacheMu   sync.Mutex
	cache     map[string]cachedScan
}

func New(market Market, validator Validator, store Store) *Service {
	return &Service{market: market, validator: validator, store: store, now: time.Now, slots: make(chan struct{}, 4), cache: map[string]cachedScan{}}
}

func strength(score int) int { return min(100, int(math.Abs(float64(score-50))*2)) }
func grade(value int) string {
	switch {
	case value >= 85:
		return "A+"
	case value >= 75:
		return "A"
	case value >= 65:
		return "B+"
	case value >= 55:
		return "B"
	case value >= 40:
		return "C"
	default:
		return "D"
	}
}

func (s *Service) Analyze(ctx context.Context, symbol, tf string) (*Analysis, error) {
	return s.analyzeAt(ctx, symbol, tf, s.now().UTC())
}

func (s *Service) analyzeAt(parent context.Context, symbol, tf string, asOf time.Time) (*Analysis, error) {
	if _, ok := Duration(tf); !ok {
		return nil, failure("INVALID_TIMEFRAME", "supported: 15m, 1h, 4h, 1d", 400)
	}
	ctx, cancel := context.WithTimeout(parent, 70*time.Second)
	defer cancel()
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	inst, err := s.market.Instrument(ctx, symbol)
	if err != nil {
		return nil, err
	}
	ticker, err := s.market.Ticker(ctx, inst.Symbol)
	if err != nil {
		return nil, err
	}
	a := &Analysis{ID: uuid.NewString(), Instrument: inst, Timeframe: tf, AsOf: asOf, StrategyVersion: StrategyVersion, PromptVersion: PromptVersion, CalibrationStatus: "uncalibrated", Ticker: ticker, Frames: map[string]Frame{}, Supporting: []string{}, Opposing: []string{}, Reasons: []string{}, AI: Validation{Status: "not_requested"}, Signal: "WAIT", Persistence: "not_attempted", DailyBias: "NEUTRAL"}
	if ticker.Symbol != inst.Symbol {
		return nil, failure("MARKET_PARSE_ERROR", "ticker symbol mismatch", 502)
	}
	age := s.now().Sub(ticker.AsOf)
	if age > 30*time.Second || age < -5*time.Second {
		a.wait("stale_ticker")
		return s.complete(ctx, a)
	}
	// Ancillary fields may be unavailable; execution reference fields may not.
	for _, field := range append(append([]string{}, ticker.Missing...), ticker.Invalid...) {
		if field == "last" || field == "bid" || field == "ask" || field == "volume" {
			a.wait("invalid_ticker_" + field)
			return s.complete(ctx, a)
		}
	}
	type computed struct {
		frame Frame
		err   error
	}
	results := make(chan computed, len(timeframes))
	for _, frameTF := range timeframes {
		go func(frameTF string) {
			frame := Frame{Timeframe: frameTF, Signal: "WAIT", Quality: Quality{Status: "missing", Reasons: []string{}}}
			rows, fetchErr := s.market.Candles(ctx, inst.Symbol, frameTF, asOf)
			if fetchErr != nil {
				frame.Quality.Reasons = append(frame.Quality.Reasons, "candle_source_unavailable")
				results <- computed{frame, fetchErr}
				return
			}
			closed, quality := ClosedCandles(rows, frameTF, asOf)
			frame.Quality = quality
			if quality.Status != "valid" {
				results <- computed{frame, nil}
				return
			}
			ind, calcErr := NewIndicatorService().Calculate(closed)
			if calcErr == nil {
				_, calcErr = json.Marshal(ind) // rejects non-finite results from numeric overflow
			}
			if calcErr != nil {
				frame.Quality.Status = "invalid"
				frame.Quality.Reasons = append(frame.Quality.Reasons, "indicator_error")
				results <- computed{frame, nil}
				return
			}
			pat := NewPatternService().Analyze(closed)
			if _, err := json.Marshal(pat); err != nil {
				frame.Quality.Status = "invalid"
				frame.Quality.Reasons = append(frame.Quality.Reasons, "pattern_error")
				results <- computed{frame, nil}
				return
			}
			price := closed[len(closed)-1].Close
			if frameTF == tf && ticker.Last > 0 {
				price = ticker.Last
			}
			quant := NewQuantService().Score(ind, pat, price)
			frame.Indicators = &IndicatorValues{IndicatorResult: ind, Funding: ticker.Funding}
			frame.Patterns = pat
			frame.Signal = quant.Signal
			frame.DirectionScore = quant.Total
			frame.Strength = strength(quant.Total)
			results <- computed{frame, nil}
		}(frameTF)
	}
	var primaryErr error
	for range timeframes {
		r := <-results
		a.Frames[r.frame.Timeframe] = r.frame
		if r.frame.Timeframe == tf {
			primaryErr = r.err
		}
	}
	if primaryErr != nil {
		return nil, primaryErr
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	primary := a.Frames[tf]
	a.DirectionScore = primary.DirectionScore
	a.Strength = primary.Strength
	a.Grade = grade(a.Strength)
	if primary.Quality.Status != "valid" {
		a.wait("invalid_timeframe_data:" + tf)
		return s.complete(ctx, a)
	}
	s.applyDecision(a)
	return s.complete(ctx, a)
}

// applyDecision is deterministic up to the validator boundary.
func (s *Service) applyDecision(a *Analysis) {
	a.Supporting = []string{}
	a.Opposing = []string{}
	a.DailyBias = "NEUTRAL"
	primary := a.Frames[a.Timeframe]
	candidate := primary.Signal
	daily := a.Frames["1d"].Signal
	if daily == "LONG" {
		a.DailyBias = "BULLISH"
	} else if daily == "SHORT" {
		a.DailyBias = "BEARISH"
	}
	if candidate == "WAIT" {
		a.wait("quant_neutral")
		return
	}
	for _, tf := range []string{"15m", "1h", "4h"} {
		sig := a.Frames[tf].Signal
		if sig == candidate {
			a.Supporting = append(a.Supporting, tf)
		} else if sig != "WAIT" {
			a.Opposing = append(a.Opposing, tf)
		}
	}
	// V2 keeps the primary quant direction. Other timeframe votes are recorded
	// for diagnostics; WAIT or opposing votes do not by themselves force WAIT.
	plan, err := BuildPlan(candidate, a.Ticker, primary.Indicators.ATR, a.Instrument.TickSize)
	if err != nil {
		a.wait("risk_gate:" + err.Error())
		return
	}
	a.Signal = candidate
	a.Plan = plan
}

func (s *Service) finish(ctx context.Context, a *Analysis) *Analysis {
	if a.Signal != "WAIT" {
		a.AI = Validation{Status: "ai_unavailable"}
		if s.validator != nil {
			a.AI = s.validator.Validate(ctx, a)
		}
		if a.AI.Status == "validated" {
			switch a.AI.Verdict {
			case "approve":
			case "reject", "insufficient_data":
				a.wait("ai_" + a.AI.Verdict)
			default:
				a.AI = Validation{Status: "ai_unavailable"}
			}
		} else {
			a.AI = Validation{Status: "ai_unavailable"}
		}
		if a.AI.Status == "ai_unavailable" {
			a.Reasons = append(a.Reasons, "ai_unavailable")
		}
	}
	if a.Signal != "WAIT" {
		ticker, err := s.market.Ticker(ctx, a.Instrument.Symbol)
		if err != nil || ticker.Symbol != a.Instrument.Symbol {
			a.wait("stale_ticker")
		} else {
			a.Ticker = ticker
			age := s.now().Sub(a.Ticker.AsOf)
			if a.Ticker.AsOf.IsZero() || age > 30*time.Second || age < -5*time.Second {
				a.wait("stale_ticker")
			} else {
				for _, field := range append(append([]string{}, ticker.Missing...), ticker.Invalid...) {
					if field == "last" || field == "bid" || field == "ask" || field == "volume" {
						a.wait("invalid_ticker_" + field)
						break
					}
				}
			}
		}
		if a.Signal != "WAIT" && !s.now().Before(a.AsOf.Truncate(15*time.Minute).Add(15*time.Minute)) {
			a.wait("snapshot_expired")
		}
	}
	a.AnalyzedAt = s.now().UTC()
	if s.store == nil {
		a.Persistence = "disabled"
		return a
	}
	storeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	a.Persistence = "saved"
	if err := s.store.Save(storeCtx, a); err != nil {
		a.Persistence = "failed"
		slog.Error("v3_snapshot_failed", "analysis_id", a.ID, "symbol", a.Instrument.Symbol, "error", err)
	}
	return a
}

func (s *Service) Scan(ctx context.Context, options ScanOptions) (*Scan, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	key := options.key()
	s.cacheMu.Lock()
	entry, hit := s.cache[key]
	if hit && s.now().Before(entry.until) {
		var cached Scan
		err := json.Unmarshal(entry.payload, &cached)
		s.cacheMu.Unlock()
		if err == nil {
			cached.CacheHit = true
			return &cached, nil
		}
	} else {
		delete(s.cache, key)
		s.cacheMu.Unlock()
	}
	ctx, cancel := context.WithTimeout(ctx, 300*time.Second)
	defer cancel()
	symbols, err := s.market.Universe(ctx, options.UniverseLimit, options.Universe)
	if err != nil {
		return nil, err
	}
	asOf := s.now().UTC()
	out := &Scan{Options: options, AsOf: asOf, UniverseSize: len(symbols), Candidates: []*Analysis{}, Skipped: []Skipped{}, WaitSummary: map[string]int{}, NearMisses: []NearMiss{}}
	type result struct {
		symbol string
		a      *Analysis
		err    error
	}
	jobs := make(chan string, len(symbols))
	results := make(chan result, len(symbols))
	for _, symbol := range symbols {
		jobs <- symbol
	}
	close(jobs)
	for i := 0; i < min(4, len(symbols)); i++ {
		go func() {
			for symbol := range jobs {
				if ctx.Err() != nil {
					results <- result{symbol: symbol, err: ctx.Err()}
					continue
				}
				a, e := s.analyzeAt(ctx, symbol, options.Timeframe, asOf)
				results <- result{symbol, a, e}
			}
		}()
	}
	for range symbols {
		r := <-results
		if r.err != nil {
			reason := "analysis_error"
			var typed *Error
			if errors.As(r.err, &typed) {
				reason = typed.Code
			}
			if errors.Is(r.err, context.DeadlineExceeded) || errors.Is(r.err, context.Canceled) {
				reason = "deadline_exceeded"
			}
			out.Skipped = append(out.Skipped, Skipped{r.symbol, reason})
			out.Partial = true
			continue
		}
		out.Scanned++
		if r.a.Strength < options.MinStrength || (r.a.Signal == "WAIT" && !(options.ForExecution && softAIWait(r.a))) {
			reason := "wait"
			if r.a.Signal != "WAIT" && r.a.Strength < options.MinStrength {
				reason = "below_min_strength"
			} else if len(r.a.Reasons) > 0 {
				reason = r.a.Reasons[len(r.a.Reasons)-1]
			}
			out.WaitSummary[reason]++
			primary := r.a.Frames[options.Timeframe].Signal
			if (primary == "LONG" || primary == "SHORT") && len(out.NearMisses) < 10 {
				out.NearMisses = append(out.NearMisses, NearMiss{Symbol: r.a.Instrument.Symbol, Primary: primary, Strength: r.a.Strength, Reasons: append([]string{}, r.a.Reasons...)})
			}
			continue
		}
		signal := r.a.Signal
		if signal == "WAIT" {
			signal = r.a.Frames[options.Timeframe].Signal
		}
		if options.SignalMode != "all" && strings.ToUpper(options.SignalMode) != signal {
			continue
		}
		out.Candidates = append(out.Candidates, r.a)
	}
	sort.Slice(out.Candidates, func(i, j int) bool {
		a, b := out.Candidates[i], out.Candidates[j]
		if options.SortBy == "volume" && a.Ticker.Volume24h != b.Ticker.Volume24h {
			return a.Ticker.Volume24h > b.Ticker.Volume24h
		}
		if a.Strength != b.Strength {
			return a.Strength > b.Strength
		}
		if a.Ticker.Volume24h != b.Ticker.Volume24h {
			return a.Ticker.Volume24h > b.Ticker.Volume24h
		}
		return a.Instrument.Symbol < b.Instrument.Symbol
	})
	sort.Slice(out.Skipped, func(i, j int) bool { return out.Skipped[i].Symbol < out.Skipped[j].Symbol })
	sort.Slice(out.NearMisses, func(i, j int) bool { return out.NearMisses[i].Symbol < out.NearMisses[j].Symbol })
	out.TradableCount = len(out.Candidates)
	if len(out.Candidates) > options.Top {
		out.Candidates = out.Candidates[:options.Top]
	}
	out.CompletedAt = s.now().UTC()
	// Never cache partial scans or signals whose analysis candle has expired.
	expires := out.CompletedAt.Add(20 * time.Second)
	boundary := asOf.Truncate(15 * time.Minute).Add(15 * time.Minute)
	if boundary.Before(expires) {
		expires = boundary
	}
	for _, candidate := range out.Candidates {
		quoteExpiry := candidate.Ticker.AsOf.Add(30 * time.Second)
		if quoteExpiry.Before(expires) {
			expires = quoteExpiry
		}
	}
	if !out.Partial && expires.After(out.CompletedAt) {
		if payload, e := json.Marshal(out); e == nil {
			s.cacheMu.Lock()
			for k, v := range s.cache {
				if !s.now().Before(v.until) {
					delete(s.cache, k)
				}
			}
			if len(s.cache) >= 128 {
				for k := range s.cache {
					delete(s.cache, k)
					break
				}
			}
			s.cache[key] = cachedScan{payload, expires}
			s.cacheMu.Unlock()
		}
	}
	return out, nil
}

func (s *Service) complete(ctx context.Context, a *Analysis) (*Analysis, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result := s.finish(ctx, a)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func cloneAnalysis(a *Analysis) *Analysis {
	if a == nil {
		return nil
	}
	cp := *a
	if a.Plan != nil {
		plan := *a.Plan
		cp.Plan = &plan
	}
	if a.Reasons != nil {
		cp.Reasons = append([]string{}, a.Reasons...)
	}
	if a.Supporting != nil {
		cp.Supporting = append([]string{}, a.Supporting...)
	}
	if a.Opposing != nil {
		cp.Opposing = append([]string{}, a.Opposing...)
	}
	return &cp
}

func executableSignal(a *Analysis) bool {
	return a != nil && (a.Signal == "LONG" || a.Signal == "SHORT") && a.Plan != nil
}

func approved(a *Analysis) bool {
	return executableSignal(a) && a.AI.Status == "validated" && a.AI.Verdict == "approve"
}

func aiRejected(a *Analysis) bool {
	return a != nil && a.AI.Status == "validated" && a.AI.Verdict == "reject"
}

func softAIWait(a *Analysis) bool {
	if a == nil || a.Signal != "WAIT" || aiRejected(a) {
		return false
	}
	primary := a.Frames[a.Timeframe]
	if primary.Signal != "LONG" && primary.Signal != "SHORT" {
		return false
	}
	if a.AI.Status == "ai_unavailable" || a.AI.Verdict == "insufficient_data" {
		return true
	}
	return containsReason(a.Reasons, "ai_insufficient_data") || containsReason(a.Reasons, "ai_unavailable")
}

func (s *Service) restoreExecutionPlan(a *Analysis) bool {
	if a == nil || aiRejected(a) {
		return false
	}
	if executableSignal(a) {
		return true
	}
	if !softAIWait(a) {
		return false
	}
	primary := a.Frames[a.Timeframe]
	if primary.Indicators == nil {
		return false
	}
	plan, err := BuildPlan(primary.Signal, a.Ticker, primary.Indicators.ATR, a.Instrument.TickSize)
	if err != nil {
		return false
	}
	a.Signal = primary.Signal
	a.Plan = plan
	return true
}

// PrepareExecution retries AI for a directional candidate, restores a trade plan
// after a soft AI wait, and refreshes the live quote before execution.
func (s *Service) PrepareExecution(ctx context.Context, a *Analysis) *Analysis {
	out := cloneAnalysis(a)
	if aiRejected(out) {
		return out
	}
	if s.validator != nil && !approved(out) && (executableSignal(out) || softAIWait(out)) {
		out.AI = s.validator.Validate(ctx, out)
		if out.AI.Status == "validated" {
			switch out.AI.Verdict {
			case "approve", "insufficient_data":
			case "reject":
				out.wait("ai_reject")
				return out
			default:
				out.AI = Validation{Status: "ai_unavailable"}
			}
		} else {
			out.AI = Validation{Status: "ai_unavailable"}
		}
		if out.AI.Status == "ai_unavailable" && !containsReason(out.Reasons, "ai_unavailable") {
			out.Reasons = append(out.Reasons, "ai_unavailable")
		}
	}
	if !s.restoreExecutionPlan(out) {
		return out
	}
	ticker, err := s.market.Ticker(ctx, out.Instrument.Symbol)
	if err != nil || ticker.Symbol != out.Instrument.Symbol {
		out.wait("stale_ticker")
		return out
	}
	out.Ticker = ticker
	age := s.now().Sub(out.Ticker.AsOf)
	if out.Ticker.AsOf.IsZero() || age > 30*time.Second || age < -5*time.Second {
		out.wait("stale_ticker")
		return out
	}
	for _, field := range append(append([]string{}, ticker.Missing...), ticker.Invalid...) {
		if field == "last" || field == "bid" || field == "ask" || field == "volume" {
			out.wait("invalid_ticker_" + field)
			return out
		}
	}
	if !s.now().Before(out.AsOf.Truncate(15 * time.Minute).Add(15 * time.Minute)) {
		out.wait("snapshot_expired")
	}
	return out
}

func containsReason(reasons []string, want string) bool {
	for _, reason := range reasons {
		if reason == want {
			return true
		}
	}
	return false
}
