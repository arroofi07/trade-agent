package bitget

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"api-trade/services/analysisv3"
)

const (
	baseURL       = "https://api.bitget.com"
	productType   = "USDT-FUTURES"
	maxPriceDrift = 0.005
	feeReserve    = 0.002
)

type Settings struct {
	APIKey           string
	APISecret        string
	Passphrase       string
	RiskPercent      float64
	DailyLossLimit   float64
	MaxLeverage      int
	MaxOpenPositions int
	Live             bool
}

type Execution struct {
	AnalysisID string `json:"analysis_id"`
	Symbol     string `json:"symbol"`
	Status     string `json:"status"`
	OrderID    string `json:"order_id,omitempty"`
	ClientOID  string `json:"client_oid,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type ExecutionRecord struct {
	ClientOID       string
	AnalysisID      string
	Symbol          string
	Status          string
	ExchangeOrderID string
}

type Journal interface {
	Reserve(context.Context, ExecutionRecord) (bool, error)
	Update(context.Context, ExecutionRecord) error
}

type contract struct {
	Symbol       string `json:"symbol"`
	PricePlace   string `json:"pricePlace"`
	PriceEndStep string `json:"priceEndStep"`
	SizeStep     string `json:"sizeMultiplier"`
	MinSize      string `json:"minTradeNum"`
	MinNotional  string `json:"minTradeUSDT"`
	MaxLeverage  string `json:"maxLever"`
	SymbolStatus string `json:"symbolStatus"`
	QuoteCoin    string `json:"quoteCoin"`
}

type ticker struct {
	Symbol    string `json:"symbol"`
	Last      string `json:"lastPr"`
	Bid       string `json:"bidPr"`
	Ask       string `json:"askPr"`
	Timestamp string `json:"ts"`
}

type account struct {
	Equity               string `json:"accountEquity"`
	Available            string `json:"available"`
	IsolatedMaxAvailable string `json:"isolatedMaxAvailable"`
	HoldMode             string `json:"holdMode"`
	PosMode              string `json:"posMode"`
	MarginMode           string `json:"marginMode"`
}

type position struct {
	Symbol     string `json:"symbol"`
	HoldSide   string `json:"holdSide"`
	Total      string `json:"total"`
	OpenPrice  string `json:"openPriceAvg"`
	StopLoss   string `json:"stopLoss"`
	TakeProfit string `json:"takeProfit"`
}

type closePositionsResult struct {
	SuccessList []orderResponse `json:"successList"`
	FailureList []struct {
		Symbol   string `json:"symbol"`
		ErrorMsg string `json:"errorMsg"`
	} `json:"failureList"`
}

type closedPosition struct {
	NetProfit string `json:"netProfit"`
	CTime     string `json:"-"`
	UTime     string `json:"-"`
}

func (row *closedPosition) UnmarshalJSON(data []byte) error {
	var raw struct {
		NetProfit string `json:"netProfit"`
		CTime     string `json:"cTime"`
		Ctime     string `json:"ctime"`
		UTime     string `json:"uTime"`
		Utime     string `json:"utime"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	row.NetProfit = raw.NetProfit
	row.CTime = firstNonEmpty(raw.CTime, raw.Ctime)
	row.UTime = firstNonEmpty(raw.UTime, raw.Utime)
	return nil
}

func (row closedPosition) closeTime() string {
	return firstNonEmpty(row.UTime, row.CTime)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

type exchangeError struct {
	HTTPStatus int
	Code       string
	Msg        string
}

func (e *exchangeError) Error() string {
	if e.Code != "" {
		msg := e.Msg
		if msg == "" {
			msg = "exchange rejected request"
		}
		return fmt.Sprintf("Bitget error %s: %s", e.Code, msg)
	}
	if e.HTTPStatus > 0 {
		return fmt.Sprintf("Bitget HTTP %d", e.HTTPStatus)
	}
	return "Bitget exchange rejected request"
}

func definiteExchangeRejection(err error) bool {
	var rejected *exchangeError
	if !errors.As(err, &rejected) {
		return false
	}
	if rejected.HTTPStatus >= 500 {
		return false
	}
	return rejected.Code != "" || (rejected.HTTPStatus >= 400 && rejected.HTTPStatus < 500)
}

type closedPositionRows []closedPosition

func (rows *closedPositionRows) UnmarshalJSON(data []byte) error {
	var list []closedPosition
	if len(data) > 0 && data[0] == '[' {
		if err := json.Unmarshal(data, &list); err != nil {
			return err
		}
		*rows = list
		return nil
	}
	var wrapper struct {
		List json.RawMessage `json:"list"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil {
		return err
	}
	if len(wrapper.List) == 0 || string(wrapper.List) == "null" {
		return errors.New("Bitget position history is missing list")
	}
	if err := json.Unmarshal(wrapper.List, &list); err != nil {
		return err
	}
	*rows = list
	return nil
}

type orderResponse struct {
	OrderID   string `json:"orderId"`
	ClientOID string `json:"clientOid"`
}

type planOrder struct {
	PlanType     string `json:"planType"`
	Symbol       string `json:"symbol"`
	Size         string `json:"size"`
	TriggerPrice string `json:"triggerPrice"`
}

type pendingPlans struct {
	EntrustedList []planOrder `json:"entrustedList"`
}

type api interface {
	Contract(context.Context, string) (contract, error)
	Ticker(context.Context, string) (ticker, error)
	Account(context.Context, string) (account, error)
	Positions(context.Context) ([]position, error)
	PendingTPSL(context.Context, string) ([]planOrder, error)
	TodayNetProfit(context.Context, time.Time) (float64, error)
	SetMarginMode(context.Context, string) error
	SetLeverage(context.Context, string, int, string) error
	PlaceMarketOrder(context.Context, map[string]string) (orderResponse, error)
	PlacePosStopLoss(context.Context, string, string, string) error
	PlacePartialTP(context.Context, string, string, string, string) error
	ClosePosition(context.Context, string, string) error
}

type Client struct {
	http       *http.Client
	baseURL    string
	key        string
	secret     string
	passphrase string
	live       bool
	now        func() time.Time
}

func NewClient(settings Settings) *Client {
	return &Client{
		http:       &http.Client{Timeout: 12 * time.Second},
		baseURL:    baseURL,
		key:        settings.APIKey,
		secret:     settings.APISecret,
		passphrase: settings.Passphrase,
		live:       settings.Live,
		now:        time.Now,
	}
}

func sign(secret, timestamp, method, path, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp + strings.ToUpper(method) + path + body))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (c *Client) request(ctx context.Context, method, path string, payload any, private bool, target any) error {
	body := ""
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("encode Bitget request: %w", err)
		}
		body = string(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, strings.NewReader(body))
	if err != nil {
		return fmt.Errorf("create Bitget request: %w", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if private {
		if c.key == "" || c.secret == "" || c.passphrase == "" {
			return errors.New("Bitget credentials are not configured")
		}
		timestamp := strconv.FormatInt(c.now().UnixMilli(), 10)
		req.Header.Set("ACCESS-KEY", c.key)
		req.Header.Set("ACCESS-SIGN", sign(c.secret, timestamp, method, path, body))
		req.Header.Set("ACCESS-TIMESTAMP", timestamp)
		req.Header.Set("ACCESS-PASSPHRASE", c.passphrase)
		if !c.live {
			req.Header.Set("paptrading", "1")
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("Bitget request failed: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if err != nil {
		return fmt.Errorf("read Bitget response: %w", err)
	}
	if len(data) > 2*1024*1024 {
		return errors.New("Bitget response too large")
	}
	var envelope struct {
		Code string          `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	parsed := json.Unmarshal(data, &envelope) == nil
	if resp.StatusCode != http.StatusOK {
		if parsed && (envelope.Code != "" || envelope.Msg != "") {
			return &exchangeError{HTTPStatus: resp.StatusCode, Code: envelope.Code, Msg: envelope.Msg}
		}
		return fmt.Errorf("Bitget HTTP %d", resp.StatusCode)
	}
	if !parsed {
		return errors.New("invalid Bitget response")
	}
	if envelope.Code != "00000" {
		return &exchangeError{HTTPStatus: resp.StatusCode, Code: envelope.Code, Msg: envelope.Msg}
	}
	if target == nil {
		return nil
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return errors.New("Bitget response missing data")
	}
	if err := json.Unmarshal(envelope.Data, target); err != nil {
		return errors.New("invalid Bitget response data")
	}
	return nil
}

func (c *Client) Contract(ctx context.Context, symbol string) (contract, error) {
	path := "/api/v2/mix/market/contracts?productType=" + productType + "&symbol=" + url.QueryEscape(symbol)
	var rows []contract
	if err := c.request(ctx, http.MethodGet, path, nil, false, &rows); err != nil {
		return contract{}, err
	}
	if len(rows) != 1 || rows[0].Symbol != symbol || rows[0].SymbolStatus != "normal" || rows[0].QuoteCoin != "USDT" {
		return contract{}, errors.New("Bitget contract is missing or not tradable")
	}
	places, err := strconv.Atoi(rows[0].PricePlace)
	step, stepErr := finiteNumber(rows[0].PriceEndStep)
	if err != nil || stepErr != nil || places < 0 || places > 12 || step <= 0 {
		return contract{}, errors.New("Bitget contract has invalid price precision")
	}
	rows[0].PriceEndStep = strconv.FormatFloat(step/math.Pow10(places), 'f', places, 64)
	return rows[0], nil
}

func (c *Client) Ticker(ctx context.Context, symbol string) (ticker, error) {
	path := "/api/v2/mix/market/ticker?productType=" + productType + "&symbol=" + url.QueryEscape(symbol)
	var rows []ticker
	if err := c.request(ctx, http.MethodGet, path, nil, false, &rows); err != nil {
		return ticker{}, err
	}
	if len(rows) != 1 || rows[0].Symbol != symbol {
		return ticker{}, errors.New("Bitget ticker is missing or mismatched")
	}
	return rows[0], nil
}

func (c *Client) Account(ctx context.Context, symbol string) (account, error) {
	path := "/api/v2/mix/account/account?symbol=" + url.QueryEscape(symbol) + "&productType=" + productType + "&marginCoin=USDT"
	var result account
	err := c.request(ctx, http.MethodGet, path, nil, true, &result)
	return result, err
}

func (c *Client) Positions(ctx context.Context) ([]position, error) {
	path := "/api/v2/mix/position/all-position?productType=" + productType + "&marginCoin=USDT"
	var rows []position
	err := c.request(ctx, http.MethodGet, path, nil, true, &rows)
	return rows, err
}

func (c *Client) TodayNetProfit(ctx context.Context, start time.Time) (float64, error) {
	path := "/api/v2/mix/position/history-position?productType=" + productType +
		"&startTime=" + strconv.FormatInt(start.UnixMilli(), 10) +
		"&endTime=" + strconv.FormatInt(c.now().UnixMilli(), 10) + "&limit=100"
	var rows closedPositionRows
	if err := c.request(ctx, http.MethodGet, path, nil, true, &rows); err != nil {
		return 0, err
	}
	if len(rows) >= 100 {
		return 0, errors.New("Bitget daily history exceeds safe evaluation limit")
	}
	var total float64
	for _, row := range rows {
		closedRaw := row.closeTime()
		if closedRaw == "" {
			return 0, errors.New("Bitget history row missing close time")
		}
		closedAt, err := strconv.ParseInt(closedRaw, 10, 64)
		if err != nil {
			return 0, errors.New("invalid Bitget history close time")
		}
		if closedAt < start.UnixMilli() {
			continue
		}
		value, err := finiteNumber(row.NetProfit)
		if err != nil {
			return 0, errors.New("Bitget history row missing net profit")
		}
		total += value
	}
	return total, nil
}

func (c *Client) SetMarginMode(ctx context.Context, symbol string) error {
	return c.request(ctx, http.MethodPost, "/api/v2/mix/account/set-margin-mode", map[string]string{
		"symbol": symbol, "productType": productType, "marginCoin": "USDT", "marginMode": "isolated",
	}, true, nil)
}

func (c *Client) SetLeverage(ctx context.Context, symbol string, leverage int, holdSide string) error {
	body := map[string]string{
		"symbol": symbol, "productType": productType, "marginCoin": "USDT", "leverage": strconv.Itoa(leverage),
	}
	if holdSide != "" {
		body["holdSide"] = holdSide
	}
	return c.request(ctx, http.MethodPost, "/api/v2/mix/account/set-leverage", body, true, nil)
}

func (c *Client) PlaceMarketOrder(ctx context.Context, order map[string]string) (orderResponse, error) {
	var result orderResponse
	err := c.request(ctx, http.MethodPost, "/api/v2/mix/order/place-order", order, true, &result)
	return result, err
}

func (c *Client) PlacePosStopLoss(ctx context.Context, symbol, holdSide, stopLoss string) error {
	return c.request(ctx, http.MethodPost, "/api/v2/mix/order/place-pos-tpsl", map[string]string{
		"marginCoin": "USDT", "productType": productType, "symbol": symbol, "holdSide": holdSide,
		"stopLossTriggerPrice": stopLoss, "stopLossTriggerType": "mark_price",
	}, true, nil)
}

func (c *Client) PlacePartialTP(ctx context.Context, symbol, holdSide, triggerPrice, size string) error {
	return c.request(ctx, http.MethodPost, "/api/v2/mix/order/place-tpsl-order", map[string]string{
		"marginCoin": "USDT", "productType": productType, "symbol": symbol, "holdSide": holdSide,
		"planType": "profit_plan", "triggerPrice": triggerPrice, "triggerType": "mark_price",
		"executePrice": "0", "size": size,
	}, true, nil)
}

func (c *Client) PendingTPSL(ctx context.Context, symbol string) ([]planOrder, error) {
	path := "/api/v2/mix/order/orders-plan-pending?planType=profit_loss&productType=" + productType +
		"&symbol=" + url.QueryEscape(symbol)
	var result pendingPlans
	if err := c.request(ctx, http.MethodGet, path, nil, true, &result); err != nil {
		return nil, err
	}
	return result.EntrustedList, nil
}

func (c *Client) ClosePosition(ctx context.Context, symbol, holdSide string) error {
	body := map[string]string{"symbol": symbol, "productType": productType}
	if holdSide != "" {
		body["holdSide"] = holdSide
	}
	var result closePositionsResult
	if err := c.request(ctx, http.MethodPost, "/api/v2/mix/order/close-positions", body, true, &result); err != nil {
		return err
	}
	if len(result.FailureList) > 0 {
		msg := result.FailureList[0].ErrorMsg
		if msg == "" {
			msg = "Bitget close position failed"
		}
		return errors.New(msg)
	}
	return nil
}

type Executor struct {
	api            api
	journal        Journal
	settings       Settings
	now            func() time.Time
	batchMu        sync.Mutex
	batchRisk      float64
	batchPositions int
	batchSymbols   map[string]bool
	fillWait       time.Duration
	fillRetries    int
}

func NewExecutor(settings Settings, journal Journal) (*Executor, error) {
	if settings.APIKey == "" || settings.APISecret == "" || settings.Passphrase == "" {
		return nil, errors.New("Bitget credentials are required")
	}
	if journal == nil {
		return nil, errors.New("Bitget execution journal is required")
	}
	if settings.RiskPercent <= 0 || settings.RiskPercent > 10 || settings.DailyLossLimit <= 0 ||
		settings.MaxLeverage < 1 || settings.MaxLeverage > 15 || settings.MaxOpenPositions < 1 || settings.MaxOpenPositions > 2 {
		return nil, errors.New("Bitget risk settings are outside supported safety limits")
	}
	return newExecutor(NewClient(settings), settings, journal), nil
}

func newExecutor(api api, settings Settings, journal Journal) *Executor {
	return &Executor{api: api, journal: journal, settings: settings, now: time.Now, fillWait: 500 * time.Millisecond, fillRetries: 5}
}

func (e *Executor) Execute(ctx context.Context, candidates []*analysisv3.Analysis) []Execution {
	e.batchMu.Lock()
	defer e.batchMu.Unlock()
	e.batchRisk = 0
	e.batchPositions = 0
	e.batchSymbols = map[string]bool{}
	results := make([]Execution, 0, len(candidates))
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			break
		}
		results = append(results, e.executeOne(ctx, candidate))
	}
	return results
}

func (e *Executor) executeOne(ctx context.Context, a *analysisv3.Analysis) Execution {
	result := Execution{Status: "rejected"}
	if e.api == nil || e.journal == nil || e.now == nil {
		result.Reason = "executor_unavailable"
		return result
	}
	if a == nil {
		result.Reason = "missing_analysis"
		return result
	}
	result.AnalysisID, result.Symbol = a.ID, a.Instrument.Symbol
	if (a.Signal != "LONG" && a.Signal != "SHORT") || a.Plan == nil || a.Plan.Signal != a.Signal || a.Plan.Entry <= 0 {
		result.Reason = "no_executable_trade_plan"
		return result
	}
	if a.Strength < analysisv3.MinExecuteStrength {
		result.Reason = "below_min_strength"
		return result
	}
	if a.AI.Status == "validated" && a.AI.Verdict == "reject" {
		result.Reason = "ai_rejected"
		return result
	}
	clientOID := stableClientOID(a)
	result.ClientOID = clientOID
	if e.batchSymbols[a.Instrument.Symbol] {
		result.Reason = "position_already_selected_in_scan"
		return result
	}

	contractInfo, err := e.api.Contract(ctx, a.Instrument.Symbol)
	if err != nil || contractInfo.Symbol != a.Instrument.Symbol {
		result.Reason = "contract_unavailable"
		return result
	}
	priceData, err := e.api.Ticker(ctx, a.Instrument.Symbol)
	if err != nil || priceData.Symbol != a.Instrument.Symbol {
		result.Reason = "ticker_unavailable"
		return result
	}
	quoteTime, timeErr := strconv.ParseInt(priceData.Timestamp, 10, 64)
	if timeErr != nil || quoteTime <= 0 || e.now().Sub(time.UnixMilli(quoteTime)) > 30*time.Second ||
		e.now().Before(time.UnixMilli(quoteTime).Add(-5*time.Second)) {
		result.Reason = "stale_execution_quote"
		return result
	}
	bid, bidErr := finiteNumber(priceData.Bid)
	ask, askErr := finiteNumber(priceData.Ask)
	if bidErr != nil || askErr != nil || bid <= 0 || ask < bid {
		result.Reason = "invalid_execution_price"
		return result
	}
	price := ask
	if a.Signal == "SHORT" {
		price = bid
	}
	if price <= 0 {
		result.Reason = "invalid_execution_price"
		return result
	}
	if math.Abs(price-a.Plan.Entry)/a.Plan.Entry > maxPriceDrift {
		result.Reason = "execution_price_drift"
		return result
	}
	positions, err := e.api.Positions(ctx)
	if err != nil {
		result.Reason = "positions_unavailable"
		return result
	}
	active := make([]position, 0, len(positions))
	for _, p := range positions {
		size, parseErr := finiteNumber(p.Total)
		if parseErr != nil {
			result.Reason = "invalid_open_position_data"
			return result
		}
		if size > 0 {
			active = append(active, p)
			if p.Symbol == a.Instrument.Symbol {
				result.Reason = "position_already_open"
				return result
			}
		}
	}
	if len(active)+e.batchPositions >= e.settings.MaxOpenPositions {
		result.Reason = "max_open_positions_reached"
		return result
	}

	acc, err := e.api.Account(ctx, a.Instrument.Symbol)
	if err != nil {
		result.Reason = "account_unavailable"
		return result
	}
	equity, err := finiteNumber(acc.Equity)
	if err != nil || equity <= 0 {
		result.Reason = "invalid_account_equity"
		return result
	}
	available, err := isolatedAvailable(acc)
	if err != nil || available <= 0 {
		result.Reason = "invalid_available_balance"
		return result
	}
	positionMode := positionModeOf(acc)
	if positionMode == "" {
		result.Reason = "unsupported_or_unknown_position_mode"
		return result
	}
	start := time.Date(e.now().UTC().Year(), e.now().UTC().Month(), e.now().UTC().Day(), 0, 0, 0, 0, time.UTC)
	netProfit, err := e.api.TodayNetProfit(ctx, start)
	if err != nil {
		result.Reason = "daily_pnl_unavailable"
		return result
	}
	openRisk := 0.0
	for _, p := range active {
		qty, qtyErr := finiteNumber(p.Total)
		entry, entryErr := finiteNumber(p.OpenPrice)
		stop, stopErr := finiteNumber(p.StopLoss)
		if qtyErr != nil || entryErr != nil || stopErr != nil || stop <= 0 {
			result.Reason = "open_position_missing_stop_loss"
			return result
		}
		openRisk += qty * (math.Abs(entry-stop) + entry*feeReserve)
	}
	remainingDailyRisk := e.settings.DailyLossLimit + netProfit - openRisk - e.batchRisk
	if remainingDailyRisk <= 0 {
		result.Reason = "daily_loss_limit_reached"
		return result
	}
	riskBudget := math.Min(equity*e.settings.RiskPercent/100, remainingDailyRisk)
	if riskBudget <= 0 {
		result.Reason = "risk_budget_exhausted"
		return result
	}

	entry := price
	tickSize, tickErr := finiteNumber(contractInfo.PriceEndStep)
	if tickErr != nil || tickSize <= 0 {
		result.Reason = "invalid_contract_limits"
		return result
	}
	stop, err := roundPrice(a.Plan.StopLoss, tickSize, a.Signal == "LONG")
	if err != nil {
		result.Reason = "invalid_stop_loss"
		return result
	}
	if (a.Signal == "LONG" && stop >= entry) || (a.Signal == "SHORT" && stop <= entry) {
		result.Reason = "invalid_stop_loss"
		return result
	}
	perUnitRisk := math.Abs(entry-stop) + entry*feeReserve
	sizeStep, stepErr := finiteNumber(contractInfo.SizeStep)
	minSize, minSizeErr := finiteNumber(contractInfo.MinSize)
	maxLeverage, leverageErr := strconv.Atoi(contractInfo.MaxLeverage)
	if stepErr != nil || minSizeErr != nil || leverageErr != nil || sizeStep <= 0 || minSize <= 0 || maxLeverage < 1 {
		result.Reason = "invalid_contract_limits"
		return result
	}
	leverage := min(e.settings.MaxLeverage, maxLeverage)
	notionalMinimum, err := finiteNumber(contractInfo.MinNotional)
	if err != nil || notionalMinimum <= 0 {
		result.Reason = "invalid_contract_limits"
		return result
	}
	rawSize := riskBudget / perUnitRisk
	size := math.Floor((rawSize+1e-12)/sizeStep) * sizeStep
	minExchangeSize := minSize
	if minNotionalSize := math.Ceil((notionalMinimum/entry-1e-12)/sizeStep) * sizeStep; minNotionalSize > minExchangeSize {
		minExchangeSize = minNotionalSize
	}
	bumpedToExchangeMinimum := false
	if size < minExchangeSize {
		size = minExchangeSize
		bumpedToExchangeMinimum = true
	}
	if size <= 0 || size*entry > equity*float64(leverage) {
		result.Reason = "size_below_minimum_or_leverage_limit"
		return result
	}
	riskCap := riskBudget
	if bumpedToExchangeMinimum {
		riskCap = remainingDailyRisk
	}
	if size*perUnitRisk > riskCap*(1+1e-9) || size*entry/float64(leverage) > available {
		if bumpedToExchangeMinimum && size*perUnitRisk > remainingDailyRisk*(1+1e-9) {
			result.Reason = "below_exchange_minimum_notional"
			return result
		}
		result.Reason = "position_exceeds_risk_or_available_margin"
		return result
	}
	if size*entry < notionalMinimum {
		result.Reason = "below_exchange_minimum_notional"
		return result
	}
	var targetTexts [3]string
	previousTarget := entry
	for i, rawTarget := range a.Plan.Targets {
		takeProfit, roundErr := roundPrice(rawTarget, tickSize, a.Signal == "LONG")
		if roundErr != nil {
			result.Reason = "invalid_take_profit"
			return result
		}
		if (a.Signal == "LONG" && takeProfit <= previousTarget) || (a.Signal == "SHORT" && takeProfit >= previousTarget) {
			result.Reason = "invalid_take_profit"
			return result
		}
		targetTexts[i], err = formatStep(takeProfit, contractInfo.PriceEndStep)
		if err != nil {
			result.Reason = "invalid_take_profit"
			return result
		}
		previousTarget = takeProfit
	}
	sizeText, err := formatStep(size, contractInfo.SizeStep)
	if err != nil {
		result.Reason = "invalid_order_size"
		return result
	}
	stopText, err := formatStep(stop, contractInfo.PriceEndStep)
	if err != nil {
		result.Reason = "invalid_stop_loss"
		return result
	}

	if !strings.EqualFold(strings.TrimSpace(acc.MarginMode), "isolated") {
		if err := e.api.SetMarginMode(ctx, a.Instrument.Symbol); err != nil {
			refreshed, accErr := e.api.Account(ctx, a.Instrument.Symbol)
			if accErr != nil || !strings.EqualFold(strings.TrimSpace(refreshed.MarginMode), "isolated") {
				result.Reason = "isolated_margin_setup_failed"
				return result
			}
		}
	}
	holdSide := ""
	if positionMode == "hedge" {
		holdSide = "long"
		if a.Signal == "SHORT" {
			holdSide = "short"
		}
	}
	if err := e.api.SetLeverage(ctx, a.Instrument.Symbol, leverage, holdSide); err != nil {
		result.Reason = "leverage_setup_failed"
		return result
	}
	side := "buy"
	if a.Signal == "SHORT" {
		side = "sell"
	}
	order := map[string]string{
		"symbol": a.Instrument.Symbol, "productType": productType, "marginMode": "isolated",
		"marginCoin": "USDT", "size": sizeText, "side": side, "orderType": "market",
		"force": "gtc", "clientOid": clientOID,
		"presetStopLossPrice": stopText,
	}
	if positionMode == "hedge" {
		order["tradeSide"] = "open"
	}
	record := ExecutionRecord{ClientOID: clientOID, AnalysisID: a.ID, Symbol: a.Instrument.Symbol, Status: "submitting"}
	reserved, err := e.journal.Reserve(ctx, record)
	if err != nil {
		result.Status, result.Reason = "rejected", "execution_journal_unavailable"
		return result
	}
	if !reserved {
		result.Status, result.Reason = "duplicate", "analysis_already_processed"
		return result
	}
	e.batchRisk += size * perUnitRisk
	e.batchPositions++
	e.batchSymbols[a.Instrument.Symbol] = true
	orderResult, err := e.api.PlaceMarketOrder(ctx, order)
	if err != nil {
		if definiteExchangeRejection(err) {
			result.Status, result.Reason = "rejected", "order_rejected:"+err.Error()
			record.Status = "rejected"
			if updateErr := e.journal.Update(ctx, record); updateErr != nil {
				result.Reason = "order_rejected_and_journal_update_failed"
			}
			return result
		}
		return e.settleFill(ctx, result, record, a, size, positionMode, stopText, targetTexts, contractInfo.SizeStep, "unknown", "order_submission_uncertain")
	}
	if orderResult.OrderID == "" {
		return e.settleFill(ctx, result, record, a, size, positionMode, stopText, targetTexts, contractInfo.SizeStep, "unknown", "order_confirmation_missing")
	}
	result.OrderID = orderResult.OrderID
	record.ExchangeOrderID = orderResult.OrderID
	return e.settleFill(ctx, result, record, a, size, positionMode, stopText, targetTexts, contractInfo.SizeStep, "submitted", "")
}

func (e *Executor) settleFill(ctx context.Context, result Execution, record ExecutionRecord, a *analysisv3.Analysis, size float64, positionMode, stopText string, targetTexts [3]string, sizeStep, status, reason string) Execution {
	pos, found, inspectErr := e.waitForFill(ctx, a.Instrument.Symbol, a.Signal, size)
	if inspectErr != nil {
		result.Status, result.Reason = "unknown", "fill_verification_unavailable"
		record.Status = "unknown"
		_ = e.journal.Update(ctx, record)
		return result
	}
	if !found {
		if status == "submitted" {
			result.Status, result.Reason = "rejected", "fill_not_found"
			record.Status = "rejected"
		} else {
			result.Status, result.Reason = status, reason
			record.Status = status
		}
		_ = e.journal.Update(ctx, record)
		return result
	}
	if fillMismatch(pos, a.Signal, size) != "" {
		return e.closeUnprotected(ctx, result, record, a, positionMode, pos)
	}
	attachErr := e.attachProtection(ctx, a, positionMode, pos, stopText, targetTexts, size, sizeStep)
	checked, stillOpen, protected, rereadErr := e.waitForProtection(ctx, a.Instrument.Symbol, a.Signal, size, targetTexts, sizeStep)
	if rereadErr != nil {
		result.Status, result.Reason = "unknown", "fill_verification_unavailable"
		record.Status = "unknown"
		_ = e.journal.Update(ctx, record)
		return result
	}
	if stillOpen && fillMismatch(checked, a.Signal, size) != "" {
		return e.closeUnprotected(ctx, result, record, a, positionMode, checked)
	}
	if attachErr != nil && !protected {
		if !stillOpen {
			result.Status, result.Reason = "unknown", "fill_verification_unavailable"
			record.Status = "unknown"
			_ = e.journal.Update(ctx, record)
			return result
		}
		return e.closeUnprotected(ctx, result, record, a, positionMode, checked)
	}
	if !protected {
		if !stillOpen {
			result.Status, result.Reason = "unknown", "fill_verification_unavailable"
			record.Status = "unknown"
			_ = e.journal.Update(ctx, record)
			return result
		}
		return e.closeUnprotected(ctx, result, record, a, positionMode, checked)
	}
	result.Status = "submitted"
	if reason != "" && status != "submitted" {
		result.Reason = reason
	}
	record.Status = "submitted"
	if err := e.journal.Update(ctx, record); err != nil {
		result.Status, result.Reason = "unknown", "order_submitted_journal_update_failed"
	}
	return result
}

func (e *Executor) waitForFill(ctx context.Context, symbol, signal string, size float64) (position, bool, error) {
	retries := e.fillRetries
	if retries < 1 {
		retries = 1
	}
	var last position
	found := false
	var lastErr error
	for i := 0; i < retries; i++ {
		e.wait(ctx)
		pos, ok, err := e.findOpenPosition(ctx, symbol)
		if err != nil {
			lastErr = err
			continue
		}
		lastErr = nil
		if !ok {
			continue
		}
		last, found = pos, true
		if fillMismatch(pos, signal, size) == "" {
			return pos, true, nil
		}
	}
	if found {
		return last, true, nil
	}
	if lastErr != nil {
		return position{}, false, lastErr
	}
	return position{}, false, nil
}

func (e *Executor) waitForProtection(ctx context.Context, symbol, signal string, size float64, targetTexts [3]string, sizeStep string) (position, bool, bool, error) {
	retries := e.fillRetries
	if retries < 1 {
		retries = 1
	}
	var last position
	found := false
	for i := 0; i < retries; i++ {
		e.wait(ctx)
		pos, ok, err := e.findOpenPosition(ctx, symbol)
		if err != nil {
			return position{}, false, false, err
		}
		if !ok {
			continue
		}
		last, found = pos, true
		if fillMismatch(pos, signal, size) != "" {
			continue
		}
		ready, readyErr := e.stagedProtectionReady(ctx, symbol, pos, true, targetTexts, size, sizeStep)
		if readyErr != nil {
			return pos, true, false, readyErr
		}
		if ready {
			return pos, true, true, nil
		}
	}
	return last, found, false, nil
}

func (e *Executor) attachProtection(ctx context.Context, a *analysisv3.Analysis, positionMode string, pos position, stopText string, targetTexts [3]string, size float64, sizeStep string) error {
	holdSide := tpslHoldSide(positionMode, a.Signal)
	if !positionHasStop(pos) {
		if err := e.api.PlacePosStopLoss(ctx, a.Instrument.Symbol, holdSide, stopText); err != nil {
			return err
		}
	}
	step, err := finiteNumber(sizeStep)
	if err != nil || step <= 0 {
		return errors.New("invalid size step")
	}
	splits := splitTakeProfitSizes(size, step)
	existing, pendingErr := e.api.PendingTPSL(ctx, a.Instrument.Symbol)
	if pendingErr != nil {
		return pendingErr
	}
	for i, split := range splits {
		splitText, formatErr := formatStep(split, sizeStep)
		if formatErr != nil {
			return formatErr
		}
		if partialTPExists(existing, a.Instrument.Symbol, targetTexts[i], splitText) {
			continue
		}
		if err := e.api.PlacePartialTP(ctx, a.Instrument.Symbol, holdSide, targetTexts[i], splitText); err != nil {
			return err
		}
	}
	return nil
}

func (e *Executor) stagedProtectionReady(ctx context.Context, symbol string, pos position, found bool, targetTexts [3]string, size float64, sizeStep string) (bool, error) {
	if !found || !positionHasStop(pos) {
		return false, nil
	}
	step, err := finiteNumber(sizeStep)
	if err != nil || step <= 0 {
		return false, err
	}
	plans, err := e.api.PendingTPSL(ctx, symbol)
	if err != nil {
		return false, err
	}
	for i, split := range splitTakeProfitSizes(size, step) {
		splitText, formatErr := formatStep(split, sizeStep)
		if formatErr != nil {
			return false, formatErr
		}
		if !partialTPExists(plans, symbol, targetTexts[i], splitText) {
			return false, nil
		}
	}
	return true, nil
}

func (e *Executor) wait(ctx context.Context) {
	if e.fillWait <= 0 {
		return
	}
	timer := time.NewTimer(e.fillWait)
	select {
	case <-ctx.Done():
		timer.Stop()
	case <-timer.C:
	}
}

func tpslHoldSide(positionMode, signal string) string {
	if positionMode == "hedge" {
		if signal == "SHORT" {
			return "short"
		}
		return "long"
	}
	if signal == "SHORT" {
		return "sell"
	}
	return "buy"
}

func (e *Executor) findOpenPosition(ctx context.Context, symbol string) (position, bool, error) {
	positions, err := e.api.Positions(ctx)
	if err != nil {
		return position{}, false, err
	}
	for _, p := range positions {
		if p.Symbol != symbol {
			continue
		}
		size, parseErr := finiteNumber(p.Total)
		if parseErr != nil {
			return position{}, false, parseErr
		}
		if size > 0 {
			return p, true, nil
		}
	}
	return position{}, false, nil
}

func fillMismatch(pos position, signal string, size float64) string {
	got, err := finiteNumber(pos.Total)
	if err != nil || got <= 0 {
		return "fill_size_mismatch"
	}
	if math.Abs(got-size) > math.Max(size*0.02, 1e-8) {
		return "fill_size_mismatch"
	}
	want := "long"
	if signal == "SHORT" {
		want = "short"
	}
	side := strings.ToLower(strings.TrimSpace(pos.HoldSide))
	if side != "" && side != want {
		return "fill_side_mismatch"
	}
	return ""
}

func positionHasStop(pos position) bool {
	stop, err := finiteNumber(pos.StopLoss)
	return err == nil && stop > 0
}

func splitTakeProfitSizes(size, step float64) []float64 {
	if size <= 0 || step <= 0 {
		return nil
	}
	lots := int(math.Round(size / step))
	if lots < 1 {
		return nil
	}
	n := 3
	if lots < 3 {
		n = lots
	}
	base, rem := lots/n, lots%n
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		qty := base
		if i >= n-rem {
			qty++
		}
		out[i] = float64(qty) * step
	}
	return out
}

func partialTPExists(plans []planOrder, symbol, trigger, size string) bool {
	wantTrigger, triggerErr := finiteNumber(trigger)
	wantSize, sizeErr := finiteNumber(size)
	if triggerErr != nil || sizeErr != nil {
		return false
	}
	for _, plan := range plans {
		if !strings.EqualFold(plan.Symbol, symbol) || plan.PlanType != "profit_plan" {
			continue
		}
		gotTrigger, err1 := finiteNumber(plan.TriggerPrice)
		gotSize, err2 := finiteNumber(plan.Size)
		if err1 == nil && err2 == nil && math.Abs(gotTrigger-wantTrigger) <= 1e-8 && math.Abs(gotSize-wantSize) <= 1e-8 {
			return true
		}
	}
	return false
}

func (e *Executor) closeUnprotected(ctx context.Context, result Execution, record ExecutionRecord, a *analysisv3.Analysis, positionMode string, pos position) Execution {
	holdSide := ""
	if positionMode == "hedge" {
		holdSide = strings.ToLower(strings.TrimSpace(pos.HoldSide))
		if holdSide == "" {
			holdSide = "long"
			if a.Signal == "SHORT" {
				holdSide = "short"
			}
		}
	}
	if err := e.api.ClosePosition(ctx, a.Instrument.Symbol, holdSide); err != nil {
		result.Status, result.Reason = "close_failed", "unprotected_or_mismatched_fill"
		record.Status = "close_failed"
		_ = e.journal.Update(ctx, record)
		return result
	}
	result.Status, result.Reason = "closed_unprotected", "unprotected_or_mismatched_fill"
	record.Status = "closed_unprotected"
	_ = e.journal.Update(ctx, record)
	return result
}

func roundPrice(value, tick float64, roundDown bool) (float64, error) {
	if value <= 0 || tick <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, errors.New("invalid price")
	}
	units := value / tick
	if roundDown {
		units = math.Floor(units + 1e-10)
	} else {
		units = math.Ceil(units - 1e-10)
	}
	rounded := units * tick
	if rounded <= 0 || math.IsNaN(rounded) || math.IsInf(rounded, 0) {
		return 0, errors.New("invalid rounded price")
	}
	return rounded, nil
}

func stableClientOID(a *analysisv3.Analysis) string {
	digest := sha256.Sum256([]byte(a.ID + "|" + a.Instrument.Symbol + "|" + a.Timeframe + "|" + a.AsOf.UTC().Format(time.RFC3339Nano)))
	return "ta-" + fmt.Sprintf("%x", digest[:14])
}

func isolatedAvailable(acc account) (float64, error) {
	raw := strings.TrimSpace(acc.IsolatedMaxAvailable)
	if raw == "" {
		raw = acc.Available
	}
	return finiteNumber(raw)
}

func positionModeOf(acc account) string {
	switch strings.ToLower(strings.TrimSpace(acc.PosMode)) {
	case "one_way_mode":
		return "one_way"
	case "hedge_mode":
		return "hedge"
	}
	switch strings.ToLower(strings.TrimSpace(acc.HoldMode)) {
	case "single_hold", "one_way_mode":
		return "one_way"
	case "double_hold", "hedge_mode":
		return "hedge"
	}
	return ""
}

func finiteNumber(raw string) (float64, error) {
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, errors.New("invalid number")
	}
	return value, nil
}

func formatStep(value float64, step string) (string, error) {
	stepValue, err := finiteNumber(step)
	if err != nil || stepValue <= 0 || value <= 0 {
		return "", errors.New("invalid precision")
	}
	places := 0
	for places < 12 && math.Abs(stepValue-math.Round(stepValue*math.Pow10(places))/math.Pow10(places)) > 1e-10 {
		places++
	}
	return strconv.FormatFloat(value, 'f', places, 64), nil
}

func (c *Client) setHTTP(client *http.Client, root string, now func() time.Time) {
	c.http, c.baseURL, c.now = client, root, now
}
