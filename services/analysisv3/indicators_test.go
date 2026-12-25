package analysisv3

import (
	"api-trade/models"
	"math"
	"testing"
)

func closeTo(t *testing.T, name string, got, want, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance || !finite(got) {
		t.Fatalf("%s got %.15g, want %.15g", name, got, want)
	}
}

// The linear-series oracle is analytic, independent of production calculations.
func TestIndicatorsAnalyticLinearSeries(t *testing.T) {
	for _, scale := range []float64{1, 1e-8} {
		rows := make([]models.KlineData, 100)
		for i := range rows {
			p := float64(i+1) * scale
			rows[i] = models.KlineData{Open: p, High: p + scale, Low: p - scale, Close: p, Volume: 100}
		}
		got, err := NewIndicatorService().Calculate(rows)
		if err != nil {
			t.Fatal(err)
		}
		for name, pair := range map[string][2]float64{"sma20": {got.SMA20, 90.5 * scale}, "sma50": {got.SMA50, 75.5 * scale}, "ema9": {got.EMA9, 96 * scale}, "ema21": {got.EMA21, 90 * scale}, "macd": {got.MACD, 7 * scale}, "macd_signal": {got.MACDSignal, 7 * scale}, "atr": {got.ATR, 2 * scale}, "vwap": {got.VWAP, 50.5 * scale}, "bb_upper": {got.BBUpper, (90.5 + 2*math.Sqrt(399.0/12)) * scale}} {
			closeTo(t, name, pair[0], pair[1], 1e-10*scale)
		}
		closeTo(t, "rsi", got.RSI14, 100, 1e-10)
		closeTo(t, "adx", got.ADX, 100, 1e-10)
		closeTo(t, "obv", got.OBV, 9900, 1e-10)
		if got.ATR == 0 || got.MACD == 0 {
			t.Fatal("tiny prices lost precision")
		}
	}
}

func TestFlatRSIAndStoch(t *testing.T) {
	data := make([]float64, 100)
	for i := range data {
		data[i] = 0.00000001
	}
	s := NewIndicatorService()
	r, err := s.RSI(data, 14)
	if err != nil || r != 50 {
		t.Fatalf("RSI %v %v", r, err)
	}
	rs, _ := s.RSISlice(data, 14)
	k, d := s.StochRSI(rs, 14, 14, 3, 3)
	if k != 50 || d != 50 {
		t.Fatalf("flat stochastic %v %v", k, d)
	}
}

func TestStochRSIIndependentFixture(t *testing.T) {
	rsi := append(make([]float64, 14), []float64{0, 10, 20, 30, 40, 50, 60, 70, 80, 90, 100, 80, 60, 40, 20, 0, 20, 40, 60, 80, 100}...)
	k, d := NewIndicatorService().StochRSI(rsi, 14, 14, 3, 3)
	closeTo(t, "K", k, 80, 1e-10)
	closeTo(t, "D", d, 60, 1e-10)
}

func TestPatternScoresAndContext(t *testing.T) {
	q := NewQuantService()
	for _, tt := range []struct {
		patterns []string
		want     int
	}{{nil, 5}, {[]string{"BullishEngulfing"}, 9}, {[]string{"Hammer"}, 7}, {[]string{"BearishEngulfing"}, 1}, {[]string{"BullishEngulfing", "BearishEngulfing"}, 5}} {
		got := q.scorePattern(&models.PatternResult{CandlePatterns: tt.patterns})
		if got != tt.want {
			t.Fatalf("%v: %d", tt.patterns, got)
		}
	}
	for _, trend := range []int{-1, 0, 1} {
		rows := make([]models.KlineData, 6)
		for i := 0; i < 5; i++ {
			p := 100 + float64(i*trend)
			rows[i] = models.KlineData{Open: p, High: p + 0.5, Low: p - 0.5, Close: p}
		}
		rows[5] = models.KlineData{Open: 100, Close: 99, Low: 98.9, High: 104}
		pat := NewPatternService().Analyze(rows)
		hasInv, hasStar := false, false
		for _, p := range pat.CandlePatterns {
			hasInv = hasInv || p == "InvertedHammer"
			hasStar = hasStar || p == "ShootingStar"
		}
		if hasInv != (trend < 0) || hasStar != (trend > 0) {
			t.Fatalf("trend %d patterns %v", trend, pat.CandlePatterns)
		}
	}
}

func TestStrengthSymmetry(t *testing.T) {
	for i := 0; i <= 100; i++ {
		if strength(i) != strength(100-i) || grade(strength(i)) != grade(strength(100-i)) {
			t.Fatal(i)
		}
	}
}
