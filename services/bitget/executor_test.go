package bitget

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"api-trade/services/analysisv3"
)

type fakeAPI struct {
	contract              contract
	ticker                ticker
	account               account
	positions             []position
	netProfit             float64
	pnlErr                error
	order                 map[string]string
	orderErr              error
	submissions           int
	marginCalls           int
	marginErr             error
	isolateOnReread       bool
	leverageCall          int
	holdSide              string
	afterFill             bool
	filled                []position
	unprotectedFill       bool
	protectAfterReads     int
	fillReads             int
	fillTotal             string
	fillHoldSide          string
	positionsErrAfterFill error
	tpslCalls             int
	tpslErr               error
	tpslHoldSide          string
	tpslStop              string
	partialTPs            []planOrder
	partialTPErr          error
	pendingErr            error
	closes                int
	closeErr              error
	closeHoldSide         string
}

type fakeJournal struct{ records map[string]ExecutionRecord }

func (j *fakeJournal) Reserve(_ context.Context, record ExecutionRecord) (bool, error) {
	if j.records == nil {
		j.records = make(map[string]ExecutionRecord)
	}
	if _, exists := j.records[record.ClientOID]; exists {
		return false, nil
	}
	j.records[record.ClientOID] = record
	return true, nil
}
func (j *fakeJournal) Update(_ context.Context, record ExecutionRecord) error {
	j.records[record.ClientOID] = record
	return nil
}

func (f *fakeAPI) Contract(context.Context, string) (contract, error) { return f.contract, nil }
func (f *fakeAPI) Ticker(context.Context, string) (ticker, error)     { return f.ticker, nil }
func (f *fakeAPI) Account(context.Context, string) (account, error) {
	acc := f.account
	if f.isolateOnReread && f.marginCalls > 0 {
		acc.MarginMode = "isolated"
	}
	return acc, nil
}
func (f *fakeAPI) Positions(context.Context) ([]position, error) {
	if f.afterFill {
		f.fillReads++
		if f.positionsErrAfterFill != nil {
			return nil, f.positionsErrAfterFill
		}
		rows := append([]position(nil), f.filled...)
		if f.protectAfterReads > 0 && f.fillReads < f.protectAfterReads && len(rows) > 0 {
			rows[0].StopLoss = ""
		}
		return rows, nil
	}
	return f.positions, nil
}
func (f *fakeAPI) TodayNetProfit(context.Context, time.Time) (float64, error) {
	return f.netProfit, f.pnlErr
}
func (f *fakeAPI) SetMarginMode(context.Context, string) error {
	f.marginCalls++
	if f.marginErr != nil {
		return f.marginErr
	}
	f.account.MarginMode = "isolated"
	return nil
}
func (f *fakeAPI) SetLeverage(_ context.Context, _ string, leverage int, holdSide string) error {
	f.leverageCall = leverage
	f.holdSide = holdSide
	return nil
}
func (f *fakeAPI) PlaceMarketOrder(_ context.Context, order map[string]string) (orderResponse, error) {
	f.submissions++
	f.order = order
	if f.orderErr != nil {
		return orderResponse{}, f.orderErr
	}
	holdSide := "long"
	if order["side"] == "sell" {
		holdSide = "short"
	}
	fill := position{
		Symbol: order["symbol"], HoldSide: holdSide, Total: order["size"], OpenPrice: "100",
		StopLoss: order["presetStopLossPrice"],
	}
	if f.unprotectedFill {
		fill.StopLoss = ""
	}
	if f.fillTotal != "" {
		fill.Total = f.fillTotal
	}
	if f.fillHoldSide != "" {
		fill.HoldSide = f.fillHoldSide
	}
	f.filled = []position{fill}
	f.afterFill = true
	return orderResponse{OrderID: "test-order"}, nil
}

func (f *fakeAPI) PlacePosStopLoss(_ context.Context, _ string, holdSide, stopLoss string) error {
	f.tpslCalls++
	f.tpslHoldSide, f.tpslStop = holdSide, stopLoss
	if f.tpslErr != nil {
		return f.tpslErr
	}
	if len(f.filled) > 0 {
		f.filled[0].StopLoss = stopLoss
	}
	return nil
}

func (f *fakeAPI) PlacePartialTP(_ context.Context, symbol, holdSide, triggerPrice, size string) error {
	f.tpslHoldSide = holdSide
	if f.partialTPErr != nil {
		return f.partialTPErr
	}
	f.partialTPs = append(f.partialTPs, planOrder{
		PlanType: "profit_plan", Symbol: symbol, Size: size, TriggerPrice: triggerPrice,
	})
	return nil
}

func (f *fakeAPI) PendingTPSL(context.Context, string) ([]planOrder, error) {
	if f.pendingErr != nil {
		return nil, f.pendingErr
	}
	return append([]planOrder(nil), f.partialTPs...), nil
}

func (f *fakeAPI) ClosePosition(_ context.Context, _ string, holdSide string) error {
	f.closes++
	f.closeHoldSide = holdSide
	if f.closeErr != nil {
		return f.closeErr
	}
	f.filled = nil
	f.afterFill = false
	return nil
}

func newFakeExecutor(f *fakeAPI) *Executor {
	settings := Settings{RiskPercent: 10, DailyLossLimit: 25, MaxLeverage: 15, MaxOpenPositions: 2}
	e := newExecutor(f, settings, &fakeJournal{})
	e.now = func() time.Time { return time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC) }
	e.fillWait = 0
	return e
}

func validAnalysis() *analysisv3.Analysis {
	return &analysisv3.Analysis{
		ID: "analysis-123", Instrument: analysisv3.Instrument{Symbol: "BTCUSDT"},
		Timeframe: "1h", AsOf: time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC),
		Ticker: analysisv3.Ticker{AsOf: time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)},
		Signal: "LONG", Strength: 80, Plan: &analysisv3.TradePlan{
			Signal: "LONG", Entry: 100, StopLoss: 98.02, Targets: [3]float64{103.02, 105, 108},
		},
		AI: analysisv3.Validation{Status: "validated", Verdict: "approve"},
	}
}

func validFakeAPI() *fakeAPI {
	quoteTime := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	return &fakeAPI{
		contract: contract{
			Symbol: "BTCUSDT", PricePlace: "2", PriceEndStep: "0.05", SizeStep: "0.001",
			MinSize: "0.001", MinNotional: "5", MaxLeverage: "20", SymbolStatus: "normal", QuoteCoin: "USDT",
		},
		ticker: ticker{
			Symbol: "BTCUSDT", Last: "100", Bid: "99.99", Ask: "100.01",
			Timestamp: strconv.FormatInt(quoteTime.UnixMilli(), 10),
		},
		account: account{
			Equity: "1000", Available: "1000", IsolatedMaxAvailable: "1000",
			PosMode: "one_way_mode", MarginMode: "crossed",
		},
	}
}

func TestExecutorSubmitsProtectedIsolatedOrderWithinDailyRisk(t *testing.T) {
	f := validFakeAPI()
	e := newFakeExecutor(f)
	result := e.Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if len(result) != 1 || result[0].Status != "submitted" || result[0].OrderID != "test-order" {
		t.Fatalf("execution result: %+v", result)
	}
	if f.submissions != 1 || f.marginCalls != 1 || f.leverageCall != 15 {
		t.Fatalf("unexpected setup calls: %+v", f)
	}
	if f.order["marginMode"] != "isolated" || f.order["presetStopLossPrice"] != "98.00" ||
		f.order["presetStopSurplusPrice"] != "" || f.order["side"] != "buy" {
		t.Fatalf("order missing safety fields: %+v", f.order)
	}
	if len(f.partialTPs) != 3 || f.partialTPs[0].TriggerPrice != "103.00" ||
		f.partialTPs[1].TriggerPrice != "105.00" || f.partialTPs[2].TriggerPrice != "108.00" {
		t.Fatalf("staged take profits: %+v", f.partialTPs)
	}
	size, err := finiteNumber(f.order["size"])
	if err != nil || size*(100.01-98+100.01*feeReserve) > 25 || size*100/15 > 1000 {
		t.Fatalf("size exceeded risk/margin limits: %s %v", f.order["size"], err)
	}
	second := e.Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if (second[0].Status != "duplicate" && second[0].Reason != "position_already_open") || f.submissions != 1 {
		t.Fatalf("duplicate scan submitted another order: %+v", second)
	}
}

func TestExecutorFailsClosedForDailyLossAndUnprotectedPosition(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*fakeAPI)
		want  string
	}{
		{"daily limit", func(f *fakeAPI) { f.netProfit = -25 }, "daily_loss_limit_reached"},
		{"history unavailable", func(f *fakeAPI) { f.pnlErr = fmt.Errorf("unavailable") }, "daily_pnl_unavailable"},
		{"unknown position mode", func(f *fakeAPI) { f.account.PosMode, f.account.HoldMode = "", "" }, "unsupported_or_unknown_position_mode"},
		{"open position without stop", func(f *fakeAPI) {
			f.positions = []position{{Symbol: "ETHUSDT", Total: "1", OpenPrice: "100", StopLoss: ""}}
		}, "open_position_missing_stop_loss"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := validFakeAPI()
			tc.setup(f)
			result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
			if result[0].Reason != tc.want || f.submissions != 0 {
				t.Fatalf("result=%+v submitted=%d", result[0], f.submissions)
			}
		})
	}
}

func TestExecutorUsesOpenTradeSideForHedgeMode(t *testing.T) {
	f := validFakeAPI()
	f.account.PosMode = "hedge_mode"
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "submitted" || f.order["tradeSide"] != "open" || f.holdSide != "long" {
		t.Fatalf("hedge-mode order: result=%+v order=%+v", result[0], f.order)
	}
}

func TestExecutorSkipsMarginModeWhenAlreadyIsolated(t *testing.T) {
	f := validFakeAPI()
	f.account.MarginMode = "isolated"
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "submitted" || f.marginCalls != 0 {
		t.Fatalf("already isolated: result=%+v marginCalls=%d", result[0], f.marginCalls)
	}
}

func TestExecutorContinuesWhenMarginModeAlreadyIsolatedAfterFailedSetup(t *testing.T) {
	f := validFakeAPI()
	f.marginErr = fmt.Errorf("already isolated")
	f.isolateOnReread = true
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "submitted" || f.marginCalls != 1 || f.submissions != 1 {
		t.Fatalf("isolated reread: result=%+v marginCalls=%d submitted=%d", result[0], f.marginCalls, f.submissions)
	}
}

func TestExecutorUsesIsolatedMaxAvailableWhenAccountAvailableIsUnusable(t *testing.T) {
	f := validFakeAPI()
	f.account.Available = "-10"
	f.account.IsolatedMaxAvailable = "1000"
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "submitted" || f.submissions != 1 {
		t.Fatalf("isolated available: result=%+v submitted=%d", result[0], f.submissions)
	}
}

func TestExecutorAcceptsStaleAnalysisQuoteWhenLiveTickerIsFresh(t *testing.T) {
	f := validFakeAPI()
	a := validAnalysis()
	a.Ticker.AsOf = time.Date(2026, 1, 2, 11, 0, 0, 0, time.UTC)
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{a})
	if result[0].Status != "submitted" || f.submissions != 1 {
		t.Fatalf("stale analysis quote blocked live execution: %+v", result[0])
	}
}

func TestExecutorRejectsDefiniteBitgetOrderErrors(t *testing.T) {
	f := validFakeAPI()
	f.orderErr = &exchangeError{HTTPStatus: 400, Code: "43006", Msg: "less than minimum"}
	journal := &fakeJournal{}
	e := newExecutor(f, Settings{RiskPercent: 10, DailyLossLimit: 25, MaxLeverage: 15, MaxOpenPositions: 2}, journal)
	e.now = func() time.Time { return time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC) }
	e.fillWait = 0
	result := e.Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "rejected" || !strings.Contains(result[0].Reason, "43006") || f.submissions != 1 {
		t.Fatalf("definite rejection: %+v submitted=%d", result[0], f.submissions)
	}
	if journal.records[result[0].ClientOID].Status != "rejected" {
		t.Fatalf("journal status=%+v", journal.records[result[0].ClientOID])
	}
}

func TestExecutorFallsBackToHoldModeWhenPosModeMissing(t *testing.T) {
	f := validFakeAPI()
	f.account.PosMode = ""
	f.account.HoldMode = "single_hold"
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "submitted" || f.order["tradeSide"] != "" {
		t.Fatalf("holdMode fallback: result=%+v order=%+v", result[0], f.order)
	}
}

func btwAnalysis() *analysisv3.Analysis {
	a := validAnalysis()
	a.ID = "btw-analysis"
	a.Instrument.Symbol = "BTWUSDT"
	a.Signal = "SHORT"
	a.Plan = &analysisv3.TradePlan{
		Signal: "SHORT", Entry: 0.82554, StopLoss: 0.89943, Targets: [3]float64{0.71471, 0.64082, 0.52998},
	}
	return a
}

func btwFakeAPI() *fakeAPI {
	f := validFakeAPI()
	f.contract = contract{
		Symbol: "BTWUSDT", PricePlace: "5", PriceEndStep: "0.00001", SizeStep: "1",
		MinSize: "1", MinNotional: "5", MaxLeverage: "10", SymbolStatus: "normal", QuoteCoin: "USDT",
	}
	f.ticker = ticker{
		Symbol: "BTWUSDT", Last: "0.82525", Bid: "0.82536", Ask: "0.82538",
		Timestamp: f.ticker.Timestamp,
	}
	return f
}

func TestExecutorBumpsSizeToExchangeMinimumNotional(t *testing.T) {
	f := btwFakeAPI()
	f.account.Equity, f.account.Available, f.account.IsolatedMaxAvailable = "2.7999", "2.7999", "2.7999"
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{btwAnalysis()})
	if result[0].Status != "submitted" || f.submissions != 1 {
		t.Fatalf("result=%+v submitted=%d", result[0], f.submissions)
	}
	size, err := finiteNumber(f.order["size"])
	if err != nil || size < 7 || size*0.82536 < 5 {
		t.Fatalf("size=%s err=%v", f.order["size"], err)
	}
}

func TestExecutorRejectsMinimumNotionalWhenDailyRiskCannotCoverBump(t *testing.T) {
	f := btwFakeAPI()
	f.account.Equity, f.account.Available, f.account.IsolatedMaxAvailable = "5", "5", "5"
	f.netProfit = -24.6
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{btwAnalysis()})
	if result[0].Reason != "below_exchange_minimum_notional" || f.submissions != 0 {
		t.Fatalf("result=%+v submitted=%d", result[0], f.submissions)
	}
}

func TestExecutorRequiresStrengthAbove56(t *testing.T) {
	f := validFakeAPI()
	a := validAnalysis()
	a.Strength = 56
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{a})
	if result[0].Reason != "below_min_strength" || f.submissions != 0 {
		t.Fatalf("result=%+v submitted=%d", result[0], f.submissions)
	}
}

func TestExecutorAllowsSoftAIOutcomesWhenStrengthAbove56(t *testing.T) {
	for _, ai := range []analysisv3.Validation{
		{Status: "ai_unavailable"},
		{Status: "validated", Verdict: "insufficient_data"},
		{Status: "validated", Verdict: "approve"},
	} {
		f := validFakeAPI()
		a := validAnalysis()
		a.AI = ai
		result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{a})
		if result[0].Status != "submitted" || f.submissions != 1 {
			t.Fatalf("ai=%+v result=%+v submitted=%d", ai, result[0], f.submissions)
		}
	}
}

func TestExecutorRejectsExplicitAIReject(t *testing.T) {
	f := validFakeAPI()
	a := validAnalysis()
	a.AI = analysisv3.Validation{Status: "validated", Verdict: "reject"}
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{a})
	if result[0].Reason != "ai_rejected" || f.submissions != 0 {
		t.Fatalf("result=%+v submitted=%d", result[0], f.submissions)
	}
}

func TestExecutorKeepsFillWhenProtectionAppearsAfterRetry(t *testing.T) {
	f := validFakeAPI()
	f.protectAfterReads = 3
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "submitted" || f.submissions != 1 || f.closes != 0 || len(f.partialTPs) != 3 {
		t.Fatalf("result=%+v submitted=%d closes=%d tps=%d reads=%d", result[0], f.submissions, f.closes, len(f.partialTPs), f.fillReads)
	}
}

func TestExecutorAttachesTPSLWhenFillUnprotected(t *testing.T) {
	f := validFakeAPI()
	f.unprotectedFill = true
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "submitted" || f.submissions != 1 || f.closes != 0 || f.tpslCalls != 1 || len(f.partialTPs) != 3 {
		t.Fatalf("result=%+v submitted=%d closes=%d tpsl=%d tps=%d", result[0], f.submissions, f.closes, f.tpslCalls, len(f.partialTPs))
	}
	if f.tpslHoldSide != "buy" || f.tpslStop != "98.00" {
		t.Fatalf("tpsl payload side=%s stop=%s", f.tpslHoldSide, f.tpslStop)
	}
}

func TestExecutorAttachesTPSLWithHedgeHoldSide(t *testing.T) {
	f := validFakeAPI()
	f.account.PosMode = "hedge_mode"
	f.unprotectedFill = true
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "submitted" || f.tpslHoldSide != "long" || f.closes != 0 {
		t.Fatalf("result=%+v tpslHoldSide=%s closes=%d", result[0], f.tpslHoldSide, f.closes)
	}
}

func TestExecutorClosesUnprotectedFillWhenTPSLAttachFails(t *testing.T) {
	f := validFakeAPI()
	f.unprotectedFill = true
	f.tpslErr = fmt.Errorf("tpsl rejected")
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "closed_unprotected" || f.submissions != 1 || f.tpslCalls != 1 || f.closes != 1 {
		t.Fatalf("result=%+v submitted=%d tpsl=%d closes=%d", result[0], f.submissions, f.tpslCalls, f.closes)
	}
}

func TestExecutorClosesFillWhenPartialTPAttachFails(t *testing.T) {
	f := validFakeAPI()
	f.partialTPErr = fmt.Errorf("tp rejected")
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "closed_unprotected" || f.closes != 1 {
		t.Fatalf("result=%+v closes=%d", result[0], f.closes)
	}
}

func TestSplitTakeProfitSizesKeepsRemainderOnLaterTargets(t *testing.T) {
	got := splitTakeProfitSizes(7, 1)
	if len(got) != 3 || got[0] != 2 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("splits=%v", got)
	}
	if got := splitTakeProfitSizes(2, 1); len(got) != 2 || got[0] != 1 || got[1] != 1 {
		t.Fatalf("two-lot splits=%v", got)
	}
}

func TestExecutorReportsCloseFailureForUnprotectedFill(t *testing.T) {
	f := validFakeAPI()
	f.unprotectedFill = true
	f.tpslErr = fmt.Errorf("tpsl rejected")
	f.closeErr = fmt.Errorf("close rejected")
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "close_failed" || f.closes != 1 {
		t.Fatalf("result=%+v closes=%d", result[0], f.closes)
	}
}

func TestExecutorClosesMismatchedFill(t *testing.T) {
	f := validFakeAPI()
	f.fillHoldSide = "short"
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "closed_unprotected" || f.closes != 1 || f.tpslCalls != 0 {
		t.Fatalf("result=%+v closes=%d tpsl=%d", result[0], f.closes, f.tpslCalls)
	}
}

func TestExecutorDoesNotCloseWhenFillVerificationUnavailable(t *testing.T) {
	f := validFakeAPI()
	f.positionsErrAfterFill = fmt.Errorf("positions unavailable")
	result := newFakeExecutor(f).Execute(context.Background(), []*analysisv3.Analysis{validAnalysis()})
	if result[0].Status != "unknown" || result[0].Reason != "fill_verification_unavailable" || f.closes != 0 {
		t.Fatalf("result=%+v closes=%d", result[0], f.closes)
	}
}

func TestSignUsesBitgetHMACPrehash(t *testing.T) {
	timestamp, method, path, body, secret := "1700000000000", "POST", "/api/v2/mix/order/place-order", `{"symbol":"BTCUSDT"}`, "secret"
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp + method + path + body))
	want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if got := sign(secret, timestamp, method, path, body); got != want {
		t.Fatalf("signature mismatch: %s != %s", got, want)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestClientSignsDemoOrderAndUsesDemoHeader(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	client := NewClient(Settings{APIKey: "key", APISecret: "secret", Passphrase: "pass"})
	client.setHTTP(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		if request.Header.Get("paptrading") != "1" || request.Header.Get("ACCESS-KEY") != "key" ||
			request.Header.Get("ACCESS-PASSPHRASE") != "pass" {
			t.Errorf("missing Bitget demo/auth headers: %v", request.Header)
		}
		timestamp := strconv.FormatInt(now.UnixMilli(), 10)
		if request.Header.Get("ACCESS-TIMESTAMP") != timestamp ||
			request.Header.Get("ACCESS-SIGN") != sign("secret", timestamp, http.MethodPost, request.URL.RequestURI(), string(body)) {
			t.Error("Bitget signature did not match request bytes")
		}
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{"code":"00000","data":{"orderId":"demo-order"}}`)),
		}, nil
	})}, "https://demo.test", func() time.Time { return now })
	order, err := client.PlaceMarketOrder(context.Background(), map[string]string{"symbol": "BTCUSDT", "size": "0.1"})
	if err != nil || order.OrderID != "demo-order" {
		t.Fatalf("order=%+v err=%v", order, err)
	}
}

func TestClientLiveOrderOmitsDemoHeader(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	client := NewClient(Settings{APIKey: "key", APISecret: "secret", Passphrase: "pass", Live: true})
	client.setHTTP(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Header.Get("paptrading") != "" {
			t.Errorf("live order sent demo header: %v", request.Header)
		}
		if request.Header.Get("ACCESS-KEY") != "key" || request.Header.Get("ACCESS-PASSPHRASE") != "pass" {
			t.Errorf("missing Bitget live auth headers: %v", request.Header)
		}
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{"code":"00000","data":{"orderId":"live-order"}}`)),
		}, nil
	})}, "https://live.test", func() time.Time { return now })
	order, err := client.PlaceMarketOrder(context.Background(), map[string]string{"symbol": "BTCUSDT", "size": "0.1"})
	if err != nil || order.OrderID != "live-order" {
		t.Fatalf("order=%+v err=%v", order, err)
	}
}

func TestClientParsesBitgetHTTPErrorBody(t *testing.T) {
	client := NewClient(Settings{APIKey: "key", APISecret: "secret", Passphrase: "pass"})
	client.setHTTP(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusBadRequest, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{"code":"43006","msg":"less than minimum"}`)),
		}, nil
	})}, "https://demo.test", time.Now)
	_, err := client.PlaceMarketOrder(context.Background(), map[string]string{"symbol": "BTCUSDT", "size": "0.1"})
	if err == nil || !definiteExchangeRejection(err) || !strings.Contains(err.Error(), "43006") {
		t.Fatalf("http error=%v", err)
	}
}

func TestTodayNetProfitFailsClosedOnMalformedHistory(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		data string
		want float64
		err  bool
	}{
		{
			name: "sums current UTC day",
			data: fmt.Sprintf(`{"list":[{"netProfit":"-10","cTime":"%d"},{"netProfit":"7","cTime":"%d"}]}`,
				now.Add(-time.Hour).UnixMilli(), start.Add(-time.Second).UnixMilli()),
			want: -10,
		},
		{
			name: "uses live ctime and utime fields",
			data: fmt.Sprintf(`{"list":[{"netProfit":"-4","ctime":"%d","utime":"%d"},{"netProfit":"9","ctime":"%d","utime":"%d"}]}`,
				start.Add(-2*time.Hour).UnixMilli(), now.Add(-time.Hour).UnixMilli(),
				start.Add(-time.Hour).UnixMilli(), start.Add(-time.Second).UnixMilli()),
			want: -4,
		},
		{name: "missing list", data: `{}`, err: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := NewClient(Settings{APIKey: "key", APISecret: "secret", Passphrase: "pass"})
			client.setHTTP(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK, Header: make(http.Header),
					Body: io.NopCloser(strings.NewReader(`{"code":"00000","data":` + tc.data + `}`)),
				}, nil
			})}, "https://demo.test", func() time.Time { return now })
			got, err := client.TodayNetProfit(context.Background(), start)
			if (err != nil) != tc.err || (err == nil && got != tc.want) {
				t.Fatalf("pnl=%v err=%v", got, err)
			}
		})
	}
}
