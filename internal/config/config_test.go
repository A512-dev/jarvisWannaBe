package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func unsetForTest(t *testing.T, name string) {
	t.Helper()
	value, exists := os.LookupEnv(name)
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if exists {
			_ = os.Setenv(name, value)
		} else {
			_ = os.Unsetenv(name)
		}
	})
}

func TestLoadSelectsEnvironmentFile(t *testing.T) {
	tests := []struct {
		name      string
		appEnv    string
		wantToken string
		wantID    int64
	}{
		{name: "default", wantToken: "default-token", wantID: 11},
		{name: "development", appEnv: "development", wantToken: "dev-token", wantID: 22},
		{name: "other environment", appEnv: "production", wantToken: "default-token", wantID: 11},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("APP_ENV", tt.appEnv)
			t.Setenv("GEMINI_API_KEY", "")
			t.Setenv("GEMINI_MODEL", "")
			unsetForTest(t, "TELEGRAM_BOT_TOKEN")
			unsetForTest(t, "ALLOWED_USER_ID")
			if err := os.WriteFile(".env", []byte("TELEGRAM_BOT_TOKEN=default-token\nALLOWED_USER_ID=11\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(".env.development", []byte("TELEGRAM_BOT_TOKEN=dev-token\nALLOWED_USER_ID=22\n"), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.TelegramToken != tt.wantToken || cfg.AllowedUserID != tt.wantID {
				t.Fatalf("got config %+v, want token %q and ID %d", cfg, tt.wantToken, tt.wantID)
			}
		})
	}
}

func TestLoadUsesExistingEnvironment(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("APP_ENV", "development")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GEMINI_MODEL", "")
	t.Setenv("TELEGRAM_BOT_TOKEN", "environment-token")
	t.Setenv("ALLOWED_USER_ID", "123")
	if err := os.WriteFile(filepath.Join(".", ".env.development"), []byte("TELEGRAM_BOT_TOKEN=file-token\nALLOWED_USER_ID=456\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil || cfg.TelegramToken != "environment-token" || cfg.AllowedUserID != 123 {
		t.Fatalf("got config %+v, error %v", cfg, err)
	}
}

func TestLoadValidatesRequiredValues(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("APP_ENV", "development")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GEMINI_MODEL", "")
	t.Setenv("TELEGRAM_BOT_TOKEN", "")
	t.Setenv("ALLOWED_USER_ID", "123")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "TELEGRAM_BOT_TOKEN") {
		t.Fatalf("expected missing-token error, got %v", err)
	}
	t.Setenv("TELEGRAM_BOT_TOKEN", "token")
	t.Setenv("ALLOWED_USER_ID", "not-a-number")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "ALLOWED_USER_ID") {
		t.Fatalf("expected invalid-user-ID error, got %v", err)
	}
	t.Setenv("ALLOWED_USER_ID", "123")
	if _, err := Load(); err != nil {
		t.Fatalf("environment-only configuration should work: %v", err)
	}
}
