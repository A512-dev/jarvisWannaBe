package services

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/jarvis/internal/data"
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
	handler := handlers.NewTelegramHandler(bot, 42, flow)
	logPath := filepath.Join(t.TempDir(), "state", "web.jsonl")
	handler.WebLog = &data.WebLog{Path: logPath}
	go func() { done <- handler.Run(ctx) }()
	select {
	case result := <-bot.result:
		if !strings.Contains(result, "Website text") || !strings.Contains(result, "https://example.com/") {
			t.Fatalf("unexpected result %q", result)
		}
		records, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, expected := range []string{`"command"`, `"prompt"`, `"callback"`, `"result"`, "Website text"} {
			if !strings.Contains(string(records), expected) {
				t.Fatalf("missing %s in web log", expected)
			}
		}
	case <-ctx.Done():
		t.Fatal("Telegram lookup did not complete")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestTelegramForbiddenAndRepeatedApproval(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	reader := NewWebReader(gate)
	reader.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody}, nil
	})
	bot := &integrationBot{ctx: ctx, updates: make(chan tgbotapi.Update, 1), result: make(chan string, 1)}
	handler := handlers.NewTelegramHandler(bot, 42, NewWebFlow(gate, reader, nil))
	logPath := filepath.Join(t.TempDir(), "web.jsonl")
	handler.WebLog = &data.WebLog{Path: logPath}
	chat := &tgbotapi.Chat{ID: 42, Type: "private"}
	user := &tgbotapi.User{ID: 42}
	bot.updates <- tgbotapi.Update{UpdateID: 1, Message: &tgbotapi.Message{
		From: user, Chat: chat, Text: "/read https://example.com/",
	}}
	done := make(chan error, 1)
	go func() { done <- handler.Run(ctx) }()
	for i, expected := range []string{"403", "already used"} {
		select {
		case result := <-bot.result:
			if !strings.Contains(result, expected) {
				t.Fatalf("expected %s, got %s", expected, result)
			}
		case <-ctx.Done():
			t.Fatal("missing Telegram reply")
		}
		records, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(records)), "\n")
		var event map[string]string
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &event); err != nil {
			t.Fatal(err)
		}
		if event["event"] != "error" || event["request_id"] == "" {
			t.Fatalf("unexpected web event %v", event)
		}
		if i == 0 {
			bot.updates <- tgbotapi.Update{UpdateID: 3, CallbackQuery: &tgbotapi.CallbackQuery{
				ID: "callback-2", From: user, Message: &tgbotapi.Message{Chat: chat},
				Data: "a1:" + event["request_id"],
			}}
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected one HTTP request, got %d", calls.Load())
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
