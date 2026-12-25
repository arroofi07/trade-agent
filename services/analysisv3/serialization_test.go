package analysisv3

import (
	"api-trade/models"
	"encoding/json"
	"testing"
)

func TestIndicatorFundingPreservesMissingAndZero(t *testing.T) {
	zero := 0.0
	for _, funding := range []*float64{nil, &zero} {
		value := IndicatorValues{IndicatorResult: &models.IndicatorResult{RSI14: 50, FundingRate: 0.123}, Funding: funding}
		body, e := json.Marshal(value)
		if e != nil {
			t.Fatal(e)
		}
		var got map[string]any
		if e = json.Unmarshal(body, &got); e != nil {
			t.Fatal(e)
		}
		if got["rsi14"] != float64(50) {
			t.Fatal(got)
		}
		if funding == nil && got["funding_rate"] != nil {
			t.Fatalf("missing funding became zero: %s", body)
		}
		if funding != nil && got["funding_rate"] != float64(0) {
			t.Fatalf("zero funding lost: %s", body)
		}
	}
}
