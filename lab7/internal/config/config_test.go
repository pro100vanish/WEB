package config

import (
	"strings"
	"testing"
	"time"
)

const goodSecret = "0123456789abcdef0123456789abcdef" // ровно 32 символа

// setEnv задаёт все переменные явно, чтобы тест не зависел от окружения запуска.
func setEnv(t *testing.T, port, storage, dbURL, secret, ttl string) {
	t.Helper()
	t.Setenv("PORT", port)
	t.Setenv("STORAGE", storage)
	t.Setenv("DATABASE_URL", dbURL)
	t.Setenv("JWT_SECRET", secret)
	t.Setenv("JWT_TTL", ttl)
}

func TestLoad_Defaults(t *testing.T) {
	setEnv(t, "", "", "", goodSecret, "")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "8080" || cfg.Storage != "memory" || cfg.JWTTTL != 24*time.Hour {
		t.Errorf("defaults = %+v", cfg)
	}
}

func TestLoad_FromEnvironment(t *testing.T) {
	setEnv(t, "9000", "postgres", "postgres://u:p@h/db", goodSecret, "30m")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "9000" || cfg.Storage != "postgres" || cfg.DatabaseURL != "postgres://u:p@h/db" ||
		cfg.JWTSecret != goodSecret || cfg.JWTTTL != 30*time.Minute {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoad_Errors(t *testing.T) {
	tests := []struct {
		name                        string
		storage, dbURL, secret, ttl string
		wantInError                 string
	}{
		{"postgres without url", "postgres", "", goodSecret, "", "DATABASE_URL"},
		{"unknown storage", "mongo", "", goodSecret, "", "STORAGE"},
		{"secret missing", "memory", "", "", "", "JWT_SECRET"},
		{"secret 31 chars", "memory", "", goodSecret[:31], "", "JWT_SECRET"},
		{"ttl not a duration", "memory", "", goodSecret, "soon", "JWT_TTL"},
		{"ttl zero", "memory", "", goodSecret, "0s", "JWT_TTL"},
		{"ttl negative", "memory", "", goodSecret, "-1h", "JWT_TTL"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setEnv(t, "", tc.storage, tc.dbURL, tc.secret, tc.ttl)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.wantInError) {
				t.Fatalf("error = %v, want one mentioning %q", err, tc.wantInError)
			}
		})
	}
}

func TestLoad_SecretOfExactlyMinimumLengthIsAccepted(t *testing.T) {
	setEnv(t, "", "memory", "", goodSecret, "")
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
}
