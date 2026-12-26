package analysisv3

import (
	"math"
	"sort"
	"time"

	"api-trade/models"
)

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

const (
	v2CandleLimit = 100
	v2MinCandles  = 60
)

// ClosedCandles keeps the V2 analysis window: the latest 100 candles, including
// the still-running candle, and at least 60 bars so newer listings can score.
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
		if c.OpenTime > boundary {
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
	if len(closed) > v2CandleLimit {
		closed = closed[len(closed)-v2CandleLimit:]
	}
	q.CandleCount = len(closed)
	if len(closed) == 0 {
		q.Status = "missing"
		q.Reasons = append(q.Reasons, "missing_candles")
		return nil, q
	}
	last := closed[len(closed)-1]
	// The running candle's scheduled close is still in the future. Report the
	// last completed boundary so validators do not treat the snapshot as ahead of as_of.
	lastCloseMs := last.CloseTime
	if last.OpenTime == boundary {
		lastCloseMs = boundary
	}
	lastClose := time.UnixMilli(lastCloseMs).UTC()
	q.LastClose = &lastClose
	if last.OpenTime != boundary && last.CloseTime != boundary {
		return bad("stale_candles")
	}
	if len(closed) < v2MinCandles {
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
