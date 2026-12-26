package config

import (
	"testing"
	"time"
)

func cleanDatabaseEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"DB_MAX_OPEN_CONNS", "DB_MAX_IDLE_CONNS", "DB_CONN_MAX_LIFETIME", "DB_CONN_MAX_IDLE_TIME", "DB_CONNECT_TIMEOUT", "DB_AUTO_MIGRATE", "DB_SIMPLE_PROTOCOL"} {
		t.Setenv(key, "")
	}
}

func TestDatabaseSettings(t *testing.T) {
	cleanDatabaseEnv(t)
	s, err := DatabaseSettingsFromEnv()
	if err != nil || s.MaxOpenConns != 10 || s.ConnectTimeout != 10*time.Second || !s.AutoMigrate {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	t.Setenv("DB_AUTO_MIGRATE", "false")
	t.Setenv("DB_SIMPLE_PROTOCOL", "false")
	t.Setenv("DB_CONNECT_TIMEOUT", "3s")
	s, err = DatabaseSettingsFromEnv()
	if err != nil || s.AutoMigrate || s.SimpleProtocol || s.ConnectTimeout != 3*time.Second {
		t.Fatalf("overrides: %+v %v", s, err)
	}
}

func TestInvalidDatabaseSettings(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"DB_MAX_OPEN_CONNS", "0"}, {"DB_MAX_OPEN_CONNS", "4"},
		{"DB_MAX_IDLE_CONNS", "11"}, {"DB_MAX_IDLE_CONNS", "-1"},
		{"DB_CONNECT_TIMEOUT", "0s"}, {"DB_CONN_MAX_LIFETIME", "invalid"},
		{"DB_AUTO_MIGRATE", "sometimes"},
	} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			cleanDatabaseEnv(t)
			t.Setenv(tc.key, tc.value)
			if _, err := DatabaseSettingsFromEnv(); err == nil {
				t.Fatal("accepted invalid configuration")
			}
		})
	}
}

func TestBitgetRiskValuesRejectInvalidNumbers(t *testing.T) {
	if value, err := getFloatEnv("UNSET_BITGET_RISK_TEST", 10); err != nil || value != 10 {
		t.Fatalf("fallback: %v %v", value, err)
	}
	for _, value := range []string{"NaN", "Inf", "not-a-number"} {
		t.Setenv("BITGET_RISK_TEST_VALUE", value)
		if _, err := getFloatEnv("BITGET_RISK_TEST_VALUE", 1); err == nil {
			t.Fatalf("accepted invalid risk value %q", value)
		}
	}
	t.Setenv("BITGET_LEVERAGE_TEST_VALUE", "1.5")
	if _, err := getIntEnv("BITGET_LEVERAGE_TEST_VALUE", 15); err == nil {
		t.Fatal("accepted fractional leverage")
	}
}
