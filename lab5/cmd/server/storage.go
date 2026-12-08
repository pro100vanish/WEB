package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	// Драйвер PostgreSQL регистрируется под именем "pgx".
	_ "github.com/jackc/pgx/v5/stdlib"

	"webapp/internal/config"
	"webapp/internal/repository"
	"webapp/internal/service"
)

// openRepository создаёт хранилище по конфигурации и возвращает функцию
// для его закрытия.
func openRepository(ctx context.Context, cfg config.Config) (service.UserRepository, func(), error) {
	if cfg.Storage == "memory" {
		return repository.NewMemoryUserRepository(), func() {}, nil
	}

	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return nil, nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)

	if err := waitForDB(ctx, db, 30*time.Second); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	return repository.NewPostgresUserRepository(db), func() { _ = db.Close() }, nil
}

// waitForDB повторяет Ping: при старте через docker compose база может
// ещё запускаться, а приложение уже готово.
func waitForDB(ctx context.Context, db *sql.DB, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := db.PingContext(pingCtx)
		cancel()
		if err == nil {
			slog.Info("database connection established")
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("database is not reachable: %w", err)
		}
		slog.Warn("waiting for database", "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
