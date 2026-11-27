package tests

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"testing"
	"time"

	"e-commerce/internal/config"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlog "gorm.io/gorm/logger"
)

func integrationDBLogger(level string, output io.Writer) gormlog.Interface {
	logLevel := gormlog.Info
	switch strings.ToLower(level) {
	case "silent":
		logLevel = gormlog.Silent
	case "error":
		logLevel = gormlog.Error
	case "warn":
		logLevel = gormlog.Warn
	}
	return gormlog.New(log.New(output, "", log.LstdFlags), gormlog.Config{
		SlowThreshold: 200 * time.Millisecond, LogLevel: logLevel,
		IgnoreRecordNotFoundError: true, ParameterizedQueries: true,
	})
}

// DryRun exercises GORM's actual query callbacks and ParamsFilter without a server.
func dryRunLoggingDB(t *testing.T, output io.Writer, level string, queryErr error) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open("host=localhost dbname=unused sslmode=disable"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, Logger: integrationDBLogger(level, output),
	})
	if err != nil {
		t.Fatal(err)
	}
	if queryErr != nil {
		err = db.Callback().Query().After("gorm:query").Register("test:query_error", func(tx *gorm.DB) { tx.AddError(queryErr) })
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func TestGORMTestLoggerNotFound(t *testing.T) {
	var output bytes.Buffer
	db := dryRunLoggingDB(t, &output, "error", fmt.Errorf("lookup: %w", gorm.ErrRecordNotFound))
	var row struct{ ID string }
	err := db.Table("orders").Where("idempotency_key = ?", "synthetic-private-key").Take(&row).Error
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("record-not-found business error must be preserved")
	}
	if output.Len() != 0 {
		t.Fatal("expected record-not-found SQL must not be logged")
	}
}

func TestGORMTestLoggerRealError(t *testing.T) {
	var output bytes.Buffer
	failure := errors.New("synthetic SQL execution failed")
	db := dryRunLoggingDB(t, &output, "error", failure)
	var row struct{ ID string }
	err := db.Table("orders").Where("idempotency_key = ?", "synthetic-private-key").Take(&row).Error
	if !errors.Is(err, failure) {
		t.Fatal("real database error must be preserved")
	}
	logged := output.String()
	if !strings.Contains(logged, failure.Error()) || !strings.Contains(logged, "idempotency_key") {
		t.Fatal("real error and SQL context must be logged")
	}
	if strings.Contains(logged, "synthetic-private-key") {
		t.Fatal("SQL bound parameter leaked")
	}
	if !strings.Contains(logged, "$1") {
		t.Fatal("SQL placeholder must remain visible")
	}
}

func TestGORMTestLoggerLevel(t *testing.T) {
	for _, level := range []string{"error", "info"} {
		t.Run(level, func(t *testing.T) {
			var output bytes.Buffer
			db := dryRunLoggingDB(t, &output, level, nil)
			var row struct{ ID string }
			if err := db.Table("orders").Where("idempotency_key = ?", "synthetic-private-key").Take(&row).Error; err != nil {
				t.Fatal(err)
			}
			if (output.Len() > 0) != (level == "info") {
				t.Fatal("configured SQL log level must be respected")
			}
			if strings.Contains(output.String(), "synthetic-private-key") {
				t.Fatal("SQL bound parameter leaked")
			}
		})
	}
}

func TestGORMTestLoggerEnvironmentLevel(t *testing.T) {
	t.Setenv("APP_DATABASE_LOG_LEVEL", "error")
	t.Setenv("APP_DATABASE_PASSWORD", "synthetic-db-password")
	t.Setenv("APP_RABBITMQ_PASSWORD", "synthetic-mq-password")
	t.Setenv("APP_AUTH_TOKEN_SECRET", "synthetic-test-secret")
	cfg, err := config.Load(config.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.LogLevel != "error" {
		t.Fatal("APP_DATABASE_LOG_LEVEL was not bound")
	}
	var output bytes.Buffer
	db := dryRunLoggingDB(t, &output, cfg.Database.LogLevel, nil)
	var row struct{ ID string }
	if err := db.Table("orders").Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if output.Len() != 0 {
		t.Fatal("configured error level must suppress ordinary SQL")
	}
}
