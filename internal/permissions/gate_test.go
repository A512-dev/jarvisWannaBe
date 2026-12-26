package permissions

import (
	"errors"
	"testing"
	"time"
)

func TestGateRequiresApprovalForExactAction(t *testing.T) {
	gate, err := NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	actions := []Action{SearchWeb, NetworkAccess}
	request, err := gate.Create(42, actions, "search: weather")
	if err != nil || request.ApprovalsRequired != 1 {
		t.Fatalf("request: %+v, error: %v", request, err)
	}
	if err := gate.Consume(42, request.ID, actions, request.Target); !errors.Is(err, ErrNotApproved) {
		t.Fatalf("expected approval requirement, got %v", err)
	}
	if _, err := gate.Approve(99, request.ID, "confirmation-1", 1); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected unauthorized error, got %v", err)
	}
	if _, err := gate.Approve(42, request.ID, "confirmation-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := gate.Consume(42, request.ID, actions, "search: different"); !errors.Is(err, ErrMismatch) {
		t.Fatalf("expected mismatch, got %v", err)
	}
	if err := gate.Consume(42, request.ID, actions, request.Target); err != nil {
		t.Fatal(err)
	}
	if err := gate.Consume(42, request.ID, actions, request.Target); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected single-use request, got %v", err)
	}
}

func TestGateHigherRiskRequiresTwoDistinctConfirmations(t *testing.T) {
	gate, err := NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	actions := []Action{ModifyCart, NetworkAccess}
	request, err := gate.Create(42, actions, "https://shop.example/cart")
	if err != nil || request.ApprovalsRequired != 2 {
		t.Fatalf("request: %+v, error: %v", request, err)
	}
	if _, err := gate.Approve(42, request.ID, "first", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Approve(42, request.ID, "first", 2); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("expected duplicate confirmation error, got %v", err)
	}
	if _, err := gate.Approve(42, request.ID, "another-click", 1); !errors.Is(err, ErrApprovalStep) {
		t.Fatalf("expected old approval button to be rejected, got %v", err)
	}
	if err := gate.Consume(42, request.ID, actions, request.Target); !errors.Is(err, ErrNotApproved) {
		t.Fatalf("expected second confirmation requirement, got %v", err)
	}
	if _, err := gate.Approve(42, request.ID, "second", 2); err != nil {
		t.Fatal(err)
	}
	if err := gate.Consume(42, request.ID, actions, request.Target); err != nil {
		t.Fatal(err)
	}
}

func TestGateRejectsBlockedDeniedAndExpiredRequests(t *testing.T) {
	gate, err := NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Create(42, []Action{"unknown"}, "target"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("expected blocked error, got %v", err)
	}
	if _, err := gate.Create(99, []Action{NetworkAccess}, "target"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected unauthorized error, got %v", err)
	}
	request, err := gate.Create(42, []Action{NetworkAccess}, "target")
	if err != nil {
		t.Fatal(err)
	}
	if err := gate.Deny(42, request.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Approve(42, request.ID, "confirmation", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected denied request to be gone, got %v", err)
	}
	request, err = gate.Create(42, []Action{NetworkAccess}, "target")
	if err != nil {
		t.Fatal(err)
	}
	gate.now = func() time.Time { return request.ExpiresAt }
	if _, err := gate.Approve(42, request.ID, "confirmation", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected expired request to be gone, got %v", err)
	}
}
