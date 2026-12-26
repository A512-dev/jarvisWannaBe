package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	"example.com/jarvis/internal/config"
	"example.com/jarvis/internal/handlers"
	"example.com/jarvis/internal/permissions"
	"example.com/jarvis/internal/services"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	gate, err := permissions.NewGate(cfg.AllowedUserID, 5*time.Minute)
	if err != nil {
		return err
	}
	reader := services.NewWebReader(gate)
	var search *services.GoogleSearch
	if cfg.GeminiAPIKey != "" {
		search, err = services.NewGoogleSearch(gate, cfg.GeminiAPIKey, cfg.GeminiModel)
		if err != nil {
			return err
		}
	}
	flow := services.NewWebFlow(gate, reader, search)
	bot, err := tgbotapi.NewBotAPIWithClient(cfg.TelegramToken, tgbotapi.APIEndpoint, &http.Client{Timeout: 45 * time.Second})
	if err != nil {
		// The underlying HTTP error can contain the bot token in its URL.
		return errors.New("could not connect to Telegram; check the bot token and network")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log.Print("Jarvis is running. Use /read or /search in Telegram.")
	return handlers.NewTelegramHandler(bot, cfg.AllowedUserID, flow).Run(ctx)
}
