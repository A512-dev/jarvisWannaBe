package services

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"example.com/jarvis/internal/permissions"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestWebFlowReadsLargePages(t *testing.T) {
	for _, tt := range []struct {
		name        string
		body        string
		wantPreview bool
	}{
		{"above the old limit", "<!--" + strings.Repeat("x", 2*1024*1024) + "--><h1>Sports news</h1>", false},
		{"above the current limit", "<h1>Sports news</h1><!--" + strings.Repeat("x", maxPageBytes) + "-->", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gate, err := permissions.NewGate(42, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			reader := NewWebReader(gate)
			reader.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"text/html"}},
					Body:       io.NopCloser(strings.NewReader(tt.body)),
				}, nil
			})
			flow := NewWebFlow(gate, reader, nil)
			request, err := flow.RequestRead(42, "https://example.com/")
			if err != nil {
				t.Fatal(err)
			}
			result, complete, err := flow.Approve(context.Background(), 42, request.ID, "confirmation", 1)
			if err != nil || !complete || !strings.Contains(result, "Sports news") {
				t.Fatalf("complete = %v, result = %q, error = %v", complete, result, err)
			}
			if strings.Contains(result, "Showing text from the first") != tt.wantPreview {
				t.Fatalf("unexpected preview status in %q", result)
			}
		})
	}
}

func TestWebReaderRequiresExactOneUseApproval(t *testing.T) {
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	reader := NewWebReader(gate)
	calls := 0
	reader.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/plain"}}, Body: io.NopCloser(strings.NewReader("Hello"))}, nil
	})
	address := "https://example.com/page"
	request, err := gate.Create(42, []permissions.Action{permissions.NetworkAccess}, address)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Read(context.Background(), 42, request.ID, address); !errors.Is(err, permissions.ErrNotApproved) || calls != 0 {
		t.Fatalf("unapproved read error = %v, calls = %d", err, calls)
	}
	if _, err := gate.Approve(42, request.ID, "confirmation-1", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Read(context.Background(), 42, request.ID, "https://example.com/other"); !errors.Is(err, permissions.ErrMismatch) || calls != 0 {
		t.Fatalf("different URL error = %v, calls = %d", err, calls)
	}
	page, err := reader.Read(context.Background(), 42, request.ID, address)
	if err != nil || page.Content != "Hello" || calls != 1 {
		t.Fatalf("page = %+v, error = %v, calls = %d", page, err, calls)
	}
	if _, err := reader.Read(context.Background(), 42, request.ID, address); !errors.Is(err, permissions.ErrNotFound) || calls != 1 {
		t.Fatalf("reused approval error = %v, calls = %d", err, calls)
	}
}

func TestWebReaderDoesNotFollowRedirects(t *testing.T) {
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	reader := NewWebReader(gate)
	calls := 0
	reader.client.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{
			StatusCode: 302,
			Header:     http.Header{"Location": {"https://other.example/"}},
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    request,
		}, nil
	})
	address := "https://example.com/"
	request, err := gate.Create(42, []permissions.Action{permissions.NetworkAccess}, address)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Approve(42, request.ID, "confirm", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Read(context.Background(), 42, request.ID, address); err == nil || calls != 1 {
		t.Fatalf("redirect error = %v, calls = %d", err, calls)
	}
}

func TestIsPublicAddress(t *testing.T) {
	tests := []struct {
		address string
		public  bool
	}{
		{"8.8.8.8", true},
		{"1.1.1.1", true},
		{"127.0.0.1", false},
		{"10.0.0.1", false},
		{"169.254.169.254", false},
		{"100.64.0.1", false},
		{"::1", false},
		{"::ffff:127.0.0.1", false},
		{"fd00::1", false},
		{"64:ff9b::a00:1", false},
	}
	for _, tt := range tests {
		if got := isPublicAddress(netip.MustParseAddr(tt.address)); got != tt.public {
			t.Errorf("isPublicAddress(%q) = %v, want %v", tt.address, got, tt.public)
		}
	}
}

func TestWebPageTextExtractsVisibleHTML(t *testing.T) {
	page := WebPage{ContentType: "text/html", Content: `<html><head><meta charset="utf-8"><title>Hidden</title></head><body><h1>Hello &amp; welcome</h1><script>hidden()</script><p>Useful text</p></body></html>`}
	text, err := page.Text()
	if err != nil || text != "Hello & welcome Useful text" {
		t.Fatalf("extracted text = %q, error = %v", text, err)
	}
}
