package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type DatabaseSettings struct {
	MaxOpenConns   int
	MaxIdleConns   int
	MaxLifetime    time.Duration
	MaxIdleTime    time.Duration
	ConnectTimeout time.Duration
	AutoMigrate    bool
	SimpleProtocol bool
}

func DatabaseSettingsFromEnv() (DatabaseSettings, error) {
	s := DatabaseSettings{MaxOpenConns: 10, MaxIdleConns: 5, MaxLifetime: 30 * time.Minute, MaxIdleTime: 5 * time.Minute, ConnectTimeout: 10 * time.Second, AutoMigrate: true, SimpleProtocol: true}
	for _, item := range []struct {
		name     string
		target   *int
		min, max int
	}{
		{"DB_MAX_OPEN_CONNS", &s.MaxOpenConns, 1, 1000},
		{"DB_MAX_IDLE_CONNS", &s.MaxIdleConns, 0, 1000},
	} {
		if raw := os.Getenv(item.name); raw != "" {
			v, e := strconv.Atoi(raw)
			if e != nil || v < item.min || v > item.max {
				return s, fmt.Errorf("%s must be in %d..%d", item.name, item.min, item.max)
			}
			*item.target = v
		}
	}
	if s.MaxIdleConns > s.MaxOpenConns {
		return s, fmt.Errorf("DB_MAX_IDLE_CONNS must not exceed DB_MAX_OPEN_CONNS")
	}
	for _, item := range []struct {
		name   string
		target *time.Duration
	}{
		{"DB_CONN_MAX_LIFETIME", &s.MaxLifetime},
		{"DB_CONN_MAX_IDLE_TIME", &s.MaxIdleTime},
		{"DB_CONNECT_TIMEOUT", &s.ConnectTimeout},
	} {
		if raw := os.Getenv(item.name); raw != "" {
			v, e := time.ParseDuration(raw)
			if e != nil || v <= 0 {
				return s, fmt.Errorf("%s must be a positive duration such as 10s or 30m", item.name)
			}
			*item.target = v
		}
	}
	for _, item := range []struct {
		name   string
		target *bool
	}{{"DB_AUTO_MIGRATE", &s.AutoMigrate}, {"DB_SIMPLE_PROTOCOL", &s.SimpleProtocol}} {
		if raw := os.Getenv(item.name); raw != "" {
			v, e := strconv.ParseBool(raw)
			if e != nil {
				return s, fmt.Errorf("%s must be true or false", item.name)
			}
			*item.target = v
		}
	}
	return s, nil
}
