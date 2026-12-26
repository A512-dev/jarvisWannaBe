// Package data stores Jarvis's conversation state.
package data

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Message is one user or assistant message in a conversation.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

const (
	UserRole      = "user"
	AssistantRole = "assistant"
)

// HistoryStore saves one conversation as JSON at the specified path.
// A store is safe for concurrent calls within one process.
type HistoryStore struct {
	mu   sync.Mutex
	path string
}

func NewHistoryStore(path string) *HistoryStore {
	return &HistoryStore{path: path}
}

// Load returns an empty history if the file has not been created yet.
func (s *HistoryStore) Load() ([]Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	contents, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return []Message{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read conversation history: %w", err)
	}
	var messages []Message
	if err := json.Unmarshal(contents, &messages); err != nil {
		return nil, fmt.Errorf("decode conversation history: %w", err)
	}
	if err := validateMessages(messages); err != nil {
		return nil, err
	}
	return messages, nil
}

// Save replaces the stored history with the supplied messages.
func (s *HistoryStore) Save(messages []Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := validateMessages(messages); err != nil {
		return err
	}
	contents, err := json.Marshal(messages)
	if err != nil {
		return fmt.Errorf("encode conversation history: %w", err)
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create conversation directory: %w", err)
	}
	file, err := os.CreateTemp(dir, ".history-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary conversation file: %w", err)
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(contents); err != nil {
		_ = file.Close()
		return fmt.Errorf("write conversation history: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync conversation history: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close conversation history: %w", err)
	}
	if err := os.Rename(file.Name(), s.path); err != nil {
		return fmt.Errorf("save conversation history: %w", err)
	}
	return nil
}

func validateMessages(messages []Message) error {
	for i, message := range messages {
		if message.Role != UserRole && message.Role != AssistantRole {
			return fmt.Errorf("conversation message %d has an unknown role", i)
		}
	}
	return nil
}
