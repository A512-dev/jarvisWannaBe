package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	TelegramToken string
	AllowedUserID int64
	GeminiAPIKey  string
	GeminiModel   string
}

// Load reads and validates the environment variables needed by the bot.
func Load() (Config, error) {
	envFile := ".env"
	if strings.EqualFold(strings.TrimSpace(os.Getenv("APP_ENV")), "development") {
		envFile = ".env.development"
	}
	if err := godotenv.Load(envFile); err != nil && !os.IsNotExist(err) {
		return Config{}, fmt.Errorf("load %s: %w", envFile, err)
	}

	token := strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN"))
	if token == "" {
		return Config{}, fmt.Errorf("TELEGRAM_BOT_TOKEN is required")
	}

	userID := strings.TrimSpace(os.Getenv("ALLOWED_USER_ID"))
	if userID == "" {
		return Config{}, fmt.Errorf("ALLOWED_USER_ID is required")
	}

	allowedUserID, err := strconv.ParseInt(userID, 10, 64)
	if err != nil {
		return Config{}, fmt.Errorf("ALLOWED_USER_ID must be a valid int64: %w", err)
	}

	model := strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
	if model == "" {
		model = "gemini-helium"
	}
	return Config{
		TelegramToken: token,
		AllowedUserID: allowedUserID,
		GeminiAPIKey:  strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		GeminiModel:   model,
	}, nil
}
