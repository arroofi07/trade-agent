package services

import (
	"context"
	"strings"
	"testing"
	"time"

	"api-trade/models"
	"api-trade/services/analysisv3"
)

type fakeBitgetAnalysisMarket struct {
	ticker  analysisv3.Ticker
	candles []models.KlineData
}

func (m fakeBitgetAnalysisMarket) Instrument(_ context.Context, symbol string) (analysisv3.Instrument, error) {
	symbol = strings.ToUpper(strings.NewReplacer("/", "", "-", "").Replace(symbol))
	return analysisv3.Instrument{
		Exchange: "bitget", MarketType: "linear_perpetual", Symbol: symbol,
		QuoteCurrency: "USDT", SettleCurrency: "USDT", TickSize: "0.1",
	}, nil
}

func (m fakeBitgetAnalysisMarket) Ticker(_ context.Context, symbol string) (analysisv3.Ticker, error) {
	ticker := m.ticker
	ticker.Symbol = symbol
	return ticker, nil
}

func (m fakeBitgetAnalysisMarket) Candles(context.Context, string, string, time.Time) ([]models.KlineData, error) {
	return append([]models.KlineData(nil), m.candles...), nil
}

func (fakeBitgetAnalysisMarket) Universe(context.Context, int, string) ([]string, error) {
	return nil, nil
}

func TestBitgetFuturesMarketServiceMapsTickerAndFunding(t *testing.T) {
	change, high, low, baseVolume, funding := -0.025, 110.0, 90.0, 12.0, 0.0001
	service := newBitgetFuturesMarketService(fakeBitgetAnalysisMarket{ticker: analysisv3.Ticker{
		Last: 102.5, Volume24h: 1250000, Change24h: &change, High24h: &high,
		Low24h: &low, BaseVolume24h: &baseVolume, Funding: &funding,
	}})
	ticker, err := service.GetTicker("idol-usdt")
	if err != nil {
		t.Fatal(err)
	}
	if ticker.Symbol != "IDOLUSDT" || ticker.LastPrice != "102.5" ||
		ticker.PriceChangePercent != "-2.5000" || ticker.HighPrice != "110" ||
		ticker.LowPrice != "90" || ticker.Volume != "12" || ticker.QuoteVolume != "1250000" {
		t.Fatalf("unexpected Bitget ticker mapping: %+v", ticker)
	}
	rate, err := service.GetFundingRate("IDOLUSDT")
	if err != nil || rate != funding {
		t.Fatalf("funding=%v err=%v", rate, err)
	}
}

func TestBitgetFuturesMarketServiceSortsAndLimitsCandles(t *testing.T) {
	candles := []models.KlineData{
		{OpenTime: 3, Close: 3},
		{OpenTime: 1, Close: 1},
		{OpenTime: 2, Close: 2},
	}
	service := newBitgetFuturesMarketService(fakeBitgetAnalysisMarket{candles: candles})
	rows, err := service.GetKlines("IDOLUSDT", "1H", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].OpenTime != 2 || rows[1].OpenTime != 3 {
		t.Fatalf("unexpected candles: %+v", rows)
	}
	if _, err := service.GetKlines("IDOLUSDT", "5m", 100); err == nil {
		t.Fatal("unsupported timeframe was accepted")
	}
}

func TestBitgetFuturesMarketServiceRejectsMissingTickerFields(t *testing.T) {
	service := newBitgetFuturesMarketService(fakeBitgetAnalysisMarket{ticker: analysisv3.Ticker{Last: 100}})
	if _, err := service.GetTicker("IDOLUSDT"); err == nil {
		t.Fatal("incomplete Bitget ticker accepted")
	}
	if _, err := service.GetFundingRate("IDOLUSDT"); err == nil {
		t.Fatal("missing funding rate accepted")
	}
}
