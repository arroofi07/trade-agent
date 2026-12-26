package analysisv3

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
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
	b, _ := json.Marshal(map[string]any{"code": "00000", "data": v})
	return string(b)
}

func fixtureBitget(fn fixtureTransport) *Bitget {
	b := NewBitget()
	b.interval = 0
	b.client = &http.Client{Transport: fn}
	return b
}

func bitgetInstrument(symbol, symbolType, status, quote, pricePlace, priceEndStep string) map[string]any {
	return map[string]any{
		"symbol": symbol, "symbolType": symbolType, "symbolStatus": status,
		"quoteCoin": quote, "pricePlace": pricePlace, "priceEndStep": priceEndStep,
	}
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func TestBitgetContractFilterAndAliases(t *testing.T) {
	var calls atomic.Int32
	b := fixtureBitget(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Path != "/api/v2/mix/market/contracts" || r.URL.Query().Get("productType") != bitgetProductType {
			t.Errorf("unexpected request %s", r.URL)
		}
		return fixtureResponse(200, fixtureEnvelope([]any{
			bitgetInstrument("BTCUSDT", "perpetual", "normal", "USDT", "2", "5"),
			bitgetInstrument("ETHUSDT", "perpetual", "normal", "USDT", "2", "1"),
			bitgetInstrument("DELIVERYUSDT", "delivery", "normal", "USDT", "2", "1"),
			bitgetInstrument("DEADUSDT", "perpetual", "offline", "USDT", "2", "1"),
			bitgetInstrument("BTCUSDC", "perpetual", "normal", "USDC", "2", "1"),
		})), nil
	})
	for _, alias := range []string{"BTC", "btc/usdt", "BTC-USDT", "BTCUSDT", "ETH"} {
		inst, err := b.Instrument(context.Background(), alias)
		if err != nil || inst.Exchange != "bitget" {
			t.Fatalf("%s: %+v %v", alias, inst, err)
		}
		if alias == "BTC" && inst.TickSize != "0.05" {
			t.Fatalf("unexpected Bitget tick size: %s", inst.TickSize)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("metadata not cached: %d", calls.Load())
	}
	for _, symbol := range []string{"BTCIDR", "BTCUSDC", "DELIVERYUSDT", "DEADUSDT", "UNKNOWN", "../BTC"} {
		if _, err := b.Instrument(context.Background(), symbol); err == nil {
			t.Fatal(symbol)
		}
	}
}

func TestBitgetMetadataSingleFlightAndCanceledWaiter(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	b := fixtureBitget(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		close(started)
		<-release
		return fixtureResponse(200, fixtureEnvelope([]any{bitgetInstrument("BTCUSDT", "perpetual", "normal", "USDT", "1", "1")})), nil
	})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := b.Instrument(context.Background(), "BTC"); err != nil {
			t.Error(err)
		}
	}()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.Instrument(ctx, "BTC"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestBitgetTickerMissingInvalidAndZero(t *testing.T) {
	for _, funding := range []string{"0", "", "bad"} {
		b := fixtureBitget(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/api/v2/mix/market/ticker" {
				t.Errorf("unexpected request %s", r.URL)
			}
			return fixtureResponse(200, fixtureEnvelope([]any{map[string]string{
				"symbol": "BTCUSDT", "lastPr": "100", "bidPr": "99", "askPr": "101",
				"usdtVolume": "1000000", "markPrice": "100", "indexPrice": "100",
				"baseVolume": "10000", "change24h": "-0.02", "high24h": "105", "low24h": "95",
				"fundingRate": funding, "nextFundingTime": "1797854400000",
				"ts": strconv.FormatInt(fixtureTime.UnixMilli(), 10),
			}})), nil
		})
		ticker, err := b.Ticker(context.Background(), "BTCUSDT")
		if err != nil {
			t.Fatal(err)
		}
		if ticker.AsOf.UnixMilli() != fixtureTime.UnixMilli() || ticker.Volume24h != 1000000 {
			t.Fatalf("ticker timestamp or turnover mismatch: %+v", ticker)
		}
		if ticker.Change24h == nil || *ticker.Change24h != -0.02 ||
			ticker.High24h == nil || *ticker.High24h != 105 ||
			ticker.Low24h == nil || *ticker.Low24h != 95 ||
			ticker.BaseVolume24h == nil || *ticker.BaseVolume24h != 10000 {
			t.Fatalf("Bitget 24h market fields were not parsed: %+v", ticker)
		}
		if funding == "0" && (ticker.Funding == nil || *ticker.Funding != 0) {
			t.Fatal("valid zero funding lost")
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

func TestBitgetCandlesPreservePrecisionAndUTCGranularity(t *testing.T) {
	b := fixtureBitget(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("endTime") != fmt.Sprint(fixtureTime.UnixMilli()-1) ||
			r.URL.Query().Get("granularity") != "1H" || r.URL.Query().Get("limit") != "201" {
			t.Errorf("unexpected candle query %v", r.URL.Query())
		}
		rows := [][]string{}
		candles := fixtureCandles("1h", fixtureTime)
		for i := len(candles) - 1; i >= 0; i-- {
			c := candles[i]
			rows = append(rows, []string{
				fmt.Sprint(c.OpenTime),
				strconv.FormatFloat(c.Open, 'f', -1, 64),
				strconv.FormatFloat(c.High, 'f', -1, 64),
				strconv.FormatFloat(c.Low, 'f', -1, 64),
				strconv.FormatFloat(c.Close, 'f', -1, 64),
				strconv.FormatFloat(c.Volume, 'f', -1, 64),
				"200",
			})
		}
		return fixtureResponse(200, fixtureEnvelope(rows)), nil
	})
	rows, err := b.Candles(context.Background(), "BTCUSDT", "1h", fixtureTime)
	if err != nil {
		t.Fatal(err)
	}
	closed, quality := ClosedCandles(rows, "1h", fixtureTime)
	fixture := fixtureCandles("1h", fixtureTime)
	if quality.Status != "valid" || len(closed) != 100 || closed[0].Close != fixture[len(fixture)-100].Close {
		t.Fatalf("%+v", quality)
	}
	if _, err := b.Candles(context.Background(), "BTCUSDT", "5m", fixtureTime); err == nil {
		t.Fatal("unsupported interval accepted")
	}

	daily := fixtureBitget(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("granularity") != "1Dutc" {
			t.Errorf("daily candles must use UTC granularity: %v", r.URL.Query())
		}
		return fixtureResponse(200, fixtureEnvelope([][]string{})), nil
	})
	if _, err := daily.Candles(context.Background(), "BTCUSDT", "1d", fixtureTime); err != nil {
		t.Fatal(err)
	}
}

func TestBitgetTransportFailures(t *testing.T) {
	for _, body := range []string{
		"not JSON",
		`{"code":"400","msg":"invalid","data":{}}`,
		`{"code":"00000","data":null}`,
		`{"code":"00000","data":[["1","bad","2","1","2","5"]]}`,
	} {
		b := fixtureBitget(func(*http.Request) (*http.Response, error) { return fixtureResponse(200, body), nil })
		if _, err := b.Candles(context.Background(), "BTCUSDT", "1h", fixtureTime); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
	for _, status := range []int{429, 500} {
		b := fixtureBitget(func(*http.Request) (*http.Response, error) { return fixtureResponse(status, ""), nil })
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		_, err := b.Ticker(ctx, "BTCUSDT")
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("status %d: %v", status, err)
		}
	}
	b := fixtureBitget(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := b.Ticker(ctx, "BTCUSDT"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestBitgetUniverseFiltersPerpetualsAndRanksByUSDTVolume(t *testing.T) {
	b := fixtureBitget(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/v2/mix/market/contracts":
			return fixtureResponse(200, fixtureEnvelope([]any{
				bitgetInstrument("BTCUSDT", "perpetual", "normal", "USDT", "1", "1"),
				bitgetInstrument("ETHUSDT", "perpetual", "normal", "USDT", "1", "1"),
			})), nil
		case "/api/v2/mix/market/tickers":
			return fixtureResponse(200, fixtureEnvelope([]any{
				map[string]string{"symbol": "BTCUSDC", "usdtVolume": "99999999"},
				map[string]string{"symbol": "BTCUSDT", "usdtVolume": "100"},
				map[string]string{"symbol": "ETHUSDT", "usdtVolume": "200"},
			})), nil
		default:
			t.Errorf("unexpected request %s", r.URL)
			return fixtureResponse(404, ""), nil
		}
	})
	universe, err := b.Universe(context.Background(), 1, "popular")
	if err != nil || len(universe) != 1 || universe[0] != "ETHUSDT" {
		t.Fatalf("%v %v", universe, err)
	}
}

func TestBitgetUniverseRanksGainersLosersAndNewListings(t *testing.T) {
	b := fixtureBitget(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/v2/mix/market/contracts":
			return fixtureResponse(200, fixtureEnvelope([]any{
				map[string]any{"symbol": "BTCUSDT", "symbolType": "perpetual", "symbolStatus": "normal", "quoteCoin": "USDT", "pricePlace": "1", "priceEndStep": "1", "openTime": "1000"},
				map[string]any{"symbol": "ETHUSDT", "symbolType": "perpetual", "symbolStatus": "normal", "quoteCoin": "USDT", "pricePlace": "1", "priceEndStep": "1", "openTime": "3000"},
				map[string]any{"symbol": "SOLUSDT", "symbolType": "perpetual", "symbolStatus": "normal", "quoteCoin": "USDT", "pricePlace": "1", "priceEndStep": "1", "openTime": "2000"},
			})), nil
		case "/api/v2/mix/market/tickers":
			return fixtureResponse(200, fixtureEnvelope([]any{
				map[string]string{"symbol": "BTCUSDT", "usdtVolume": "300", "change24h": "0.01"},
				map[string]string{"symbol": "ETHUSDT", "usdtVolume": "200", "change24h": "0.08"},
				map[string]string{"symbol": "SOLUSDT", "usdtVolume": "100", "change24h": "-0.05"},
			})), nil
		default:
			t.Errorf("unexpected request %s", r.URL)
			return fixtureResponse(404, ""), nil
		}
	})
	gainers, err := b.Universe(context.Background(), 2, "gainer")
	if err != nil || len(gainers) != 2 || gainers[0] != "ETHUSDT" || gainers[1] != "BTCUSDT" {
		t.Fatalf("gainers=%v err=%v", gainers, err)
	}
	losers, err := b.Universe(context.Background(), 1, "loser")
	if err != nil || len(losers) != 1 || losers[0] != "SOLUSDT" {
		t.Fatalf("losers=%v err=%v", losers, err)
	}
	newest, err := b.Universe(context.Background(), 2, "new")
	if err != nil || len(newest) != 2 || newest[0] != "ETHUSDT" || newest[1] != "SOLUSDT" {
		t.Fatalf("new=%v err=%v", newest, err)
	}
}

func TestBitgetPublicMarketRequestsHaveNoCredentials(t *testing.T) {
	b := fixtureBitget(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("ACCESS-KEY") != "" || r.Header.Get("paptrading") != "" {
			t.Fatal("public market request unexpectedly contains credentials")
		}
		return fixtureResponse(200, fixtureEnvelope([]any{bitgetInstrument("BTCUSDT", "perpetual", "normal", "USDT", "1", "1")})), nil
	})
	if _, err := b.Instrument(context.Background(), "BTCUSDT"); err != nil {
		t.Fatal(err)
	}
}
