package services

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"api-trade/models"
	"api-trade/services/analysisv3"
)

type BitgetFuturesMarketService struct {
	market analysisv3.Market
}

func NewBitgetFuturesMarketService() *BitgetFuturesMarketService {
	return newBitgetFuturesMarketService(analysisv3.NewBitget())
}

func newBitgetFuturesMarketService(market analysisv3.Market) *BitgetFuturesMarketService {
	return &BitgetFuturesMarketService{market: market}
}

func (s *BitgetFuturesMarketService) bitgetTicker(symbol string) (analysisv3.Ticker, error) {
	instrument, err := s.market.Instrument(context.Background(), symbol)
	if err != nil {
		return analysisv3.Ticker{}, err
	}
	return s.market.Ticker(context.Background(), instrument.Symbol)
}

func (s *BitgetFuturesMarketService) GetTicker(symbol string) (*models.TickerData, error) {
	ticker, err := s.bitgetTicker(symbol)
	if err != nil {
		return nil, err
	}
	if ticker.Last <= 0 || ticker.Volume24h <= 0 || ticker.Change24h == nil ||
		ticker.High24h == nil || ticker.Low24h == nil || ticker.BaseVolume24h == nil {
		return nil, errors.New("Bitget ticker is missing required 24h market data")
	}
	return &models.TickerData{
		Symbol:             ticker.Symbol,
		PriceChange:        strconv.FormatFloat(ticker.Last*(*ticker.Change24h), 'f', -1, 64),
		PriceChangePercent: strconv.FormatFloat(*ticker.Change24h*100, 'f', 4, 64),
		LastPrice:          strconv.FormatFloat(ticker.Last, 'f', -1, 64),
		HighPrice:          strconv.FormatFloat(*ticker.High24h, 'f', -1, 64),
		LowPrice:           strconv.FormatFloat(*ticker.Low24h, 'f', -1, 64),
		Volume:             strconv.FormatFloat(*ticker.BaseVolume24h, 'f', -1, 64),
		QuoteVolume:        strconv.FormatFloat(ticker.Volume24h, 'f', -1, 64),
	}, nil
}

func (s *BitgetFuturesMarketService) GetKlines(symbol, interval string, limit int) ([]models.KlineData, error) {
	timeframe := strings.ToLower(strings.TrimSpace(interval))
	switch timeframe {
	case "60m":
		timeframe = "1h"
	case "240m":
		timeframe = "4h"
	}
	if _, ok := analysisv3.Duration(timeframe); !ok {
		return nil, fmt.Errorf("unsupported Bitget timeframe %q; supported: 15m, 1h, 4h, 1d", interval)
	}
	instrument, err := s.market.Instrument(context.Background(), symbol)
	if err != nil {
		return nil, err
	}
	rows, err := s.market.Candles(context.Background(), instrument.Symbol, timeframe, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("no Bitget candles for %s %s", instrument.Symbol, timeframe)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].OpenTime < rows[j].OpenTime })
	if limit <= 0 {
		limit = 100
	}
	if limit > len(rows) {
		limit = len(rows)
	}
	return rows[len(rows)-limit:], nil
}

func (s *BitgetFuturesMarketService) GetFundingRate(symbol string) (float64, error) {
	ticker, err := s.bitgetTicker(symbol)
	if err != nil {
		return 0, err
	}
	if ticker.Funding == nil {
		return 0, errors.New("Bitget ticker has no valid funding rate")
	}
	return *ticker.Funding, nil
}

var _ V2MarketService = (*BitgetFuturesMarketService)(nil)
