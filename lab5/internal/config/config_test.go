package config

import "testing"

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("STORAGE", "")
	t.Setenv("DATABASE_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "8080" || cfg.Storage != "memory" {
		t.Errorf("defaults = %+v", cfg)
	}
}

func TestLoad_FromEnvironment(t *testing.T) {
	t.Setenv("PORT", "9000")
	t.Setenv("STORAGE", "postgres")
	t.Setenv("DATABASE_URL", "postgres://u:p@h/db")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "9000" || cfg.Storage != "postgres" || cfg.DatabaseURL != "postgres://u:p@h/db" {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoad_Errors(t *testing.T) {
	t.Run("postgres without url", func(t *testing.T) {
		t.Setenv("STORAGE", "postgres")
		t.Setenv("DATABASE_URL", "")
		if _, err := Load(); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("unknown storage", func(t *testing.T) {
		t.Setenv("STORAGE", "mongo")
		if _, err := Load(); err == nil {
			t.Fatal("expected error")
		}
	})
}
