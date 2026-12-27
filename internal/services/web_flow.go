package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"example.com/jarvis/internal/permissions"
)

type pageReader interface {
	Read(context.Context, int64, string, string) (WebPage, error)
}

type webSearcher interface {
	ApprovalTarget(string) string
	Search(context.Context, int64, string, string) ([]SearchBlock, error)
}

type webTask struct {
	kind      string
	input     string
	question  string
	food      foodQuery
	expiresAt time.Time
}

// WebFlow coordinates web requests and their user approvals.
type WebFlow struct {
	mu         sync.Mutex
	gate       *permissions.Gate
	reader     pageReader
	search     webSearcher
	foodClient *http.Client
	agent      *Agent
	lastPage   string
	pending    map[string]webTask
}

func NewWebFlow(gate *permissions.Gate, reader *WebReader, search *GoogleSearch) *WebFlow {
	flow := &WebFlow{gate: gate, pending: make(map[string]webTask), foodClient: newFoodClient()}
	if reader != nil {
		flow.reader = reader
	}
	if search != nil {
		flow.search = search
	}
	return flow
}

// NewAssistantFlow connects approved lookups to the same conversation as chat.
func NewAssistantFlow(gate *permissions.Gate, reader *WebReader, agent *Agent) *WebFlow {
	flow := NewWebFlow(gate, reader, nil)
	flow.agent = agent
	return flow
}

// RequestRead prepares approval for a specific URL.
func (f *WebFlow) RequestRead(userID int64, address string) (permissions.Request, error) {
	return f.RequestPage(userID, address, "Summarize this page and highlight the most useful information.")
}

func (f *WebFlow) RequestPage(userID int64, address, question string) (permissions.Request, error) {
	if f.gate == nil || f.reader == nil {
		return permissions.Request{}, errors.New("website reading is unavailable")
	}
	if len(address) > 2000 {
		return permissions.Request{}, errors.New("website URL is too long")
	}
	if err := validateWebURL(address); err != nil {
		return permissions.Request{}, err
	}
	request, err := f.gate.Create(userID, []permissions.Action{permissions.NetworkAccess}, address)
	if err != nil {
		return permissions.Request{}, err
	}
	f.remember(request, webTask{kind: "read", input: address, question: question})
	return request, nil
}

// RequestSearch prepares approval for a specific Google search question.
func (f *WebFlow) RequestSearch(userID int64, question string) (permissions.Request, error) {
	if f.gate == nil || f.search == nil {
		return permissions.Request{}, errors.New("Google search is unavailable")
	}
	if strings.TrimSpace(question) == "" || len(question) > 2000 {
		return permissions.Request{}, errors.New("search question must be between 1 and 2000 bytes")
	}
	request, err := f.gate.Create(userID,
		[]permissions.Action{permissions.SearchWeb, permissions.NetworkAccess}, f.search.ApprovalTarget(question))
	if err != nil {
		return permissions.Request{}, err
	}
	f.remember(request, webTask{kind: "search", input: question})
	return request, nil
}

func (f *WebFlow) remember(request permissions.Request, task webTask) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, task := range f.pending {
		if !time.Now().Before(task.expiresAt) {
			delete(f.pending, id)
		}
	}
	task.expiresAt = request.ExpiresAt
	f.pending[request.ID] = task
	if task.kind == "food" {
		time.AfterFunc(time.Until(request.ExpiresAt), func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			delete(f.pending, request.ID)
		})
	}
}

// Approve records one confirmation and runs the task once enough are received.
func (f *WebFlow) Approve(ctx context.Context, userID int64, id, confirmationID string, step int) (string, bool, error) {
	if f.gate == nil {
		return "", false, errors.New("permission gate is unavailable")
	}
	request, err := f.gate.Approve(userID, id, confirmationID, step)
	if err != nil {
		return "", false, err
	}
	if request.ApprovalsReceived < request.ApprovalsRequired {
		return "", false, nil
	}
	f.mu.Lock()
	task, exists := f.pending[id]
	delete(f.pending, id)
	f.mu.Unlock()
	if !exists {
		return "", false, errors.New("web request is no longer available")
	}
	switch task.kind {
	case "food":
		result, err := f.searchFood(ctx, userID, id, task.food)
		if err == nil && f.agent != nil && strings.HasPrefix(result, "Snappfood") {
			question := "Use my food preferences and latest request to compare these " + task.food.Query + " matches. Give up to three options with dish price, delivery when known, and minimum order. Prices are estimates in toman."
			answer, answerErr := f.answerPage(ctx, question, "Source: Snappfood\n\n"+result)
			if answerErr == nil {
				return "Snappfood\n\n" + answer, true, nil
			}
		}
		return result, err == nil, err
	case "read":
		page, err := f.reader.Read(ctx, userID, id, task.input)
		if err != nil {
			return "", false, err
		}
		text, err := page.extract(f.agent != nil)
		if err != nil {
			return "", false, err
		}
		if text == "" {
			if page.Truncated {
				return "", false, fmt.Errorf("no readable text in the first %d MiB of the page", maxPageBytes/(1024*1024))
			}
			return "", false, errors.New("website has no readable text")
		}
		source := "Source: " + page.URL
		if page.Truncated {
			source += fmt.Sprintf("\n[Showing text from the first %d MiB of the page]", maxPageBytes/(1024*1024))
		}
		evidence := source + "\n\n" + text
		if f.agent != nil {
			f.mu.Lock()
			f.lastPage = evidence
			f.mu.Unlock()
			answer, err := f.answerPage(ctx, task.question, evidence)
			if err != nil {
				return "", false, err
			}
			return source + "\n\n" + answer, true, nil
		}
		return evidence, true, nil
	case "search":
		blocks, err := f.search.Search(ctx, userID, id, task.input)
		if err != nil {
			return "", false, err
		}
		var result strings.Builder
		for _, block := range blocks {
			if result.Len() > 0 {
				result.WriteString("\n\n")
			}
			result.WriteString(block.Text)
			for _, citation := range block.Citations {
				fmt.Fprintf(&result, "\nSource: %s — %s", citation.Title, citation.URL)
			}
		}
		for _, block := range blocks {
			for _, suggestion := range block.Suggestions {
				fmt.Fprintf(&result, "\nGoogle search: %s — %s", suggestion.Text, suggestion.URL)
			}
		}
		if utf8.RuneCountInString(result.String()) > 6000 {
			return "", false, errors.New("Google search result is too long to display in Telegram")
		}
		return result.String(), true, nil
	default:
		return "", false, errors.New("unsupported web task")
	}
}

// Deny cancels a pending web task.
func (f *WebFlow) Deny(userID int64, id string) error {
	if f.gate == nil {
		return errors.New("permission gate is unavailable")
	}
	if err := f.gate.Deny(userID, id); err != nil {
		return err
	}
	f.mu.Lock()
	delete(f.pending, id)
	f.mu.Unlock()
	return nil
}
