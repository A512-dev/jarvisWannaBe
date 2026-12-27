package config

import (
	"fmt"
	"net/url"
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
	ProxyURL      *url.URL
	ProxyOn403    bool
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

	var proxyURL *url.URL
	if raw := strings.TrimSpace(os.Getenv("PROXY_URL")); raw != "" {
		proxyURL, err = url.Parse(raw)
		if err != nil || proxyURL.Scheme != "http" || proxyURL.Hostname() == "" || proxyURL.Port() == "" ||
			proxyURL.User != nil || proxyURL.RawQuery != "" || proxyURL.Fragment != "" ||
			(proxyURL.Path != "" && proxyURL.Path != "/") {
			return Config{}, fmt.Errorf("PROXY_URL must be an HTTP proxy such as http://127.0.0.1:10808")
		}
		port, err := strconv.ParseUint(proxyURL.Port(), 10, 16)
		if err != nil || port == 0 {
			return Config{}, fmt.Errorf("invalid PROXY_URL port")
		}
	}
	var proxyOn403 bool
	if raw := strings.TrimSpace(os.Getenv("PROXY_ON_403")); raw != "" {
		proxyOn403, err = strconv.ParseBool(raw)
		if err != nil {
			return Config{}, fmt.Errorf("PROXY_ON_403 must be true or false")
		}
	}
	model := strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
	if model == "" {
		model = "gemini-helium"
	}
	return Config{
		TelegramToken: token,
		AllowedUserID: allowedUserID,
		ProxyURL:      proxyURL,
		ProxyOn403:    proxyOn403,
		GeminiAPIKey:  strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		GeminiModel:   model,
	}, nil
}
