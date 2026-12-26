package services

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/jarvis/internal/permissions"
)

func TestGoogleSearchRequiresApprovalAndReturnsSources(t *testing.T) {
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	search, err := NewGoogleSearch(gate, "test-key", "test-model")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	search.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		if request.URL.String() != googleInteractionsURL || request.Header.Get("x-goog-api-key") != "test-key" {
			t.Error("request has incorrect endpoint or authentication")
		}
		var payload struct {
			Model string `json:"model"`
			Input string `json:"input"`
			Store bool   `json:"store"`
			Tools []struct {
				Type string `json:"type"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload.Model != "test-model" || payload.Input != "Weather?" || payload.Store || len(payload.Tools) != 1 || payload.Tools[0].Type != "google_search" {
			t.Fatalf("unexpected search payload: %+v", payload)
		}
		body := `{"status":"completed","steps":[{"type":"google_search_result","result":[{"search_suggestions":"<a href=\"https://www.google.com/search?q=weather\">weather</a>"}]},{"type":"model_output","content":[{"type":"text","text":"It is sunny.","annotations":[{"type":"url_citation","url":"https://example.com/weather","title":"Weather","start_index":0,"end_index":12}]}]}]}`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	question := "Weather?"
	actions := []permissions.Action{permissions.SearchWeb, permissions.NetworkAccess}
	request, err := gate.Create(42, actions, search.ApprovalTarget(question))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := search.Search(context.Background(), 42, request.ID, question); !errors.Is(err, permissions.ErrNotApproved) || calls != 0 {
		t.Fatalf("unapproved search error = %v, calls = %d", err, calls)
	}
	if _, err := gate.Approve(42, request.ID, "confirmation-1", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := search.Search(context.Background(), 42, request.ID, "Different?"); !errors.Is(err, permissions.ErrMismatch) || calls != 0 {
		t.Fatalf("different question error = %v, calls = %d", err, calls)
	}
	blocks, err := search.Search(context.Background(), 42, request.ID, question)
	if err != nil || len(blocks) != 1 || blocks[0].Text != "It is sunny." || len(blocks[0].Citations) != 1 || blocks[0].Citations[0].URL != "https://example.com/weather" || len(blocks[0].Suggestions) != 1 || blocks[0].Suggestions[0].URL != "https://www.google.com/search?q=weather" || calls != 1 {
		t.Fatalf("blocks = %+v, error = %v, calls = %d", blocks, err, calls)
	}
	if _, err := search.Search(context.Background(), 42, request.ID, question); !errors.Is(err, permissions.ErrNotFound) || calls != 1 {
		t.Fatalf("reused approval error = %v, calls = %d", err, calls)
	}
}

func TestGoogleSearchRejectsAnswerWithoutSources(t *testing.T) {
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	search, err := NewGoogleSearch(gate, "test-key", "test-model")
	if err != nil {
		t.Fatal(err)
	}
	search.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		body := `{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"No verified source."}]}]}`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	question := "Question?"
	request, err := gate.Create(42, []permissions.Action{permissions.SearchWeb, permissions.NetworkAccess}, search.ApprovalTarget(question))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Approve(42, request.ID, "confirmation", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := search.Search(context.Background(), 42, request.ID, question); err == nil {
		t.Fatal("expected an error for an answer without sources")
	}
}
