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

const bitgetProductType = "USDT-FUTURES"

type Bitget struct {
	client        *http.Client
	baseURL       string
	interval      time.Duration
	mu            sync.Mutex
	nextRequest   time.Time
	metadataMu    sync.Mutex
	metadata      map[string]Instrument
	listedAt      map[string]int64
	metadataUntil time.Time
	refresh       chan struct{}
}

func NewBitget() *Bitget {
	return &Bitget{client: &http.Client{Timeout: 12 * time.Second}, baseURL: "https://api.bitget.com", interval: 100 * time.Millisecond}
}

type bitgetEnvelope struct {
	Code string          `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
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

func (b *Bitget) throttle(ctx context.Context) error {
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

func (b *Bitget) get(ctx context.Context, path string, q url.Values, target any) error {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			if err := pause(ctx, time.Duration(attempt)*300*time.Millisecond); err != nil {
				return err
			}
		}
		if err := b.throttle(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.baseURL+path+"?"+q.Encode(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/json")
		resp, err := b.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
		resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			last = fmt.Errorf("Bitget HTTP %d", resp.StatusCode)
			if resp.StatusCode == http.StatusTooManyRequests {
				delay := time.Second
				if seconds, parseErr := strconv.Atoi(resp.Header.Get("Retry-After")); parseErr == nil && seconds > 0 {
					delay = time.Duration(seconds) * time.Second
				}
				if err := pause(ctx, delay); err != nil {
					return err
				}
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return failure("MARKET_ERROR", fmt.Sprintf("Bitget HTTP %d", resp.StatusCode), 502)
		}
		if readErr != nil {
			last = readErr
			continue
		}
		if len(body) > 8*1024*1024 {
			return failure("MARKET_ERROR", "Bitget response too large", 502)
		}
		var env bitgetEnvelope
		if err := json.Unmarshal(body, &env); err != nil {
			return failure("MARKET_PARSE_ERROR", "invalid Bitget response", 502)
		}
		if env.Code != "00000" {
			message := env.Msg
			if message == "" {
				message = "market request rejected"
			}
			return failure("MARKET_ERROR", fmt.Sprintf("Bitget code %s: %s", env.Code, message), 502)
		}
		if len(env.Data) == 0 || string(env.Data) == "null" {
			return failure("MARKET_PARSE_ERROR", "missing Bitget data", 502)
		}
		if err := json.Unmarshal(env.Data, target); err != nil {
			return failure("MARKET_PARSE_ERROR", "invalid Bitget data", 502)
		}
		return nil
	}
	return failure("MARKET_UNAVAILABLE", fmt.Sprintf("Bitget unavailable: %v", last), 502)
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

type bitgetContract struct {
	Symbol       string `json:"symbol"`
	Type         string `json:"symbolType"`
	Status       string `json:"symbolStatus"`
	Quote        string `json:"quoteCoin"`
	PricePlace   string `json:"pricePlace"`
	PriceEndStep string `json:"priceEndStep"`
	OpenTime     string `json:"openTime"`
	LaunchTime   string `json:"launchTime"`
}

func bitgetTickSize(row bitgetContract) (string, error) {
	places, err := strconv.Atoi(row.PricePlace)
	step, stepErr := number(row.PriceEndStep)
	if err != nil || stepErr != nil || places < 0 || places > 12 || step <= 0 {
		return "", errors.New("invalid Bitget instrument tick size")
	}
	tick := step / math.Pow10(places)
	if tick <= 0 || math.IsInf(tick, 0) || math.IsNaN(tick) {
		return "", errors.New("invalid Bitget instrument tick size")
	}
	return strconv.FormatFloat(tick, 'f', places, 64), nil
}

func (b *Bitget) instruments(ctx context.Context) (map[string]Instrument, error) {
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
		result, listed, err := b.loadInstruments(ctx)
		b.metadataMu.Lock()
		if err == nil {
			b.metadata = result
			b.listedAt = listed
			b.metadataUntil = time.Now().Add(10 * time.Minute)
		}
		b.refresh = nil
		close(pending)
		b.metadataMu.Unlock()
		return result, err
	}
}

func listingTimestamp(row bitgetContract) int64 {
	for _, raw := range []string{row.OpenTime, row.LaunchTime} {
		if raw == "" || raw == "-1" || raw == "0" {
			continue
		}
		ms, err := strconv.ParseInt(raw, 10, 64)
		if err == nil && ms > 0 {
			return ms
		}
	}
	return 0
}

func (b *Bitget) loadInstruments(ctx context.Context) (map[string]Instrument, map[string]int64, error) {
	var response []bitgetContract
	err := b.get(ctx, "/api/v2/mix/market/contracts", url.Values{"productType": {bitgetProductType}}, &response)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]Instrument{}
	listed := map[string]int64{}
	for _, row := range response {
		if row.Type != "perpetual" || row.Status != "normal" || row.Quote != "USDT" {
			continue
		}
		tick, err := bitgetTickSize(row)
		if err != nil {
			return nil, nil, failure("MARKET_PARSE_ERROR", "invalid instrument tick size", 502)
		}
		out[row.Symbol] = Instrument{"bitget", "linear_perpetual", row.Symbol, row.Quote, row.Quote, tick}
		if ts := listingTimestamp(row); ts > 0 {
			listed[row.Symbol] = ts
		}
	}
	if len(out) == 0 {
		return nil, nil, failure("MARKET_UNAVAILABLE", "no eligible Bitget instruments", 502)
	}
	return out, listed, nil
}

func (b *Bitget) Instrument(ctx context.Context, raw string) (Instrument, error) {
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
		return Instrument{}, failure("UNSUPPORTED_CONTRACT", "active Bitget USDT perpetual contract not found", 400)
	}
	return inst, nil
}

type bitgetTicker struct {
	Symbol      string `json:"symbol"`
	Last        string `json:"lastPr"`
	Bid         string `json:"bidPr"`
	Ask         string `json:"askPr"`
	Volume      string `json:"usdtVolume"`
	BaseVolume  string `json:"baseVolume"`
	Change24h   string `json:"change24h"`
	High24h     string `json:"high24h"`
	Low24h      string `json:"low24h"`
	Mark        string `json:"markPrice"`
	Index       string `json:"indexPrice"`
	Funding     string `json:"fundingRate"`
	NextFunding string `json:"nextFundingTime"`
	Timestamp   string `json:"ts"`
}

func (b *Bitget) tickerRows(ctx context.Context) ([]bitgetTicker, error) {
	var rows []bitgetTicker
	err := b.get(ctx, "/api/v2/mix/market/tickers", url.Values{"productType": {bitgetProductType}}, &rows)
	return rows, err
}

func (b *Bitget) Ticker(ctx context.Context, symbol string) (Ticker, error) {
	var rows []bitgetTicker
	err := b.get(ctx, "/api/v2/mix/market/ticker", url.Values{
		"productType": {bitgetProductType},
		"symbol":      {symbol},
	}, &rows)
	if err != nil {
		return Ticker{}, err
	}
	if len(rows) != 1 || rows[0].Symbol != symbol {
		return Ticker{}, failure("MARKET_PARSE_ERROR", "missing or mismatched Bitget ticker", 502)
	}
	r := &rows[0]
	t := Ticker{Symbol: symbol, Missing: []string{}, Invalid: []string{}}
	for name, field := range map[string]struct {
		raw       string
		dst       *float64
		mustBePos bool
	}{
		"last":   {r.Last, &t.Last, true},
		"bid":    {r.Bid, &t.Bid, true},
		"ask":    {r.Ask, &t.Ask, true},
		"volume": {r.Volume, &t.Volume24h, false},
	} {
		if field.raw == "" {
			t.Missing = append(t.Missing, name)
			continue
		}
		v, e := number(field.raw)
		if e != nil || v < 0 || (field.mustBePos && v == 0) {
			t.Invalid = append(t.Invalid, name)
			continue
		}
		*field.dst = v
	}
	for name, field := range map[string]struct {
		raw string
		dst **float64
	}{
		"mark":    {r.Mark, &t.Mark},
		"index":   {r.Index, &t.Index},
		"funding": {r.Funding, &t.Funding},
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
	t.Change24h = optionalNumber(r.Change24h, false, true)
	t.High24h = optionalNumber(r.High24h, true, false)
	t.Low24h = optionalNumber(r.Low24h, true, false)
	t.BaseVolume24h = optionalNumber(r.BaseVolume, false, false)
	if r.Timestamp == "" {
		t.Missing = append(t.Missing, "timestamp")
	} else if ms, e := strconv.ParseInt(r.Timestamp, 10, 64); e != nil || ms <= 0 {
		t.Invalid = append(t.Invalid, "timestamp")
	} else {
		t.AsOf = time.UnixMilli(ms).UTC()
	}
	if r.NextFunding == "" {
		t.Missing = append(t.Missing, "next_funding")
	} else if ms, e := strconv.ParseInt(r.NextFunding, 10, 64); e != nil || ms <= 0 {
		t.Invalid = append(t.Invalid, "next_funding")
	} else {
		t.NextFunding = &ms
	}
	sort.Strings(t.Missing)
	sort.Strings(t.Invalid)
	return t, nil
}

func optionalNumber(raw string, mustBePos, allowNegative bool) *float64 {
	if raw == "" {
		return nil
	}
	v, err := number(raw)
	if err != nil || (!allowNegative && v < 0) || (mustBePos && v == 0) {
		return nil
	}
	return &v
}

func (b *Bitget) Candles(ctx context.Context, symbol, tf string, asOf time.Time) ([]models.KlineData, error) {
	d, ok := Duration(tf)
	if !ok {
		return nil, failure("INVALID_TIMEFRAME", "unsupported timeframe", 400)
	}
	granularity := map[string]string{"15m": "15m", "1h": "1H", "4h": "4H", "1d": "1Dutc"}[tf]
	var rows [][]string
	err := b.get(ctx, "/api/v2/mix/market/candles", url.Values{
		"productType": {bitgetProductType},
		"symbol":      {symbol},
		"granularity": {granularity},
		"endTime":     {strconv.FormatInt(asOf.UnixMilli()-1, 10)},
		"limit":       {"201"},
	}, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]models.KlineData, 0, len(rows))
	for _, row := range rows {
		if len(row) < 6 {
			return nil, failure("MARKET_PARSE_ERROR", "incomplete Bitget candle", 502)
		}
		start, err := strconv.ParseInt(row[0], 10, 64)
		if err != nil || start <= 0 {
			return nil, failure("MARKET_PARSE_ERROR", "invalid Bitget candle time", 502)
		}
		values := make([]float64, 5)
		for i := range values {
			values[i], err = number(row[i+1])
			if err != nil {
				return nil, failure("MARKET_PARSE_ERROR", "invalid Bitget candle number", 502)
			}
		}
		out = append(out, models.KlineData{
			OpenTime: start, CloseTime: start + d.Milliseconds(),
			Open: values[0], High: values[1], Low: values[2], Close: values[3], Volume: values[4],
		})
	}
	return out, nil
}

func (b *Bitget) Universe(ctx context.Context, limit int, mode string) ([]string, error) {
	if mode == "" {
		mode = "popular"
	}
	instruments, err := b.instruments(ctx)
	if err != nil {
		return nil, err
	}
	b.metadataMu.Lock()
	listedAt := b.listedAt
	b.metadataMu.Unlock()
	type candidate struct {
		symbol string
		volume float64
		change float64
		listed int64
	}
	rows := []candidate{}
	seen := map[string]bool{}
	if mode == "new" {
		for symbol := range instruments {
			listed := listedAt[symbol]
			if listed <= 0 || seen[symbol] {
				continue
			}
			seen[symbol] = true
			rows = append(rows, candidate{symbol: symbol, listed: listed})
		}
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].listed == rows[j].listed {
				return rows[i].symbol < rows[j].symbol
			}
			return rows[i].listed > rows[j].listed
		})
	} else {
		tickers, err := b.tickerRows(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range tickers {
			if _, ok := instruments[r.Symbol]; !ok || seen[r.Symbol] {
				continue
			}
			v, err := number(r.Volume)
			if err != nil || v <= 0 {
				continue
			}
			change, changeErr := number(r.Change24h)
			if (mode == "gainer" || mode == "loser") && changeErr != nil {
				continue
			}
			seen[r.Symbol] = true
			rows = append(rows, candidate{symbol: r.Symbol, volume: v, change: change})
		}
		sort.Slice(rows, func(i, j int) bool {
			switch mode {
			case "gainer":
				if rows[i].change == rows[j].change {
					return rows[i].volume > rows[j].volume
				}
				return rows[i].change > rows[j].change
			case "loser":
				if rows[i].change == rows[j].change {
					return rows[i].volume > rows[j].volume
				}
				return rows[i].change < rows[j].change
			default:
				if rows[i].volume == rows[j].volume {
					return rows[i].symbol < rows[j].symbol
				}
				return rows[i].volume > rows[j].volume
			}
		})
	}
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
