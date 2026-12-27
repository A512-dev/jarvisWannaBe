package permissions

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	ErrUnauthorized = errors.New("user is not authorized")
	ErrBlocked      = errors.New("action is blocked")
	ErrNotFound     = errors.New("approval request not found or expired")
	ErrNotApproved  = errors.New("action has not received enough approvals")
	ErrMismatch     = errors.New("action does not match approval request")
	ErrDuplicate    = errors.New("confirmation was already used")
	ErrApprovalStep = errors.New("confirmation is for the wrong approval step")
)

// Request describes an action awaiting authorization.
type Request struct {
	ID                string
	Actions           []Action
	Target            string
	Tier              Tier
	ApprovalsRequired int
	ApprovalsReceived int
	ExpiresAt         time.Time
}

type pendingRequest struct {
	request       Request
	confirmations map[string]struct{}
}

// Gate manages single-use approvals in memory for one authorized user.
type Gate struct {
	mu       sync.Mutex
	userID   int64
	ttl      time.Duration
	requests map[string]*pendingRequest
	now      func() time.Time
}

// NewGate requires an authorized user and a positive approval lifetime.
func NewGate(userID int64, ttl time.Duration) (*Gate, error) {
	if userID <= 0 || ttl <= 0 {
		return nil, errors.New("authorized user ID and approval lifetime must be positive")
	}
	return &Gate{userID: userID, ttl: ttl, requests: make(map[string]*pendingRequest), now: time.Now}, nil
}

// Create records the exact actions and target for an approval request.
func (g *Gate) Create(userID int64, actions []Action, target string) (Request, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if userID != g.userID {
		return Request{}, ErrUnauthorized
	}
	if strings.TrimSpace(target) == "" {
		return Request{}, errors.New("approval target is required")
	}
	tier := ClassifyAll(actions...)
	if tier == Blocked {
		return Request{}, ErrBlocked
	}
	for id, request := range g.requests {
		if !g.now().Before(request.request.ExpiresAt) {
			delete(g.requests, id)
		}
	}
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return Request{}, fmt.Errorf("create approval ID: %w", err)
	}
	approvals := 0
	if tier == Approval {
		approvals = 1
	} else if tier == HighRiskApproval {
		approvals = 2
	}
	request := Request{
		ID: hex.EncodeToString(idBytes[:]), Actions: slices.Clone(actions), Target: target,
		Tier: tier, ApprovalsRequired: approvals, ExpiresAt: g.now().Add(g.ttl),
	}
	g.requests[request.ID] = &pendingRequest{request: request, confirmations: make(map[string]struct{})}
	if slices.Contains(actions, SearchFood) {
		id := request.ID
		time.AfterFunc(g.ttl, func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			delete(g.requests, id)
		})
	}
	return copyRequest(request), nil
}

// Approve records a distinct confirmation from the authorized user.
func (g *Gate) Approve(userID int64, id, confirmationID string, step int) (Request, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if userID != g.userID {
		return Request{}, ErrUnauthorized
	}
	request, err := g.pending(id)
	if err != nil {
		return Request{}, err
	}
	if strings.TrimSpace(confirmationID) == "" {
		return Request{}, errors.New("confirmation ID is required")
	}
	if _, exists := request.confirmations[confirmationID]; exists {
		return Request{}, ErrDuplicate
	}
	if request.request.ApprovalsReceived >= request.request.ApprovalsRequired {
		return Request{}, errors.New("request already has enough approvals")
	}
	if step != request.request.ApprovalsReceived+1 {
		return Request{}, ErrApprovalStep
	}
	request.confirmations[confirmationID] = struct{}{}
	request.request.ApprovalsReceived++
	return copyRequest(request.request), nil
}

// Deny removes a request without allowing the action.
func (g *Gate) Deny(userID int64, id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if userID != g.userID {
		return ErrUnauthorized
	}
	if _, err := g.pending(id); err != nil {
		return err
	}
	delete(g.requests, id)
	return nil
}

// Consume permits a matching approved action once.
func (g *Gate) Consume(userID int64, id string, actions []Action, target string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if userID != g.userID {
		return ErrUnauthorized
	}
	request, err := g.pending(id)
	if err != nil {
		return err
	}
	if request.request.Target != target || !slices.Equal(request.request.Actions, actions) {
		return ErrMismatch
	}
	if request.request.ApprovalsReceived < request.request.ApprovalsRequired {
		return ErrNotApproved
	}
	delete(g.requests, id)
	return nil
}

func (g *Gate) pending(id string) (*pendingRequest, error) {
	request, exists := g.requests[id]
	if !exists {
		return nil, ErrNotFound
	}
	if !g.now().Before(request.request.ExpiresAt) {
		delete(g.requests, id)
		return nil, ErrNotFound
	}
	return request, nil
}

func copyRequest(request Request) Request {
	request.Actions = slices.Clone(request.Actions)
	return request
}
