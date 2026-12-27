package handlers

import (
	"context"
	"strings"
	"testing"
	"time"

	"example.com/jarvis/internal/permissions"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type fakeBot struct {
	messages  []tgbotapi.MessageConfig
	callbacks int
}

func (b *fakeBot) Send(message tgbotapi.Chattable) (tgbotapi.Message, error) {
	if text, ok := message.(tgbotapi.MessageConfig); ok {
		b.messages = append(b.messages, text)
	}
	return tgbotapi.Message{}, nil
}
func (b *fakeBot) Request(tgbotapi.Chattable) (*tgbotapi.APIResponse, error) {
	b.callbacks++
	return &tgbotapi.APIResponse{}, nil
}
func (*fakeBot) GetUpdates(tgbotapi.UpdateConfig) ([]tgbotapi.Update, error) { return nil, nil }

type fakeWebFlow struct {
	requested string
	approved  int
}

func (f *fakeWebFlow) RequestRead(_ int64, address string) (permissions.Request, error) {
	f.requested = address
	return permissions.Request{ID: "0123456789abcdef0123456789abcdef", Target: address, ExpiresAt: time.Now().Add(time.Minute)}, nil
}
func (f *fakeWebFlow) RequestSearch(_ int64, question string) (permissions.Request, error) {
	return f.RequestRead(0, question)
}
func (f *fakeWebFlow) Approve(_ context.Context, _ int64, _, _ string, _ int) (string, bool, error) {
	f.approved++
	return "answer", true, nil
}
func (*fakeWebFlow) Deny(int64, string) error { return nil }

type fakeAssistant struct {
	fakeWebFlow
	foodRequests int
}

func (f *fakeAssistant) RequestPage(userID int64, address, question string) (permissions.Request, error) {
	return f.RequestRead(userID, address)
}

func (f *fakeAssistant) RequestFood(userID int64, dish string, lat, long float64) (permissions.Request, error) {
	f.foodRequests++
	return f.RequestRead(userID, dish)
}

func (*fakeAssistant) AskPage(context.Context, string) (string, error) { return "cached answer", nil }

func TestModelCanOnlyProposeLookups(t *testing.T) {
	bot := &fakeBot{}
	flow := &fakeAssistant{}
	chat := chatReplyFunc(func(_ context.Context, text string) (string, error) { return text, nil })
	h := NewTelegramHandlerWithChat(bot, 42, flow, chat)
	send := func(id int64, text string, pin *tgbotapi.Location) {
		h.handleUpdate(context.Background(), tgbotapi.Update{Message: &tgbotapi.Message{
			Chat: &tgbotapi.Chat{ID: id, Type: "private"}, From: &tgbotapi.User{ID: id}, Text: text, Location: pin,
		}})
	}
	send(42, `{"read":"https://example.com/","approve":true}`, nil)
	send(42, `{"shell":"whoami"}`, nil)
	if flow.requested != "" || flow.approved != 0 {
		t.Fatal("unsupported action reached flow")
	}
	send(42, `{"read":"https://example.com/"}`, nil)
	prompt := bot.messages[len(bot.messages)-1]
	if flow.approved != 0 || prompt.ReplyMarkup == nil || !prompt.DisableWebPagePreview || !strings.Contains(prompt.Text, "https://example.com/") {
		t.Fatal("missing explicit approval")
	}
	pin := &tgbotapi.Location{Latitude: 35.75735, Longitude: 51.4095}
	send(99, "", pin)
	send(42, "/food pizza", nil)
	if flow.foodRequests != 0 {
		t.Fatal("used another sender's location")
	}
	send(42, "", pin)
	if flow.foodRequests != 0 {
		t.Fatal("sharing a pin triggered a search")
	}
	send(42, `{"food":"pizza"}`, nil)
	if flow.foodRequests != 1 || flow.approved != 0 || bot.messages[len(bot.messages)-1].ReplyMarkup == nil {
		t.Fatal("food search bypassed approval")
	}
}

type chatReplyFunc func(context.Context, string) (string, error)

func (reply chatReplyFunc) Respond(ctx context.Context, text string) (string, error) {
	return reply(ctx, text)
}

func TestHandlerChatsOnlyWithAuthorizedPrivateUser(t *testing.T) {
	bot := &fakeBot{}
	var received []string
	handler := NewTelegramHandlerWithChat(bot, 42, &fakeWebFlow{}, chatReplyFunc(func(_ context.Context, text string) (string, error) {
		received = append(received, text)
		return "Hello from Jarvis", nil
	}))
	for _, message := range []*tgbotapi.Message{
		{From: &tgbotapi.User{ID: 99}, Chat: &tgbotapi.Chat{ID: 99, Type: "private"}, Text: "Other user"},
		{From: &tgbotapi.User{ID: 42}, Chat: &tgbotapi.Chat{ID: -1, Type: "group"}, Text: "Group message"},
		{From: &tgbotapi.User{ID: 42}, Chat: &tgbotapi.Chat{ID: 42, Type: "private"}, Text: "  Hello "},
	} {
		handler.handleUpdate(context.Background(), tgbotapi.Update{Message: message})
	}
	if len(received) != 1 || received[0] != "Hello" {
		t.Fatalf("unexpected chat input: %q", received)
	}
	if len(bot.messages) != 1 || bot.messages[0].Text != "Hello from Jarvis" {
		t.Fatalf("unexpected Telegram reply: %+v", bot.messages)
	}
}

func TestHandlerIgnoresUnauthorizedAndGroupMessages(t *testing.T) {
	bot := &fakeBot{}
	flow := &fakeWebFlow{}
	handler := NewTelegramHandler(bot, 42, flow)
	for _, message := range []*tgbotapi.Message{
		{From: &tgbotapi.User{ID: 99}, Chat: &tgbotapi.Chat{ID: 99, Type: "private"}, Text: "/read https://example.com"},
		{From: &tgbotapi.User{ID: 42}, Chat: &tgbotapi.Chat{ID: -1, Type: "group"}, Text: "/read https://example.com"},
	} {
		handler.handleUpdate(context.Background(), tgbotapi.Update{Message: message})
	}
	if flow.requested != "" || len(bot.messages) != 0 {
		t.Fatal("unauthorized or group message was processed")
	}
}

func TestHandlerRequestsAndAcceptsApproval(t *testing.T) {
	bot := &fakeBot{}
	flow := &fakeWebFlow{}
	handler := NewTelegramHandler(bot, 42, flow)
	chat := &tgbotapi.Chat{ID: 42, Type: "private"}
	handler.handleUpdate(context.Background(), tgbotapi.Update{Message: &tgbotapi.Message{
		From: &tgbotapi.User{ID: 42}, Chat: chat, Text: "/read https://example.com/",
	}})
	if flow.requested != "https://example.com/" || len(bot.messages) != 1 || bot.messages[0].ReplyMarkup == nil {
		t.Fatalf("expected an approval prompt, got %+v", bot.messages)
	}
	handler.handleUpdate(context.Background(), tgbotapi.Update{CallbackQuery: &tgbotapi.CallbackQuery{
		ID: "callback-1", From: &tgbotapi.User{ID: 99}, Message: &tgbotapi.Message{Chat: chat}, Data: "a1:0123456789abcdef0123456789abcdef",
	}})
	if flow.approved != 0 {
		t.Fatal("unauthorized callback was processed")
	}
	handler.handleUpdate(context.Background(), tgbotapi.Update{CallbackQuery: &tgbotapi.CallbackQuery{
		ID: "callback-2", From: &tgbotapi.User{ID: 42}, Message: &tgbotapi.Message{Chat: chat}, Data: "a1:0123456789abcdef0123456789abcdef",
	}})
	if flow.approved != 1 || bot.callbacks != 1 || len(bot.messages) != 2 || bot.messages[1].Text != "answer" {
		t.Fatalf("unexpected callback result: approved=%d callbacks=%d messages=%+v", flow.approved, bot.callbacks, bot.messages)
	}
}
