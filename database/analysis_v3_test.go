package database

import (
	"context"
	"strings"
	"testing"

	"api-trade/services/analysisv3"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestV3SnapshotUsesSeparateTable(t *testing.T) {
	// DryRun constructs SQL without connecting or writing to any database.
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=localhost user=fixture dbname=fixture sslmode=disable"}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	if err = db.Callback().Create().After("gorm:create").Register("capture", func(tx *gorm.DB) { sql = tx.Statement.SQL.String() }); err != nil {
		t.Fatal(err)
	}
	s := V3Store{DB: db}
	if err = s.Save(context.Background(), &analysisv3.Analysis{ID: "fixture", StrategyVersion: analysisv3.StrategyVersion, Persistence: "saved"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql, `"analysis_snapshots_v3"`) || strings.Contains(sql, "analysis_history_v2") {
		t.Fatal(sql)
	}
	if err = (V3Store{}).Save(context.Background(), &analysisv3.Analysis{}); err == nil {
		t.Fatal("nil database accepted")
	}
}
