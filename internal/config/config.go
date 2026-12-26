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
}

// Load reads and validates the environment variables needed by the bot.
func Load() (Config, error) {
	if err := godotenv.Load(".env.development"); err != nil && !os.IsNotExist(err) {
		return Config{}, fmt.Errorf("load .env.development: %w", err)
	}

	token := strings.TrimSpace(os.Getenv("TELEGRAM_TOKEN"))
	if token == "" {
		return Config{}, fmt.Errorf("TELEGRAM_TOKEN is required")
	}

	userID := strings.TrimSpace(os.Getenv("ALLOWED_USER_ID"))
	if userID == "" {
		return Config{}, fmt.Errorf("ALLOWED_USER_ID is required")
	}

	allowedUserID, err := strconv.ParseInt(userID, 10, 64)
	if err != nil {
		return Config{}, fmt.Errorf("ALLOWED_USER_ID must be a valid int64: %w", err)
	}

	return Config{
		TelegramToken: token,
		AllowedUserID: allowedUserID,
	}, nil
}
