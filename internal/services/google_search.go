package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"example.com/jarvis/internal/permissions"
	"golang.org/x/net/html"
)

const googleInteractionsURL = "https://generativelanguage.googleapis.com/v1beta/interactions"
const maxSearchResponseBytes = 2 * 1024 * 1024

// SearchCitation identifies a source and its position in one answer block.
type SearchCitation struct {
	Title      string `json:"title"`
	URL        string `json:"url"`
	StartIndex int    `json:"start_index"`
	EndIndex   int    `json:"end_index"`
}

// SearchBlock contains answer text and its associated source citations.
type SearchBlock struct {
	Text        string
	Citations   []SearchCitation
	Suggestions []SearchSuggestion
}

// SearchSuggestion is a Google-provided suggested search link.
type SearchSuggestion struct {
	Text string
	URL  string
}

// GoogleSearch asks Gemini to answer using Google Search grounding.
type GoogleSearch struct {
	gate   *permissions.Gate
	apiKey string
	model  string
	client *http.Client
}

// NewGoogleSearch requires a configured model and API key; no request is sent.
func NewGoogleSearch(gate *permissions.Gate, apiKey, model string) (*GoogleSearch, error) {
	if gate == nil || strings.TrimSpace(apiKey) == "" || strings.TrimSpace(model) == "" {
		return nil, errors.New("Google Search requires a permission gate, Gemini API key, and model")
	}
	return &GoogleSearch{
		gate: gate, apiKey: apiKey, model: model,
		client: &http.Client{
			Transport: &http.Transport{}, Timeout: 90 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// ApprovalTarget describes the exact model and question sent to Google.
// One approved question may cause Gemini to perform multiple searches.
func (s *GoogleSearch) ApprovalTarget(question string) string {
	return fmt.Sprintf("Google Search via Gemini model %q: %s", s.model, question)
}

// Search consumes an approval for the specific question before contacting Google.
func (s *GoogleSearch) Search(ctx context.Context, userID int64, approvalID, question string) ([]SearchBlock, error) {
	if strings.TrimSpace(question) == "" {
		return nil, errors.New("search question is required")
	}
	payload, err := json.Marshal(map[string]any{
		"model": s.model, "input": question, "store": false,
		"tools": []map[string]string{{"type": "google_search"}},
	})
	if err != nil {
		return nil, fmt.Errorf("prepare Google Search: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, googleInteractionsURL, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("prepare Google Search request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("x-goog-api-key", s.apiKey)
	request.Header.Set("Api-Revision", "2026-05-20")
	if err := s.gate.Consume(userID, approvalID,
		[]permissions.Action{permissions.SearchWeb, permissions.NetworkAccess}, s.ApprovalTarget(question)); err != nil {
		return nil, fmt.Errorf("authorize Google Search: %w", err)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("Google Search request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("Google Search returned HTTP status %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSearchResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read Google Search response: %w", err)
	}
	if len(body) > maxSearchResponseBytes {
		return nil, errors.New("Google Search response exceeds the size limit")
	}
	var result struct {
		Status string `json:"status"`
		Steps  []struct {
			Type   string `json:"type"`
			Result []struct {
				SearchSuggestions string `json:"search_suggestions"`
			} `json:"result"`
			Content []struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Annotations []struct {
					Type string `json:"type"`
					SearchCitation
				} `json:"annotations"`
			} `json:"content"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode Google Search response: %w", err)
	}
	if result.Status != "" && result.Status != "completed" {
		return nil, fmt.Errorf("Google Search interaction did not complete: %s", result.Status)
	}
	var blocks []SearchBlock
	var suggestions []SearchSuggestion
	var citationCount int
	for _, step := range result.Steps {
		if step.Type == "google_search_result" {
			for _, result := range step.Result {
				suggestions = append(suggestions, parseSearchSuggestions(result.SearchSuggestions)...)
			}
		}
		if step.Type != "model_output" {
			continue
		}
		for _, content := range step.Content {
			if content.Type != "text" || content.Text == "" {
				continue
			}
			block := SearchBlock{Text: content.Text}
			for _, annotation := range content.Annotations {
				citationURL, err := url.Parse(annotation.URL)
				if annotation.Type == "url_citation" && err == nil && citationURL.Hostname() != "" && citationURL.User == nil && (citationURL.Scheme == "http" || citationURL.Scheme == "https") {
					block.Citations = append(block.Citations, annotation.SearchCitation)
					citationCount++
				}
			}
			blocks = append(blocks, block)
		}
	}
	if len(blocks) == 0 || citationCount == 0 {
		return nil, errors.New("Google Search returned no cited answer")
	}
	if len(suggestions) == 0 {
		return nil, errors.New("Google Search returned no displayable search suggestions")
	}
	blocks[0].Suggestions = suggestions
	return blocks, nil
}

// parseSearchSuggestions retains the link labels and destinations returned by Google.
func parseSearchSuggestions(markup string) []SearchSuggestion {
	tokenizer := html.NewTokenizer(strings.NewReader(markup))
	var suggestions []SearchSuggestion
	var currentURL string
	var label strings.Builder
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return suggestions
		case html.StartTagToken:
			token := tokenizer.Token()
			if token.Data != "a" {
				continue
			}
			currentURL = ""
			label.Reset()
			for _, attribute := range token.Attr {
				if attribute.Key == "href" {
					candidate, err := url.Parse(attribute.Val)
					if err == nil && candidate.Hostname() != "" && candidate.User == nil && (candidate.Scheme == "http" || candidate.Scheme == "https") {
						currentURL = candidate.String()
					}
				}
			}
		case html.TextToken:
			if currentURL != "" {
				label.Write(tokenizer.Text())
			}
		case html.EndTagToken:
			name, _ := tokenizer.TagName()
			if string(name) == "a" && currentURL != "" {
				if text := strings.TrimSpace(label.String()); text != "" {
					suggestions = append(suggestions, SearchSuggestion{Text: text, URL: currentURL})
				}
				currentURL = ""
			}
		}
	}
}
