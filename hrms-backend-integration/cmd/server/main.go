package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/joho/godotenv"
	"github.com/robfig/cron/v3"
	"go.uber.org/zap"

	"github.com/wil/hrms/internal/expenses"
	"github.com/wil/hrms/internal/leave"
	"github.com/wil/hrms/internal/notifications"
	"github.com/wil/hrms/internal/routes"
	"github.com/wil/hrms/pkg/config"
	"github.com/wil/hrms/pkg/db"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("could not load .env file: %w", err)
	}

	loggerConfig := zap.NewDevelopmentConfig()
	loggerConfig.DisableStacktrace = true
	logger, err := loggerConfig.Build()
	if err != nil {
		return fmt.Errorf("create Zap logger: %w", err)
	}
	defer func() {
		_ = logger.Sync()
	}()

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	connectCtx, cancelConnect := context.WithTimeout(context.Background(), 10*time.Second)
	databasePool, err := db.Open(connectCtx, cfg.Database)
	cancelConnect()
	if err != nil {
		return fmt.Errorf("database connection failed: %w", err)
	}
	defer databasePool.Close()

	leaveCron := cron.New()
	if _, err := leaveCron.AddFunc("55 23 31 12 *", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := leave.NewRepository(databasePool).YearEndReset(ctx); err != nil {
			logger.Error("scheduled year-end leave reset failed", zap.Error(err))
			return
		}
		if err := leave.DispatchYearEndComplete(ctx, databasePool); err != nil {
			logger.Error("year-end leave notification dispatch failed", zap.Error(err))
		}
	}); err != nil {
		return fmt.Errorf("register year-end leave reset: %w", err)
	}
	leaveCron.Start()
	defer func() { <-leaveCron.Stop().Done() }()

	logger.Info("PostgreSQL connection established", zap.String("database", cfg.Database.Name))
	advanceService := expenses.NewService(expenses.NewRepository(databasePool), nil)
	advanceService.SetOverdueDependencies(notifications.NewService(databasePool), logger)
	advanceCron := cron.New()
	if _, err := advanceCron.AddFunc("0 8 * * *", func() {
		if _, err := advanceService.CheckOverdueAdvances(context.Background()); err != nil {
			logger.Error("overdue advance check failed", zap.Error(err))
		}
	}); err != nil {
		return fmt.Errorf("schedule overdue advance check: %w", err)
	}
	advanceCron.Start()
	defer advanceCron.Stop()

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           routes.New(logger, databasePool, cfg.AESKey),
		ReadHeaderTimeout: 5 * time.Second,
	}

	logger.Info("HRMS backend listening", zap.String("address", "http://localhost"+cfg.HTTPAddr))
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("HTTP server failed: %w", err)
	}
	return nil
}
