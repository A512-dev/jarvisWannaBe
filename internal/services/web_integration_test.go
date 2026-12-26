package services

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/jarvis/internal/handlers"
	"example.com/jarvis/internal/permissions"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type integrationBot struct {
	ctx     context.Context
	updates chan tgbotapi.Update
	result  chan string
}

func (b *integrationBot) Send(message tgbotapi.Chattable) (tgbotapi.Message, error) {
	text := message.(tgbotapi.MessageConfig)
	if buttons, ok := text.ReplyMarkup.(tgbotapi.InlineKeyboardMarkup); ok {
		data := *buttons.InlineKeyboard[0][0].CallbackData
		b.updates <- tgbotapi.Update{UpdateID: 2, CallbackQuery: &tgbotapi.CallbackQuery{
			ID: "callback-1", From: &tgbotapi.User{ID: 42},
			Message: &tgbotapi.Message{Chat: &tgbotapi.Chat{ID: 42, Type: "private"}}, Data: data,
		}}
	} else {
		b.result <- text.Text
	}
	return tgbotapi.Message{}, nil
}

func (*integrationBot) Request(tgbotapi.Chattable) (*tgbotapi.APIResponse, error) {
	return &tgbotapi.APIResponse{}, nil
}

func (b *integrationBot) GetUpdates(tgbotapi.UpdateConfig) ([]tgbotapi.Update, error) {
	select {
	case update := <-b.updates:
		return []tgbotapi.Update{update}, nil
	case <-b.ctx.Done():
		return nil, nil
	}
}

func TestTelegramReadFlowWithApproval(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	reader := NewWebReader(gate)
	reader.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader("<p>Website text</p>"))}, nil
	})
	flow := NewWebFlow(gate, reader, nil)
	bot := &integrationBot{ctx: ctx, updates: make(chan tgbotapi.Update, 2), result: make(chan string, 1)}
	bot.updates <- tgbotapi.Update{UpdateID: 1, Message: &tgbotapi.Message{
		From: &tgbotapi.User{ID: 42}, Chat: &tgbotapi.Chat{ID: 42, Type: "private"}, Text: "/read https://example.com/",
	}}
	done := make(chan error, 1)
	go func() { done <- handlers.NewTelegramHandler(bot, 42, flow).Run(ctx) }()
	select {
	case result := <-bot.result:
		if !strings.Contains(result, "Website text") || !strings.Contains(result, "https://example.com/") {
			t.Fatalf("unexpected result %q", result)
		}
	case <-ctx.Done():
		t.Fatal("Telegram lookup did not complete")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestTelegramSearchFlowWithApproval(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	search, err := NewGoogleSearch(gate, "test-key", "test-model")
	if err != nil {
		t.Fatal(err)
	}
	search.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		body := `{"status":"completed","steps":[{"type":"google_search_result","result":[{"search_suggestions":"<a href=\"https://www.google.com/search?q=weather\">weather</a>"}]},{"type":"model_output","content":[{"type":"text","text":"It is sunny.","annotations":[{"type":"url_citation","url":"https://example.com/weather","title":"Weather"}]}]}]}`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	flow := NewWebFlow(gate, NewWebReader(gate), search)
	bot := &integrationBot{ctx: ctx, updates: make(chan tgbotapi.Update, 2), result: make(chan string, 1)}
	bot.updates <- tgbotapi.Update{UpdateID: 1, Message: &tgbotapi.Message{
		From: &tgbotapi.User{ID: 42}, Chat: &tgbotapi.Chat{ID: 42, Type: "private"}, Text: "/search Weather?",
	}}
	done := make(chan error, 1)
	go func() { done <- handlers.NewTelegramHandler(bot, 42, flow).Run(ctx) }()
	select {
	case result := <-bot.result:
		if !strings.Contains(result, "It is sunny.") || !strings.Contains(result, "https://example.com/weather") || !strings.Contains(result, "https://www.google.com/search?q=weather") {
			t.Fatalf("unexpected result %q", result)
		}
	case <-ctx.Done():
		t.Fatal("Telegram search did not complete")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
