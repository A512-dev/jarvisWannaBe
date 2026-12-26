package data

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestHistorySurvivesNewStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "conversation.json")
	store := NewHistoryStore(path)
	initial, err := store.Load()
	if err != nil || len(initial) != 0 {
		t.Fatalf("initial history: %v, error: %v", initial, err)
	}
	messages := []Message{
		{Role: UserRole, Content: "Hello"},
		{Role: AssistantRole, Content: "Hi"},
	}
	if err := store.Save(messages); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewHistoryStore(path).Load()
	if err != nil || !reflect.DeepEqual(loaded, messages) {
		t.Fatalf("loaded history: %v, error: %v", loaded, err)
	}
	messages = append(messages, Message{Role: UserRole, Content: "Remember me?"})
	if err := store.Save(messages); err != nil {
		t.Fatal(err)
	}
	loaded, err = NewHistoryStore(path).Load()
	if err != nil || !reflect.DeepEqual(loaded, messages) {
		t.Fatalf("updated history: %v, error: %v", loaded, err)
	}
}

func TestHistoryRejectsCorruptOrInvalidMessages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conversation.json")
	store := NewHistoryStore(path)
	if err := store.Save([]Message{{Role: UserRole, Content: "Keep me"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Save([]Message{{Role: "unknown", Content: "Invalid"}}); err == nil {
		t.Fatal("expected an invalid role error")
	}
	loaded, err := store.Load()
	if err != nil || len(loaded) != 1 || loaded[0].Content != "Keep me" {
		t.Fatalf("existing history was not preserved: %v, error: %v", loaded, err)
	}
	if err := os.WriteFile(path, []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("expected a corrupt history error")
	}
}
