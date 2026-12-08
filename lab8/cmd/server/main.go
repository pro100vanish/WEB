// Точка входа. Здесь, и только здесь, собираются все зависимости:
// конфигурация -> хранилище -> сервис -> HTTP-обработчик.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"webapp/internal/auth"
	"webapp/internal/config"
	"webapp/internal/handler"
	"webapp/internal/service"
)

func main() {
	// Структурированные JSON-логи в stdout: их удобно собирать Docker'ом.
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// Корректное завершение: Docker шлёт SIGTERM при `docker stop`.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	repos, closeRepos, err := openRepositories(ctx, cfg)
	if err != nil {
		return err
	}
	defer closeRepos()

	userService := service.NewUserService(
		repos.users,
		auth.NewPBKDF2Hasher(),
		auth.NewJWTManager(cfg.JWTSecret, cfg.JWTTTL),
	)

	postService := service.NewPostService(repos.posts)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           handler.New(userService, postService, handler.WithCORS(cfg.CORSOrigins)),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("server listening", "addr", srv.Addr, "storage", cfg.Storage)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
