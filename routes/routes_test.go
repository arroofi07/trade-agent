package routes

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"api-trade/config"
	"github.com/gofiber/fiber/v3"
)

func TestV3FeatureFlagAndLegacyRoutes(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		app := fiber.New()
		Setup(app, &config.Config{AnalysisV3Enabled: enabled})
		for _, path := range []string{"/api/crypto/analyze-v3/BTC?timeframe=invalid", "/api/crypto/scan-opportunities-v3?top=invalid"} {
			r, e := app.Test(httptest.NewRequest("GET", path, nil))
			if e != nil {
				t.Fatal(e)
			}
			r.Body.Close()
			want := 404
			if enabled {
				want = 400
			}
			if r.StatusCode != want {
				t.Fatalf("enabled=%v %s: %d", enabled, path, r.StatusCode)
			}
		}
		found := map[string]bool{}
		for _, route := range app.GetRoutes() {
			found[route.Method+" "+route.Path] = true
		}
		for _, path := range []string{"GET /api/crypto/analyze/:symbol", "GET /api/crypto/analyze-v2/:symbol", "GET /api/analyze-v2/:symbol", "GET /api/crypto/history/:symbol", "GET /api/crypto/scan-opportunities", "POST /api/crypto/scan-opportunities/store", "POST /api/crypto/label-outcomes/:symbol", "GET /trending"} {
			if !found[path] {
				t.Fatal("missing legacy route: " + path)
			}
		}
		if enabled && (!found["POST /api/crypto/scan-opportunities-v3/execute"] || !found["POST /api/crypto/analyze-v3/:symbol/execute"]) {
			t.Fatal("missing protected Bitget execution route")
		}
		r, e := app.Test(httptest.NewRequest("GET", "/health", nil))
		if e != nil {
			t.Fatal(e)
		}
		var payload map[string]any
		json.NewDecoder(r.Body).Decode(&payload)
		r.Body.Close()
		if payload["version"] != "2.0.0" || payload["status"] != "ok" {
			t.Fatal("legacy health changed", payload)
		}
	}
}

func TestReadinessWithoutDatabase(t *testing.T) {
	app := fiber.New()
	Setup(app, &config.Config{})
	r, err := app.Test(httptest.NewRequest("GET", "/ready", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != 503 {
		t.Fatalf("readiness without database: %d", r.StatusCode)
	}
}
