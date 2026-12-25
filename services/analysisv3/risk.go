package analysisv3

import (
	"errors"
	"math"
	"math/big"
	"strconv"
)

// tickRound uses rational arithmetic so tiny tick sizes are not truncated to 4dp.
func tickRound(value float64, tick string) (float64, error) {
	if !finite(value) || value <= 0 {
		return 0, errors.New("invalid level")
	}
	v, ok := new(big.Rat).SetString(strconv.FormatFloat(value, 'f', -1, 64))
	if !ok {
		return 0, errors.New("invalid price")
	}
	t, ok := new(big.Rat).SetString(tick)
	if !ok || t.Sign() <= 0 {
		return 0, errors.New("invalid tick")
	}
	units := new(big.Rat).Quo(v, t)
	units.Add(units, big.NewRat(1, 2))
	n := new(big.Int).Quo(units.Num(), units.Denom())
	out, _ := new(big.Rat).Mul(new(big.Rat).SetInt(n), t).Float64()
	if out <= 0 || !finite(out) {
		return 0, errors.New("invalid rounded level")
	}
	return out, nil
}

func BuildPlan(signal string, ticker Ticker, atr float64, tick string) (*TradePlan, error) {
	if signal != "LONG" && signal != "SHORT" {
		return nil, errors.New("invalid direction")
	}
	if !finite(ticker.Last) || !finite(ticker.Bid) || !finite(ticker.Ask) || ticker.Last <= 0 || ticker.Bid <= 0 || ticker.Ask < ticker.Bid {
		return nil, errors.New("invalid_quote")
	}
	if !finite(ticker.Volume24h) || ticker.Volume24h < 250000 {
		return nil, errors.New("insufficient_volume")
	}
	if !finite(atr) || atr <= 0 || atr/ticker.Last < 0.001 || atr/ticker.Last > 0.045 {
		return nil, errors.New("atr_out_of_range")
	}
	entry, side, basis := ticker.Ask, 1.0, "ask"
	if signal == "SHORT" {
		entry, side, basis = ticker.Bid, -1, "bid"
	}
	entry, err := tickRound(entry, tick)
	if err != nil {
		return nil, err
	}
	stop, err := tickRound(entry-side*2*atr, tick)
	if err != nil {
		return nil, err
	}
	risk := math.Abs(entry - stop)
	if risk <= 0 || (entry-stop)*side <= 0 {
		return nil, errors.New("invalid_stop")
	}
	p := &TradePlan{Signal: signal, Entry: entry, StopLoss: stop, RRBasis: "gross", EntryBasis: basis}
	previous := entry
	for i, r := range []float64{1.5, 2.5, 4} {
		target, err := tickRound(entry+side*risk*r, tick)
		if err != nil {
			return nil, err
		}
		if (target-previous)*side <= 0 {
			return nil, errors.New("invalid_target_order")
		}
		p.Targets[i] = target
		p.RiskReward[i] = side * (target - entry) / risk
		if !finite(p.RiskReward[i]) || p.RiskReward[i] < 1.3 {
			return nil, errors.New("insufficient_risk_reward")
		}
		previous = target
	}
	return p, nil
}
