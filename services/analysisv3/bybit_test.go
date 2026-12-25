package analysisv3

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func fixtureResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func fixtureEnvelope(v any) string {
	b, _ := json.Marshal(map[string]any{"retCode": 0, "time": fixtureTime.UnixMilli(), "result": v})
	return string(b)
}
func fixtureBybit(fn fixtureTransport) *Bybit {
	b := NewBybit()
	b.interval = 0
	b.client = &http.Client{Transport: fn}
	return b
}
func instrumentRow(symbol, contract, status, quote, settle, tick string) map[string]any {
	return map[string]any{"symbol": symbol, "contractType": contract, "status": status, "quoteCoin": quote, "settleCoin": settle, "priceFilter": map[string]string{"tickSize": tick}}
}

func TestBybitContractPaginationAndAliases(t *testing.T) {
	var calls atomic.Int32
	b := fixtureBybit(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Path != "/v5/market/instruments-info" || r.URL.Query().Get("category") != "linear" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if r.URL.Query().Get("cursor") == "" {
			return fixtureResponse(200, fixtureEnvelope(map[string]any{"nextPageCursor": "page2", "list": []any{
				instrumentRow("BTCUSDT", "LinearPerpetual", "Trading", "USDT", "USDT", "0.1"),
				instrumentRow("BADUSDT", "LinearFutures", "Trading", "USDT", "USDT", "0.1"),
				instrumentRow("DEADUSDT", "LinearPerpetual", "Settled", "USDT", "USDT", "0.1"),
				instrumentRow("BTCUSDC", "LinearPerpetual", "Trading", "USDC", "USDC", "0.1"),
			}})), nil
		}
		return fixtureResponse(200, fixtureEnvelope(map[string]any{"list": []any{instrumentRow("ETHUSDT", "LinearPerpetual", "Trading", "USDT", "USDT", "0.01")}})), nil
	})
	for _, alias := range []string{"BTC", "btc/usdt", "BTC-USDT", "BTCUSDT", "ETH"} {
		inst, e := b.Instrument(context.Background(), alias)
		if e != nil || inst.Exchange != "bybit" {
			t.Fatalf("%s %+v %v", alias, inst, e)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("metadata not cached: %d", calls.Load())
	}
	for _, symbol := range []string{"BTCIDR", "BTCUSDC", "BADUSDT", "DEADUSDT", "UNKNOWN", "../BTC"} {
		if _, e := b.Instrument(context.Background(), symbol); e == nil {
			t.Fatal(symbol)
		}
	}
}

func TestBybitMetadataSingleFlightAndCanceledWaiter(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	b := fixtureBybit(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		close(started)
		<-release
		return fixtureResponse(200, fixtureEnvelope(map[string]any{"list": []any{instrumentRow("BTCUSDT", "LinearPerpetual", "Trading", "USDT", "USDT", "0.1")}})), nil
	})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, e := b.Instrument(context.Background(), "BTC"); e != nil {
			t.Error(e)
		}
	}()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := b.Instrument(ctx, "BTC"); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestBybitTickerMissingInvalidAndZero(t *testing.T) {
	for _, funding := range []string{"0", "", "bad"} {
		b := fixtureBybit(func(r *http.Request) (*http.Response, error) {
			return fixtureResponse(200, fixtureEnvelope(map[string]any{"list": []any{map[string]string{"symbol": "BTCUSDT", "lastPrice": "100", "bid1Price": "99", "ask1Price": "101", "turnover24h": "1000000", "markPrice": "100", "indexPrice": "100", "fundingRate": funding, "nextFundingTime": "1797854400000"}}})), nil
		})
		ticker, e := b.Ticker(context.Background(), "BTCUSDT")
		if e != nil {
			t.Fatal(e)
		}
		if funding == "0" && (ticker.Funding == nil || *ticker.Funding != 0) {
			t.Fatal("valid zero lost")
		}
		if funding != "0" && ticker.Funding != nil {
			t.Fatal("invalid funding became a value")
		}
		if funding == "" && !contains(ticker.Missing, "funding") {
			t.Fatal(ticker)
		}
		if funding == "bad" && !contains(ticker.Invalid, "funding") {
			t.Fatal(ticker)
		}
	}
}
func contains(s []string, w string) bool {
	for _, v := range s {
		if v == w {
			return true
		}
	}
	return false
}

func TestBybitKlinesPreservePrecisionAndSnapshot(t *testing.T) {
	b := fixtureBybit(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("end") != fmt.Sprint(fixtureTime.UnixMilli()-1) || r.URL.Query().Get("interval") != "60" {
			t.Error(r.URL)
		}
		rows := [][]string{}
		for _, c := range fixtureCandles("1h", fixtureTime) {
			rows = append([][]string{{fmt.Sprint(c.OpenTime), "0.000001", "0.0000011", "0.0000009", "0.00000101", "100"}}, rows...)
		}
		return fixtureResponse(200, fixtureEnvelope(map[string]any{"symbol": "BTCUSDT", "list": rows})), nil
	})
	rows, e := b.Candles(context.Background(), "BTCUSDT", "1h", fixtureTime)
	if e != nil {
		t.Fatal(e)
	}
	closed, q := ClosedCandles(rows, "1h", fixtureTime)
	if q.Status != "valid" || closed[0].Close != 0.00000101 {
		t.Fatalf("%+v", q)
	}
	if _, e := b.Candles(context.Background(), "BTCUSDT", "5m", fixtureTime); e == nil {
		t.Fatal("unsupported interval accepted")
	}
}

func TestBybitTransportFailures(t *testing.T) {
	for _, body := range []string{"not JSON", `{"retCode":1,"result":{}}`, `{"retCode":0,"result":null}`, `{"retCode":0,"result":{"symbol":"BTCUSDT","list":[["1","bad","2","1","2","5"]]}}`} {
		b := fixtureBybit(func(*http.Request) (*http.Response, error) { return fixtureResponse(200, body), nil })
		if _, e := b.Candles(context.Background(), "BTCUSDT", "1h", fixtureTime); e == nil {
			t.Fatalf("accepted %s", body)
		}
	}
	for _, status := range []int{429, 500} {
		b := fixtureBybit(func(*http.Request) (*http.Response, error) { return fixtureResponse(status, ""), nil })
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		_, e := b.Ticker(ctx, "BTCUSDT")
		cancel()
		if !errors.Is(e, context.DeadlineExceeded) {
			t.Fatalf("status %d: %v", status, e)
		}
	}
	b := fixtureBybit(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, e := b.Ticker(ctx, "BTCUSDT"); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
}

func TestBybitUniverseFilterAndRanking(t *testing.T) {
	b := fixtureBybit(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "instruments") {
			return fixtureResponse(200, fixtureEnvelope(map[string]any{"list": []any{instrumentRow("BTCUSDT", "LinearPerpetual", "Trading", "USDT", "USDT", "0.1"), instrumentRow("ETHUSDT", "LinearPerpetual", "Trading", "USDT", "USDT", "0.01")}})), nil
		}
		return fixtureResponse(200, fixtureEnvelope(map[string]any{"list": []any{map[string]string{"symbol": "BTCUSDC", "turnover24h": "99999999"}, map[string]string{"symbol": "BTCUSDT", "turnover24h": "100"}, map[string]string{"symbol": "ETHUSDT", "turnover24h": "200"}}})), nil
	})
	u, e := b.Universe(context.Background(), 1)
	if e != nil || len(u) != 1 || u[0] != "ETHUSDT" {
		t.Fatalf("%v %v", u, e)
	}
}
