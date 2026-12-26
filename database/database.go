package database

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"time"

	"api-trade/config"
	"api-trade/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var DB *gorm.DB

// ValidateURL deliberately omits credentials from validation errors.
func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u == nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || len(u.Path) < 2 {
		return errors.New("DATABASE_URL must be a PostgreSQL URL with host and database name")
	}
	return nil
}

func connectionError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("PostgreSQL connection timed out; check host, port and network")
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return fmt.Errorf("PostgreSQL connection failed (SQLSTATE %s); check database, credentials and permissions", pgErr.Code)
	}
	return errors.New("PostgreSQL connection failed; check DATABASE_URL, network and TLS settings")
}

// Open connects and pings without changing the schema.
func Open(ctx context.Context, cfg *config.Config) (*gorm.DB, error) {
	if err := ValidateURL(cfg.DatabaseURL); err != nil {
		return nil, err
	}
	parsed, err := pgx.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection settings in DATABASE_URL")
	}
	settings := cfg.Database
	if settings.ConnectTimeout <= 0 || settings.MaxOpenConns <= 0 {
		return nil, errors.New("database connection settings are not initialized")
	}
	parsed.ConnectTimeout = settings.ConnectTimeout
	if settings.SimpleProtocol {
		parsed.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	}
	sqlDB := stdlib.OpenDB(*parsed)
	sqlDB.SetMaxOpenConns(settings.MaxOpenConns)
	sqlDB.SetMaxIdleConns(settings.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(settings.MaxLifetime)
	sqlDB.SetConnMaxIdleTime(settings.MaxIdleTime)
	pingCtx, cancel := context.WithTimeout(ctx, settings.ConnectTimeout)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		sqlDB.Close()
		return nil, connectionError(err)
	}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{
		DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		sqlDB.Close()
		return nil, errors.New("could not initialize PostgreSQL persistence")
	}
	return db, nil
}

func migrationModels(includeV3 bool) []any {
	list := []any{&models.AnalysisHistory{}, &models.AnalysisHistoryV2{}, &models.SignalOutcome{}, &models.ScanSnapshot{}}
	if includeV3 {
		list = append(list, &models.AnalysisSnapshotV3{}, &models.BitgetExecution{})
	}
	return list
}

// Migrate serializes schema changes across application replicas.
func Migrate(ctx context.Context, db *gorm.DB, includeV3 bool) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(4815162342)").Error; err != nil {
			return err
		}
		return tx.AutoMigrate(migrationModels(includeV3)...)
	})
}

func Close(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

func Connect(cfg *config.Config) {
	db, err := Open(context.Background(), cfg)
	if err != nil {
		log.Fatal(err)
	}
	if cfg.Database.AutoMigrate {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		err = Migrate(ctx, db, false)
		cancel()
		if err != nil {
			Close(db)
			log.Fatal("PostgreSQL schema initialization failed; inspect database permissions and schema")
		}
	}
	DB = db
	log.Println("PostgreSQL connected")
}
