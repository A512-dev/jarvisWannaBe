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
	"example.com/jarvis/internal/data"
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
	flow := services.NewWebFlow(gate, reader, nil)
	backend := &services.Codex{}
	defer backend.Close()
	history := data.NewHistoryStore("internal/data/state/history.json")
	agent := services.NewAgentWithHistory(backend, history)
	bot, err := tgbotapi.NewBotAPIWithClient(cfg.TelegramToken, tgbotapi.APIEndpoint, &http.Client{Timeout: 45 * time.Second})
	if err != nil {
		// The underlying HTTP error can contain the bot token in its URL.
		return errors.New("could not connect to Telegram; check the bot token and network")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log.Print("Jarvis is running. Send a message to chat, or use /read in Telegram.")
	return handlers.NewTelegramHandlerWithChat(bot, cfg.AllowedUserID, flow, agent).Run(ctx)
}
