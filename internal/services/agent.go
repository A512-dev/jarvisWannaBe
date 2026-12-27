package services

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"example.com/jarvis/internal/data"
)

// Agent coordinates requests independently of the transport and LLM backend.
type Agent struct {
	mu          sync.Mutex
	llm         LLM
	history     HistoryStore
	initialized bool
	broken      bool
}

//TODO: shouldnt you create an interface for the agent actions here?

// NewAgent creates an agent that uses the supplied LLM backend.
func NewAgent(llm LLM) *Agent {
	return &Agent{llm: llm}
}

// HistoryStore is the conversation storage the agent needs.
type HistoryStore interface {
	Load() ([]data.Message, error)
	Save([]data.Message) error
}

// HistoryRestorer is implemented by backends that can restore saved messages.
type HistoryRestorer interface {
	RestoreHistory([]data.Message) error
}

// NewAgentWithHistory creates an agent backed by conversation storage.
func NewAgentWithHistory(llm LLM, history HistoryStore) *Agent {
	return &Agent{llm: llm, history: history}
}

// Respond sends a message and saves the completed exchange when configured.
func (a *Agent) Respond(ctx context.Context, message string) (string, error) {
	return a.respond(ctx, message, message)
}

func (a *Agent) respond(ctx context.Context, message, prompt string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.broken {
		return "", errors.New("agent conversation must be recreated after a failed exchange")
	}
	if a.history == nil {
		return a.llm.Generate(ctx, prompt)
	}

	messages, err := a.history.Load()
	if err != nil {
		return "", fmt.Errorf("load agent history: %w", err)
	}
	if !a.initialized {
		if len(messages) > 0 {
			restorer, ok := a.llm.(HistoryRestorer)
			if !ok {
				return "", errors.New("LLM backend cannot restore saved history")
			}
			if err := restorer.RestoreHistory(messages); err != nil {
				return "", fmt.Errorf("restore agent history: %w", err)
			}
		}
		a.initialized = true
	}

	response, err := a.llm.Generate(ctx, prompt)
	if err != nil {
		// The backend may have accepted the message even if its response failed.
		a.broken = true
		return "", err
	}
	messages = append(messages,
		data.Message{Role: data.UserRole, Content: message},
		data.Message{Role: data.AssistantRole, Content: response},
	)
	if err := a.history.Save(messages); err != nil {
		a.broken = true
		return "", fmt.Errorf("save agent history: %w", err)
	}
	return response, nil
}
