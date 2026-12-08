// Package config читает настройки приложения из переменных окружения
// (принцип «конфигурация отдельно от кода», 12-factor).
package config

import (
	"fmt"
	"os"
	"time"
)

const minJWTSecretLen = 32

type Config struct {
	Port        string        // PORT, по умолчанию 8080
	Storage     string        // STORAGE: memory (по умолчанию) или postgres
	DatabaseURL string        // DATABASE_URL, обязателен при STORAGE=postgres
	JWTSecret   string        // JWT_SECRET, не короче 32 символов
	JWTTTL      time.Duration // JWT_TTL, по умолчанию 24h
}

func Load() (Config, error) {
	cfg := Config{
		Port:        getenv("PORT", "8080"),
		Storage:     getenv("STORAGE", "memory"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		JWTSecret:   os.Getenv("JWT_SECRET"),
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

	// Подпись токенов защищена только секретом: короткий или пустой секрет
	// позволил бы подобрать его и выпускать токены от чужого имени.
	if len(cfg.JWTSecret) < minJWTSecretLen {
		return Config{}, fmt.Errorf("JWT_SECRET must be at least %d characters long", minJWTSecretLen)
	}

	ttl, err := time.ParseDuration(getenv("JWT_TTL", "24h"))
	if err != nil || ttl <= 0 {
		return Config{}, fmt.Errorf("JWT_TTL must be a positive duration like 30m or 24h")
	}
	cfg.JWTTTL = ttl

	return cfg, nil
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
