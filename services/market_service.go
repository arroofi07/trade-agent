package services

import "api-trade/models"

type CandleService interface {
	GetKlines(symbol, interval string, limit int) ([]models.KlineData, error)
}

// MarketService adalah interface yang diimplementasikan oleh provider exchange / agregator.
// Gunakan interface ini di handler agar mudah swap provider.
type MarketService interface {
	GetTicker(symbol string) (*models.TickerData, error)
	CandleService
	GetTrending(limit int) ([]models.TrendingCoin, error)
}

type V2MarketService interface {
	GetTicker(symbol string) (*models.TickerData, error)
	CandleService
	GetFundingRate(symbol string) (float64, error)
}

// Compile-time check: pastikan semua service mengimplementasikan interface
var _ MarketService = (*BinanceService)(nil)
var _ MarketService = (*CoinGeckoService)(nil)
var _ MarketService = (*BybitService)(nil)
var _ MarketService = (*IndodaxService)(nil)
