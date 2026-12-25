package analysisv3

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"api-trade/models"
)

// Bybit owns the shared request limiter and metadata cache for all v3 callers.
type Bybit struct {
	client        *http.Client
	baseURL       string
	interval      time.Duration
	mu            sync.Mutex
	nextRequest   time.Time
	metadataMu    sync.Mutex
	metadata      map[string]Instrument
	metadataUntil time.Time
	refresh       chan struct{}
}

func NewBybit() *Bybit {
	return &Bybit{client: &http.Client{Timeout: 12 * time.Second}, baseURL: "https://api.bybit.com", interval: 100 * time.Millisecond}
}

type envelope struct {
	Code    int             `json:"retCode"`
	Message string          `json:"retMsg"`
	Time    int64           `json:"time"`
	Result  json.RawMessage `json:"result"`
}

func pause(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(duration)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (b *Bybit) throttle(ctx context.Context) error {
	// Waiters do not reserve future slots, so canceled scans cannot leave a backlog.
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		b.mu.Lock()
		now := time.Now()
		if !now.Before(b.nextRequest) {
			b.nextRequest = now.Add(b.interval)
			b.mu.Unlock()
			return nil
		}
		wait := time.Until(b.nextRequest)
		b.mu.Unlock()
		if err := pause(ctx, wait); err != nil {
			return err
		}
	}
}

func (b *Bybit) get(ctx context.Context, path string, q url.Values, target any) (int64, error) {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			if err := pause(ctx, time.Duration(attempt)*300*time.Millisecond); err != nil {
				return 0, err
			}
		}
		if err := b.throttle(ctx); err != nil {
			return 0, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.baseURL+path+"?"+q.Encode(), nil)
		if err != nil {
			return 0, err
		}
		resp, err := b.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			last = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
		resp.Body.Close()
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			last = fmt.Errorf("Bybit HTTP %d", resp.StatusCode)
			if resp.StatusCode == 429 {
				delay := time.Second
				if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
					delay = time.Duration(seconds) * time.Second
				}
				if err := pause(ctx, delay); err != nil {
					return 0, err
				}
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return 0, failure("MARKET_ERROR", fmt.Sprintf("Bybit HTTP %d", resp.StatusCode), 502)
		}
		if readErr != nil {
			last = readErr
			continue
		}
		if len(body) > 8*1024*1024 {
			return 0, failure("MARKET_ERROR", "Bybit response too large", 502)
		}
		var env envelope
		if err := json.Unmarshal(body, &env); err != nil {
			return 0, failure("MARKET_PARSE_ERROR", "invalid Bybit response", 502)
		}
		if env.Code == 10006 {
			last = errors.New("Bybit rate limit")
			if err := pause(ctx, time.Second); err != nil {
				return 0, err
			}
			continue
		}
		if env.Code != 0 {
			return 0, failure("MARKET_ERROR", fmt.Sprintf("Bybit code %d", env.Code), 502)
		}
		if len(env.Result) == 0 || string(env.Result) == "null" {
			return 0, failure("MARKET_PARSE_ERROR", "missing Bybit result", 502)
		}
		if err := json.Unmarshal(env.Result, target); err != nil {
			return 0, failure("MARKET_PARSE_ERROR", "invalid Bybit result", 502)
		}
		return env.Time, nil
	}
	return 0, failure("MARKET_UNAVAILABLE", fmt.Sprintf("Bybit unavailable: %v", last), 502)
}

func normalizeSymbol(raw string) (string, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.NewReplacer("/", "", "-", "").Replace(s)
	if s == "" || len(s) > 40 {
		return "", failure("INVALID_SYMBOL", "invalid symbol", 400)
	}
	for _, c := range s {
		if !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') {
			return "", failure("INVALID_SYMBOL", "invalid symbol", 400)
		}
	}
	if strings.HasSuffix(s, "IDR") || strings.HasSuffix(s, "USDC") {
		return "", failure("INVALID_SYMBOL", "v3 only supports USDT perpetual contracts", 400)
	}
	if !strings.HasSuffix(s, "USDT") {
		s += "USDT"
	}
	return s, nil
}

func number(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("invalid numeric field")
	}
	return v, nil
}

func (b *Bybit) instruments(ctx context.Context) (map[string]Instrument, error) {
	for {
		b.metadataMu.Lock()
		if b.metadata != nil && time.Now().Before(b.metadataUntil) {
			result := b.metadata
			b.metadataMu.Unlock()
			return result, nil
		}
		if pending := b.refresh; pending != nil {
			b.metadataMu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-pending:
				continue
			}
		}
		pending := make(chan struct{})
		b.refresh = pending
		b.metadataMu.Unlock()
		result, err := b.loadInstruments(ctx)
		b.metadataMu.Lock()
		if err == nil {
			b.metadata = result
			b.metadataUntil = time.Now().Add(10 * time.Minute)
		}
		b.refresh = nil
		close(pending)
		b.metadataMu.Unlock()
		return result, err
	}
}

func (b *Bybit) loadInstruments(ctx context.Context) (map[string]Instrument, error) {
	out := map[string]Instrument{}
	cursor := ""
	seen := map[string]bool{}
	for {
		var response struct {
			Cursor string `json:"nextPageCursor"`
			List   []struct {
				Symbol string `json:"symbol"`
				Type   string `json:"contractType"`
				Status string `json:"status"`
				Quote  string `json:"quoteCoin"`
				Settle string `json:"settleCoin"`
				Price  struct {
					Tick string `json:"tickSize"`
				} `json:"priceFilter"`
			} `json:"list"`
		}
		_, err := b.get(ctx, "/v5/market/instruments-info", url.Values{"category": {"linear"}, "limit": {"1000"}, "cursor": {cursor}}, &response)
		if err != nil {
			return nil, err
		}
		for _, row := range response.List {
			if row.Type != "LinearPerpetual" || row.Status != "Trading" || row.Quote != "USDT" || row.Settle != "USDT" {
				continue
			}
			tick, err := number(row.Price.Tick)
			if err != nil || tick <= 0 {
				return nil, failure("MARKET_PARSE_ERROR", "invalid instrument tick size", 502)
			}
			out[row.Symbol] = Instrument{"bybit", "linear_perpetual", row.Symbol, row.Quote, row.Settle, row.Price.Tick}
		}
		if response.Cursor == "" {
			break
		}
		if seen[response.Cursor] {
			return nil, failure("MARKET_PARSE_ERROR", "repeated instrument cursor", 502)
		}
		seen[response.Cursor] = true
		cursor = response.Cursor
	}
	if len(out) == 0 {
		return nil, failure("MARKET_UNAVAILABLE", "no eligible Bybit instruments", 502)
	}
	return out, nil
}

func (b *Bybit) Instrument(ctx context.Context, raw string) (Instrument, error) {
	symbol, err := normalizeSymbol(raw)
	if err != nil {
		return Instrument{}, err
	}
	all, err := b.instruments(ctx)
	if err != nil {
		return Instrument{}, err
	}
	inst, ok := all[symbol]
	if !ok {
		return Instrument{}, failure("UNSUPPORTED_CONTRACT", "active USDT perpetual contract not found", 400)
	}
	return inst, nil
}

type tickerRow struct {
	Symbol      string `json:"symbol"`
	Last        string `json:"lastPrice"`
	Bid         string `json:"bid1Price"`
	Ask         string `json:"ask1Price"`
	Volume      string `json:"turnover24h"`
	Mark        string `json:"markPrice"`
	Index       string `json:"indexPrice"`
	Funding     string `json:"fundingRate"`
	NextFunding string `json:"nextFundingTime"`
}

func (b *Bybit) Ticker(ctx context.Context, symbol string) (Ticker, error) {
	var response struct {
		List []tickerRow `json:"list"`
	}
	serverTime, err := b.get(ctx, "/v5/market/tickers", url.Values{"category": {"linear"}, "symbol": {symbol}}, &response)
	if err != nil {
		return Ticker{}, err
	}
	if len(response.List) != 1 || response.List[0].Symbol != symbol || serverTime <= 0 {
		return Ticker{}, failure("MARKET_PARSE_ERROR", "missing or mismatched ticker", 502)
	}
	r := response.List[0]
	t := Ticker{Symbol: symbol, AsOf: time.UnixMilli(serverTime).UTC(), Missing: []string{}, Invalid: []string{}}
	for name, field := range map[string]struct {
		raw string
		dst *float64
	}{
		"last": {r.Last, &t.Last}, "bid": {r.Bid, &t.Bid}, "ask": {r.Ask, &t.Ask}, "volume": {r.Volume, &t.Volume24h},
	} {
		if field.raw == "" {
			t.Missing = append(t.Missing, name)
			continue
		}
		v, e := number(field.raw)
		if e != nil || v < 0 {
			t.Invalid = append(t.Invalid, name)
			continue
		}
		*field.dst = v
	}
	for name, field := range map[string]struct {
		raw string
		dst **float64
	}{
		"mark": {r.Mark, &t.Mark}, "index": {r.Index, &t.Index}, "funding": {r.Funding, &t.Funding},
	} {
		if field.raw == "" {
			t.Missing = append(t.Missing, name)
			continue
		}
		v, e := number(field.raw)
		if e != nil || (name != "funding" && v <= 0) {
			t.Invalid = append(t.Invalid, name)
			continue
		}
		*field.dst = &v
	}
	if r.NextFunding == "" {
		t.Missing = append(t.Missing, "next_funding")
	} else {
		v, e := strconv.ParseInt(r.NextFunding, 10, 64)
		if e != nil || v <= 0 {
			t.Invalid = append(t.Invalid, "next_funding")
		} else {
			t.NextFunding = &v
		}
	}
	sort.Strings(t.Missing)
	sort.Strings(t.Invalid)
	return t, nil
}

func (b *Bybit) Candles(ctx context.Context, symbol, tf string, asOf time.Time) ([]models.KlineData, error) {
	d, ok := Duration(tf)
	if !ok {
		return nil, failure("INVALID_TIMEFRAME", "unsupported timeframe", 400)
	}
	interval := map[string]string{"15m": "15", "1h": "60", "4h": "240", "1d": "D"}[tf]
	var response struct {
		Symbol string     `json:"symbol"`
		List   [][]string `json:"list"`
	}
	_, err := b.get(ctx, "/v5/market/kline", url.Values{"category": {"linear"}, "symbol": {symbol}, "interval": {interval}, "limit": {"201"}, "end": {strconv.FormatInt(asOf.UnixMilli()-1, 10)}}, &response)
	if err != nil {
		return nil, err
	}
	if response.Symbol != symbol {
		return nil, failure("MARKET_PARSE_ERROR", "mismatched candle symbol", 502)
	}
	out := make([]models.KlineData, 0, len(response.List))
	for _, row := range response.List {
		if len(row) < 6 {
			return nil, failure("MARKET_PARSE_ERROR", "incomplete candle", 502)
		}
		start, err := strconv.ParseInt(row[0], 10, 64)
		if err != nil || start <= 0 {
			return nil, failure("MARKET_PARSE_ERROR", "invalid candle time", 502)
		}
		values := make([]float64, 5)
		for i := range values {
			values[i], err = number(row[i+1])
			if err != nil {
				return nil, failure("MARKET_PARSE_ERROR", "invalid candle number", 502)
			}
		}
		out = append(out, models.KlineData{OpenTime: start, CloseTime: start + d.Milliseconds(), Open: values[0], High: values[1], Low: values[2], Close: values[3], Volume: values[4]})
	}
	return out, nil
}

func (b *Bybit) Universe(ctx context.Context, limit int) ([]string, error) {
	instruments, err := b.instruments(ctx)
	if err != nil {
		return nil, err
	}
	var response struct {
		List []tickerRow `json:"list"`
	}
	_, err = b.get(ctx, "/v5/market/tickers", url.Values{"category": {"linear"}}, &response)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		symbol string
		volume float64
	}
	rows := []candidate{}
	seen := map[string]bool{}
	for _, r := range response.List {
		if _, ok := instruments[r.Symbol]; !ok || seen[r.Symbol] {
			continue
		}
		v, err := number(r.Volume)
		if err != nil || v <= 0 {
			continue
		}
		seen[r.Symbol] = true
		rows = append(rows, candidate{r.Symbol, v})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].volume == rows[j].volume {
			return rows[i].symbol < rows[j].symbol
		}
		return rows[i].volume > rows[j].volume
	})
	if limit > len(rows) {
		limit = len(rows)
	}
	if limit < 0 {
		limit = 0
	}
	out := make([]string, limit)
	for i := range out {
		out[i] = rows[i].symbol
	}
	return out, nil
}
