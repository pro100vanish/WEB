// Package config читает настройки приложения из переменных окружения
// (принцип «конфигурация отдельно от кода», 12-factor).
package config

import (
	"fmt"
	"os"
)

type Config struct {
	Port        string // PORT, по умолчанию 8080
	Storage     string // STORAGE: memory (по умолчанию) или postgres
	DatabaseURL string // DATABASE_URL, обязателен при STORAGE=postgres
}

func Load() (Config, error) {
	cfg := Config{
		Port:        getenv("PORT", "8080"),
		Storage:     getenv("STORAGE", "memory"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
	}

	switch cfg.Storage {
	case "memory":
	case "postgres":
		if cfg.DatabaseURL == "" {
			return Config{}, fmt.Errorf("DATABASE_URL is required when STORAGE=postgres")
		}
	default:
		return Config{}, fmt.Errorf("unknown STORAGE %q (use memory or postgres)", cfg.Storage)
	}
	return cfg, nil
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
