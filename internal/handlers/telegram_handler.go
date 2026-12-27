// Package handlers contains Telegram transport code.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"example.com/jarvis/internal/permissions"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type telegramBot interface {
	Send(tgbotapi.Chattable) (tgbotapi.Message, error)
	Request(tgbotapi.Chattable) (*tgbotapi.APIResponse, error)
	GetUpdates(tgbotapi.UpdateConfig) ([]tgbotapi.Update, error)
}

type webFlow interface {
	RequestRead(int64, string) (permissions.Request, error)
	RequestSearch(int64, string) (permissions.Request, error)
	Approve(context.Context, int64, string, string, int) (string, bool, error)
	Deny(int64, string) error
}

type chatResponder interface {
	Respond(context.Context, string) (string, error)
}

type assistantFlow interface {
	RequestPage(int64, string, string) (permissions.Request, error)
	AskPage(context.Context, string) (string, error)
	RequestFood(int64, string, float64, float64) (permissions.Request, error)
}

type locationPin struct {
	lat, long float64
	expires   time.Time
}

// TelegramHandler handles private Telegram messages from one authorized user.
type TelegramHandler struct {
	bot     telegramBot
	userID  int64
	webFlow webFlow
	chat    chatResponder
	pinMu   sync.Mutex
	pin     *locationPin
	WebLog  interface {
		Record(requestID, event, text string) error
	}
}

func (h *TelegramHandler) record(id, event, text string) {
	if h.WebLog != nil {
		if err := h.WebLog.Record(id, event, text); err != nil {
			log.Printf("Could not save web event: %v", err)
		}
	}
}

func NewTelegramHandler(bot telegramBot, userID int64, flow webFlow) *TelegramHandler {
	return &TelegramHandler{bot: bot, userID: userID, webFlow: flow}
}

func NewTelegramHandlerWithChat(bot telegramBot, userID int64, flow webFlow, chat chatResponder) *TelegramHandler {
	handler := NewTelegramHandler(bot, userID, flow)
	handler.chat = chat
	return handler
}

// Run receives updates using long polling until the context is cancelled.
func (h *TelegramHandler) Run(ctx context.Context) error {
	if h.bot == nil || h.webFlow == nil || h.userID <= 0 {
		return errors.New("Telegram handler is not configured")
	}
	updateConfig := tgbotapi.NewUpdate(0)
	updateConfig.Timeout = 30
	for {
		if ctx.Err() != nil {
			return nil
		}
		updates, err := h.bot.GetUpdates(updateConfig)
		if err != nil {
			// Network errors can include the token in the URL; do not log them.
			log.Print("Telegram polling failed; retrying")
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
			}
			continue
		}
		for _, update := range updates {
			if update.UpdateID < updateConfig.Offset {
				continue
			}
			updateConfig.Offset = update.UpdateID + 1
			if update.CallbackQuery != nil {
				go h.handleUpdate(ctx, update)
			} else {
				h.handleUpdate(ctx, update)
			}
		}
	}
}

func (h *TelegramHandler) handleUpdate(ctx context.Context, update tgbotapi.Update) {
	if update.CallbackQuery != nil {
		h.handleCallback(ctx, update.CallbackQuery)
		return
	}
	message := update.Message
	if message == nil || message.From == nil || message.Chat == nil || message.From.ID != h.userID || !message.Chat.IsPrivate() || message.Chat.ID != h.userID {
		return
	}
	assistant, enabled := h.webFlow.(assistantFlow)
	if enabled && message.Location != nil {
		pin := &locationPin{message.Location.Latitude, message.Location.Longitude, time.Now().Add(5 * time.Minute)}
		h.pinMu.Lock()
		h.pin = pin
		h.pinMu.Unlock()
		time.AfterFunc(5*time.Minute, func() {
			h.pinMu.Lock()
			defer h.pinMu.Unlock()
			if h.pin == pin {
				h.pin = nil
			}
		})
		h.send(h.userID, "Location held for five minutes. What would you like to eat? Try /food پیتزا. I’ll ask before sending your location to Snappfood.")
		return
	}
	text := strings.TrimSpace(message.Text)
	if text == "" {
		return
	}
	command, argument, _ := strings.Cut(text, " ")
	command, _, _ = strings.Cut(command, "@")
	argument = strings.TrimSpace(argument)
	var request permissions.Request
	var err error
	food := false
	switch command {
	case "/read":
		address, question, _ := strings.Cut(argument, " ")
		if enabled && strings.TrimSpace(question) != "" {
			request, err = assistant.RequestPage(h.userID, address, question)
		} else {
			request, err = h.webFlow.RequestRead(h.userID, address)
		}
	case "/ask":
		if !enabled || argument == "" {
			h.send(h.userID, "Use /ask followed by a question about the last page.")
			return
		}
		h.askPage(ctx, assistant, argument)
		return
	case "/food":
		food = true
	case "/search":
		request, err = h.webFlow.RequestSearch(h.userID, argument)
	default:
		if h.chat == nil || strings.HasPrefix(text, "/") {
			h.send(message.Chat.ID, "Send a message to chat, or use /read followed by a URL.")
			return
		}
		turnCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		reply, err := h.chat.Respond(turnCtx, text)
		if err != nil {
			h.send(message.Chat.ID, "Jarvis couldn't reply. Check the bot console.")
			log.Printf("Chat reply failed: %v", err)
			return
		}
		var proposal struct {
			Read string `json:"read"`
			Food string `json:"food"`
			Page bool   `json:"page"`
		}
		decoder := json.NewDecoder(strings.NewReader(reply))
		decoder.DisallowUnknownFields()
		if !enabled || !json.Valid([]byte(reply)) || decoder.Decode(&proposal) != nil {
			h.send(message.Chat.ID, reply)
			return
		}
		switch {
		case proposal.Page && proposal.Read == "" && proposal.Food == "":
			h.askPage(ctx, assistant, text)
			return
		case proposal.Read != "" && proposal.Food == "" && !proposal.Page:
			request, err = assistant.RequestPage(h.userID, proposal.Read, text)
		case proposal.Food != "" && proposal.Read == "" && !proposal.Page:
			food = true
			argument = proposal.Food
		default:
			h.send(h.userID, reply)
			return
		}
	}
	if food {
		h.pinMu.Lock()
		pin := h.pin
		h.pinMu.Unlock()
		if !enabled || pin == nil || !time.Now().Before(pin.expires) {
			h.send(h.userID, "Share a Telegram location first, then send /food and a dish name.")
			return
		}
		request, err = assistant.RequestFood(h.userID, argument, pin.lat, pin.long)
		command = "/food"
		text = command
	}
	if err != nil {
		// Invalid URLs may contain credentials.
		h.record("", "command", command)
		h.record("", "error", err.Error())
		h.send(message.Chat.ID, err.Error())
		return
	}
	h.record(request.ID, "command", text)
	prompt := fmt.Sprintf("Approve this action?\n\n%s\n\nThis approval expires at %s.", request.Target, request.ExpiresAt.Format(time.RFC3339))
	if command == "/search" {
		prompt += "\nThe question will be sent to Google; Gemini may run multiple searches and usage may be billed."
	} else if !food && enabled {
		prompt += "\nRead this page and send text excerpts to Codex for your question. Connection failures may retry through the configured proxy."
	}
	approval := tgbotapi.NewMessage(message.Chat.ID, prompt)
	approval.DisableWebPagePreview = true
	approval.ReplyMarkup = approvalButtons(request.ID, 1)
	if food {
		h.record(request.ID, "prompt", "Snappfood search (location omitted)")
	} else {
		h.record(request.ID, "prompt", prompt)
	}
	if _, err := h.bot.Send(approval); err != nil {
		_ = h.webFlow.Deny(h.userID, request.ID)
		h.record(request.ID, "error", "Could not send approval prompt")
	}
}

func (h *TelegramHandler) askPage(ctx context.Context, flow assistantFlow, question string) {
	answer, err := flow.AskPage(ctx, question)
	if err != nil {
		h.send(h.userID, err.Error())
		return
	}
	h.send(h.userID, answer)
}

func approvalButtons(id string, step int) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData("Approve", fmt.Sprintf("a%d:%s", step, id)),
		tgbotapi.NewInlineKeyboardButtonData("Deny", "d:"+id),
	))
}

func (h *TelegramHandler) handleCallback(ctx context.Context, query *tgbotapi.CallbackQuery) {
	if query.From == nil || query.From.ID != h.userID || query.Message == nil || query.Message.Chat == nil || !query.Message.Chat.IsPrivate() || query.Message.Chat.ID != h.userID {
		return
	}
	_, _ = h.bot.Request(tgbotapi.NewCallback(query.ID, ""))
	decision, id, ok := strings.Cut(query.Data, ":")
	if !ok || len(id) != 32 {
		return
	}
	if decision != "d" && decision != "a1" && decision != "a2" {
		return
	}
	h.record(id, "callback", fmt.Sprintf("%s callback=%s message=%d", decision, query.ID, query.Message.MessageID))
	if query.Message.MessageID != 0 {
		empty := tgbotapi.InlineKeyboardMarkup{InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{}}
		edit := tgbotapi.NewEditMessageReplyMarkup(h.userID, query.Message.MessageID, empty)
		_, _ = h.bot.Request(edit)
	}
	if decision == "d" {
		if err := h.webFlow.Deny(h.userID, id); err != nil {
			h.record(id, "error", err.Error())
			h.send(query.Message.Chat.ID, "That request is no longer available.")
		} else {
			h.record(id, "denied", "Request denied.")
			h.send(query.Message.Chat.ID, "Request denied.")
		}
		return
	}
	step := 1
	if decision == "a2" {
		step = 2
	}
	result, complete, err := h.webFlow.Approve(ctx, h.userID, id, query.ID, step)
	if err != nil {
		h.record(id, "error", err.Error())
		if errors.Is(err, permissions.ErrNotFound) || errors.Is(err, permissions.ErrDuplicate) {
			h.send(h.userID, "This approval was already used or expired. Send a new command to retry.")
			return
		}
		h.send(query.Message.Chat.ID, "Request failed: "+err.Error())
		return
	}
	if !complete {
		message := tgbotapi.NewMessage(query.Message.Chat.ID, "This higher-risk action needs a second confirmation.")
		message.ReplyMarkup = approvalButtons(id, 2)
		h.record(id, "prompt", message.Text)
		_, _ = h.bot.Send(message)
		return
	}
	h.record(id, "result", result)
	h.send(query.Message.Chat.ID, result)
}

// send limits the total reply and keeps each Telegram message below its limit.
func (h *TelegramHandler) send(chatID int64, text string) {
	runes := []rune(text)
	if len(runes) > 6000 {
		runes = append(runes[:6000], []rune("\n\n[Response truncated]")...)
	}
	for len(runes) > 0 {
		units, end := 0, 0
		for end < len(runes) && units+utf16.RuneLen(runes[end]) <= 3500 {
			units += utf16.RuneLen(runes[end])
			end++
		}
		message := tgbotapi.NewMessage(chatID, string(runes[:end]))
		message.DisableWebPagePreview = true
		_, _ = h.bot.Send(message)
		runes = runes[end:]
	}
}
