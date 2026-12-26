package database

import (
	"context"
	"errors"
	"strings"
	"testing"

	"api-trade/models"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestValidateURL(t *testing.T) {
	for _, raw := range []string{"postgres://user:password@db:5432/app?sslmode=disable", "postgresql://user:p%40ss@db/app?sslmode=require"} {
		if err := ValidateURL(raw); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{"", "mysql://user:secret@db/app", "postgres://db", "postgres:///app", "postgres://user:secret%ZZ@db/app"} {
		err := ValidateURL(raw)
		if err == nil {
			t.Fatal("accepted invalid URL")
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatal("credentials exposed")
		}
	}
}

func TestConnectionErrorsDoNotExposeCredentials(t *testing.T) {
	for _, err := range []error{errors.New("postgres://user:secret@db/app"), context.DeadlineExceeded, &pgconn.PgError{Code: "28P01", Message: "secret"}} {
		safe := connectionError(err)
		if safe == nil || strings.Contains(safe.Error(), "secret") {
			t.Fatal("unsafe error")
		}
	}
}

func TestMigrationScope(t *testing.T) {
	if len(migrationModels(false)) != 4 {
		t.Fatal("legacy migration scope changed")
	}
	all := migrationModels(true)
	if len(all) != 6 {
		t.Fatal("explicit migration must include every storage model")
	}
	if _, ok := all[4].(*models.AnalysisSnapshotV3); !ok {
		t.Fatal("v3 model missing")
	}
	if _, ok := all[5].(*models.BitgetExecution); !ok {
		t.Fatal("Bitget execution journal missing")
	}
}
