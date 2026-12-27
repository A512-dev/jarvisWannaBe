package services

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

func (f *WebFlow) AskPage(ctx context.Context, question string) (string, error) {
	f.mu.Lock()
	page := f.lastPage
	f.mu.Unlock()
	if page == "" || f.agent == nil {
		return "", errors.New("read a page first with /read URL")
	}
	return f.answerPage(ctx, question, page)
}

func (f *WebFlow) answerPage(ctx context.Context, question, page string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	source, body, _ := strings.Cut(page, "\n\n")
	prompt, err := json.Marshal(map[string]string{
		"question": question, "source": source, "untrusted_page_excerpts": pageExcerpts(body, question),
	})
	if err != nil {
		return "", err
	}
	reply, err := f.agent.respond(ctx, question+"\n"+source, string(prompt))
	if err != nil {
		return "", errors.New("page downloaded, but Codex could not answer")
	}
	return reply, nil
}

// Keep the opening and rank remaining passages by distinct question words.
// Bound the model input even when the page contains megabytes of text.
func pageExcerpts(body, question string) string {
	const width = 3000
	const limit = 12
	if len(body) <= width*limit {
		return body
	}
	words := make(map[string]bool)
	for _, word := range strings.Fields(strings.ToLower(question)) {
		word = strings.Trim(word, ".,?!؟،:;")
		if utf8.RuneCountInString(word) >= 3 {
			words[word] = true
		}
		if len(words) == 16 {
			break
		}
	}
	type passage struct{ start, score int }
	var parts []passage
	for start := 0; start < len(body); {
		end := min(start+width, len(body))
		for end < len(body) && !utf8.RuneStart(body[end]) {
			end++
		}
		chunk := strings.ToLower(body[start:end])
		score := 0
		for word := range words {
			if strings.Contains(chunk, word) {
				score++
			}
		}
		parts = append(parts, passage{start, score})
		start = end
	}
	parts[0].score = len(words) + 1
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].score > parts[j].score })
	parts = parts[:min(len(parts), limit)]
	sort.Slice(parts, func(i, j int) bool { return parts[i].start < parts[j].start })
	var result strings.Builder
	for _, part := range parts {
		end := min(part.start+width, len(body))
		for end < len(body) && !utf8.RuneStart(body[end]) {
			end++
		}
		result.WriteString(body[part.start:end])
		result.WriteString("\n…\n")
	}
	return result.String()
}
