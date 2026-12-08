package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	// Драйвер PostgreSQL регистрируется под именем "pgx".
	_ "github.com/jackc/pgx/v5/stdlib"

	dbmigrations "webapp/db"
	"webapp/internal/config"
	"webapp/internal/migrate"
	"webapp/internal/repository"
	"webapp/internal/service"
)

// repositories — все хранилища приложения.
type repositories struct {
	users service.UserRepository
	posts service.PostRepository
}

// openRepositories создаёт хранилища по конфигурации и возвращает функцию
// для их закрытия.
func openRepositories(ctx context.Context, cfg config.Config) (repositories, func(), error) {
	if cfg.Storage == "memory" {
		users := repository.NewMemoryUserRepository()
		return repositories{users: users, posts: repository.NewMemoryPostRepository(users)}, func() {}, nil
	}

	conn, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return repositories{}, nil, fmt.Errorf("open database: %w", err)
	}
	conn.SetMaxOpenConns(10)
	conn.SetMaxIdleConns(5)
	conn.SetConnMaxLifetime(30 * time.Minute)

	if err := waitForDB(ctx, conn, 30*time.Second); err != nil {
		_ = conn.Close()
		return repositories{}, nil, err
	}

	// Схема создаётся и обновляется самим приложением при старте.
	migrations, err := migrate.Load(dbmigrations.Migrations, dbmigrations.Dir)
	if err != nil {
		_ = conn.Close()
		return repositories{}, nil, err
	}
	n, err := migrate.Up(ctx, conn, migrations)
	if err != nil {
		_ = conn.Close()
		return repositories{}, nil, err
	}
	slog.Info("database schema is up to date", "applied", n, "total", len(migrations))

	repos := repositories{
		users: repository.NewPostgresUserRepository(conn),
		posts: repository.NewPostgresPostRepository(conn),
	}
	return repos, func() { _ = conn.Close() }, nil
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
