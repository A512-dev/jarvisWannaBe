package services

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"example.com/jarvis/internal/data"
)

type historyBackend struct {
	restored []data.Message
}

func (b *historyBackend) Generate(_ context.Context, message string) (string, error) {
	return "reply to " + message, nil
}

func (b *historyBackend) RestoreHistory(messages []data.Message) error {
	b.restored = append([]data.Message(nil), messages...)
	return nil
}

func TestAgentRestoresConversationAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	first := NewAgentWithHistory(&historyBackend{}, data.NewHistoryStore(path))
	if _, err := first.Respond(context.Background(), "Hello"); err != nil {
		t.Fatal(err)
	}

	backend := &historyBackend{}
	restarted := NewAgentWithHistory(backend, data.NewHistoryStore(path))
	if _, err := restarted.Respond(context.Background(), "Again"); err != nil {
		t.Fatal(err)
	}
	wantRestored := []data.Message{
		{Role: data.UserRole, Content: "Hello"},
		{Role: data.AssistantRole, Content: "reply to Hello"},
	}
	if !reflect.DeepEqual(backend.restored, wantRestored) {
		t.Fatalf("restored %v, want %v", backend.restored, wantRestored)
	}
	stored, err := data.NewHistoryStore(path).Load()
	if err != nil || len(stored) != 4 || stored[2].Content != "Again" {
		t.Fatalf("saved history: %v, error: %v", stored, err)
	}
}
