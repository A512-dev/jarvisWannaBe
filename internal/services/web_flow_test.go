package services

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/jarvis/internal/permissions"
)

func TestWebFlowRequiresAuthorizedApproval(t *testing.T) {
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	reader := NewWebReader(gate)
	calls := 0
	reader.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader("<p>Hello</p>"))}, nil
	})
	flow := NewWebFlow(gate, reader, nil)
	request, err := flow.RequestRead(42, "https://example.com/")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := flow.Approve(context.Background(), 99, request.ID, "confirmation-1", 1); !errors.Is(err, permissions.ErrUnauthorized) || calls != 0 {
		t.Fatalf("unauthorized approval error = %v, calls = %d", err, calls)
	}
	result, complete, err := flow.Approve(context.Background(), 42, request.ID, "confirmation-2", 1)
	if err != nil || !complete || !strings.Contains(result, "Hello") || calls != 1 {
		t.Fatalf("result = %q, complete = %v, error = %v, calls = %d", result, complete, err, calls)
	}
	if _, _, err := flow.Approve(context.Background(), 42, request.ID, "confirmation-3", 1); !errors.Is(err, permissions.ErrNotFound) || calls != 1 {
		t.Fatalf("repeated approval error = %v, calls = %d", err, calls)
	}
}

func TestWebFlowDenialAndMissingSearch(t *testing.T) {
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	flow := NewWebFlow(gate, NewWebReader(gate), nil)
	if _, err := flow.RequestSearch(42, "question"); err == nil {
		t.Fatal("expected search to be unavailable without credentials")
	}
	request, err := flow.RequestRead(42, "https://example.com/")
	if err != nil {
		t.Fatal(err)
	}
	if err := flow.Deny(42, request.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := flow.Approve(context.Background(), 42, request.ID, "confirmation", 1); !errors.Is(err, permissions.ErrNotFound) {
		t.Fatalf("expected denied request to be gone, got %v", err)
	}
}
