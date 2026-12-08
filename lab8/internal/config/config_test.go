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

func TestLoad_CORSOrigins(t *testing.T) {
	good := map[string][]string{
		"":                        nil,
		"  ":                      nil,
		"https://app.example.com": {"https://app.example.com"},
		"https://app.example.com, http://localhost:3000": {"https://app.example.com", "http://localhost:3000"},
		"HTTPS://App.Example.COM":                        {"https://app.example.com"}, // нормализуется: браузер шлёт нижний регистр
		"https://a.io,,https://b.io":                     {"https://a.io", "https://b.io"},
	}
	for raw, want := range good {
		setEnv(t, "", "", "", goodSecret, "")
		t.Setenv("CORS_ALLOWED_ORIGINS", raw)
		cfg, err := Load()
		if err != nil {
			t.Errorf("%q: %v", raw, err)
			continue
		}
		if len(cfg.CORSOrigins) != len(want) {
			t.Errorf("%q: got %v, want %v", raw, cfg.CORSOrigins, want)
			continue
		}
		for i := range want {
			if cfg.CORSOrigins[i] != want[i] {
				t.Errorf("%q: got %v, want %v", raw, cfg.CORSOrigins, want)
			}
		}
	}

	for _, raw := range []string{
		"*",                         // маска запрещена
		"https://*.example.com",     // маска в имени
		"app.example.com",           // нет схемы
		"ftp://app.example.com",     // не http/https
		"https://app.example.com/",  // путь
		"https://app.example.com/x", // путь
		"https://app.example.com?x=1",
		"https://user:pw@app.example.com",
		"https://",
	} {
		setEnv(t, "", "", "", goodSecret, "")
		t.Setenv("CORS_ALLOWED_ORIGINS", raw)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "CORS_ALLOWED_ORIGINS") {
			t.Errorf("%q: error = %v, want a CORS_ALLOWED_ORIGINS error", raw, err)
		}
	}
}
