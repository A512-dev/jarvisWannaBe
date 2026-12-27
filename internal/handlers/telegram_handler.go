// Package handlers contains Telegram transport code.
package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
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

// TelegramHandler handles private Telegram messages from one authorized user.
type TelegramHandler struct {
	bot     telegramBot
	userID  int64
	webFlow webFlow
	chat    chatResponder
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
			if update.UpdateID >= updateConfig.Offset {
				updateConfig.Offset = update.UpdateID + 1
			}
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
	text := strings.TrimSpace(message.Text)
	if text == "" {
		return
	}
	command, argument, _ := strings.Cut(text, " ")
	command, _, _ = strings.Cut(command, "@")
	argument = strings.TrimSpace(argument)
	var request permissions.Request
	var err error
	switch command {
	case "/read":
		request, err = h.webFlow.RequestRead(h.userID, argument)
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
		h.send(message.Chat.ID, reply)
		return
	}
	if err != nil {
		h.send(message.Chat.ID, err.Error())
		return
	}
	prompt := fmt.Sprintf("Approve this action?\n\n%s\n\nThis approval expires at %s.", request.Target, request.ExpiresAt.Format(time.RFC3339))
	if command == "/search" {
		prompt += "\nThe question will be sent to Google; Gemini may run multiple searches and usage may be billed."
	}
	approval := tgbotapi.NewMessage(message.Chat.ID, prompt)
	approval.ReplyMarkup = approvalButtons(request.ID, 1)
	_, _ = h.bot.Send(approval)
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
	if decision == "d" {
		if err := h.webFlow.Deny(h.userID, id); err != nil {
			h.send(query.Message.Chat.ID, "That request is no longer available.")
		} else {
			h.send(query.Message.Chat.ID, "Request denied.")
		}
		return
	}
	step := 0
	if decision == "a1" {
		step = 1
	} else if decision == "a2" {
		step = 2
	}
	if step == 0 {
		return
	}
	result, complete, err := h.webFlow.Approve(ctx, h.userID, id, query.ID, step)
	if err != nil {
		h.send(query.Message.Chat.ID, "Request failed: "+err.Error())
		return
	}
	if !complete {
		message := tgbotapi.NewMessage(query.Message.Chat.ID, "This higher-risk action needs a second confirmation.")
		message.ReplyMarkup = approvalButtons(id, 2)
		_, _ = h.bot.Send(message)
		return
	}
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
		_, _ = h.bot.Send(tgbotapi.NewMessage(chatID, string(runes[:end])))
		runes = runes[end:]
	}
}
