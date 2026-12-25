package analysisv3

import (
	"math"
	"sort"
	"time"

	"api-trade/models"
)

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// ClosedCandles validates against the last boundary at the fixed analysis time.
// Identical duplicates are collapsed; conflicting duplicates are rejected.
func ClosedCandles(input []models.KlineData, tf string, asOf time.Time) ([]models.KlineData, Quality) {
	q := Quality{Status: "valid", Reasons: []string{}}
	bad := func(code string) ([]models.KlineData, Quality) {
		q.Status = "invalid"
		q.Reasons = append(q.Reasons, code)
		return nil, q
	}
	d, ok := Duration(tf)
	if !ok {
		return bad("invalid_timeframe")
	}
	step := d.Milliseconds()
	boundary := asOf.UnixMilli() / step * step
	rows := append([]models.KlineData(nil), input...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].OpenTime < rows[j].OpenTime })
	closed := make([]models.KlineData, 0, len(rows))
	for _, c := range rows {
		if c.OpenTime >= boundary {
			continue
		}
		if c.OpenTime <= 0 || c.OpenTime%step != 0 || c.CloseTime != c.OpenTime+step {
			return bad("invalid_candle_time")
		}
		if !finite(c.Open) || !finite(c.High) || !finite(c.Low) || !finite(c.Close) || !finite(c.Volume) || c.Open <= 0 || c.Low <= 0 || c.Close <= 0 || c.High < math.Max(c.Open, c.Close) || c.Low > math.Min(c.Open, c.Close) || c.Volume < 0 {
			return bad("invalid_ohlcv")
		}
		if len(closed) > 0 {
			last := closed[len(closed)-1]
			if last.OpenTime == c.OpenTime {
				if last != c {
					return bad("conflicting_duplicate")
				}
				continue
			}
			if c.OpenTime != last.CloseTime {
				return bad("candle_gap")
			}
		}
		closed = append(closed, c)
	}
	if len(closed) > 200 {
		closed = closed[len(closed)-200:]
	}
	q.CandleCount = len(closed)
	if len(closed) == 0 {
		q.Status = "missing"
		q.Reasons = append(q.Reasons, "missing_candles")
		return nil, q
	}
	lastClose := time.UnixMilli(closed[len(closed)-1].CloseTime).UTC()
	q.LastClose = &lastClose
	if lastClose.UnixMilli() != boundary {
		return bad("stale_candles")
	}
	if len(closed) < 100 {
		return bad("insufficient_candles")
	}
	volume := 0.0
	for _, c := range closed {
		volume += c.Volume
	}
	if volume == 0 {
		return bad("zero_candle_volume")
	}
	return closed, q
}
