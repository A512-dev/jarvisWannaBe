package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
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
	reader := services.NewWebReaderWithProxy(gate, cfg.ProxyURL, cfg.ProxyOn403)
	backend := &services.Codex{ProxyURL: cfg.ProxyURL, ProxyOn403: cfg.ProxyOn403}
	defer backend.Close()
	history := data.NewHistoryStore("internal/data/state/history.json")
	agent := services.NewAgentWithHistory(backend, history)
	flow := services.NewAssistantFlow(gate, reader, agent)
	client := &http.Client{Timeout: 45 * time.Second}
	if cfg.ProxyURL != nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = http.ProxyURL(cfg.ProxyURL)
		client.Transport = transport
		log.Print("Telegram uses the configured proxy. Web reads and Codex try direct first.")
	}
	bot, err := tgbotapi.NewBotAPIWithClient(cfg.TelegramToken, tgbotapi.APIEndpoint, client)
	var networkErr *url.Error
	if cfg.ProxyURL != nil && errors.As(err, &networkErr) {
		log.Print("Telegram connection failed. Retrying through the proxy.")
		bot, err = tgbotapi.NewBotAPIWithClient(cfg.TelegramToken, tgbotapi.APIEndpoint, client)
	}
	if err != nil {
		// The underlying HTTP error can contain the bot token in its URL.
		return errors.New("could not connect to Telegram. Check the bot token, network and proxy settings")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log.Print("Jarvis is running. Send a message to chat, or use /read in Telegram.")
	handler := handlers.NewTelegramHandlerWithChat(bot, cfg.AllowedUserID, flow, agent)
	handler.WebLog = &data.WebLog{Path: "internal/data/state/web.jsonl"}
	return handler.Run(ctx)
}
