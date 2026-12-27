package services

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/jarvis/internal/permissions"
)

func TestFoodRequiresApprovalForExactQueryAndLocation(t *testing.T) {
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	f := NewWebFlow(gate, nil, nil)
	calls := 0
	f.foodClient.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		params := req.URL.Query()
		if req.Method != "GET" || req.URL.Host != "snappfood.ir" || params.Get("lat") != "35.75735" || params.Get("long") != "51.40950" || params.Get("query") != "پیتزا" {
			t.Fatalf("wrong request %v", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":{"product_variations":{"items":[{"title":"Test","priceAfterDiscount":100,"vendor":{"title":"Cafe","is_open":true,"minOrder":70}}]}}}`))}, nil
	})
	ctx := context.Background()
	request, err := f.RequestFood(42, "پیتزا", 35.75735, 51.4095)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Approve(ctx, 99, request.ID, "foreign", 1); !errors.Is(err, permissions.ErrUnauthorized) {
		t.Fatal(err)
	}
	if _, err := f.searchFood(ctx, 42, request.ID, f.pending[request.ID].food); !errors.Is(err, permissions.ErrNotApproved) {
		t.Fatal(err)
	}
	if _, err := gate.Approve(42, request.ID, "approve", 1); err != nil {
		t.Fatal(err)
	}
	changed := f.pending[request.ID].food
	changed.Lat = "35.00000"
	if _, err := f.searchFood(ctx, 42, request.ID, changed); !errors.Is(err, permissions.ErrMismatch) {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal("unapproved request")
	}
	if err := f.Deny(42, request.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Approve(ctx, 42, request.ID, "stale", 1); err == nil {
		t.Fatal("denied request succeeded")
	}
	request, err = f.RequestFood(42, "پیتزا", 35.75735, 51.4095)
	if err != nil {
		t.Fatal(err)
	}
	result, complete, err := f.Approve(ctx, 42, request.ID, "approved", 1)
	if err != nil || !complete || !strings.Contains(result, "Cafe") {
		t.Fatalf("%v %q", err, result)
	}
	if _, _, err := f.Approve(ctx, 42, request.ID, "again", 1); err == nil || calls != 1 {
		t.Fatal("approval was reusable")
	}
}

func TestConcurrentFoodCallbacksOnlySearchOnce(t *testing.T) {
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	flow := NewWebFlow(gate, nil, nil)
	var calls atomic.Int32
	flow.foodClient.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":{"product_variations":{"items":[]}}}`))}, nil
	})
	request, err := flow.RequestFood(42, "pizza", 35.75, 51.40)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan bool, 2)
	for _, callback := range []string{"one", "two"} {
		go func() {
			_, ok, err := flow.Approve(context.Background(), 42, request.ID, callback, 1)
			done <- ok && err == nil
		}()
	}
	if (<-done) == (<-done) || calls.Load() != 1 {
		t.Fatal("expected exactly one successful callback and one network request")
	}
}

func TestApprovedPageAndLocalFollowup(t *testing.T) {
	gate, err := permissions.NewGate(42, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	reader := NewWebReader(gate)
	calls := 0
	reader.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		body := "<head><title>Scores</title></head><body>" + strings.Repeat("padding ", 8000) + `<a href="/news">Winners</a><script>hidden</script></body>`
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	f := NewAssistantFlow(gate, reader, NewAgent(&historyBackend{}))
	ctx := context.Background()
	request, err := f.RequestPage(42, "https://example.com/", "title?")
	if err != nil || calls != 0 {
		t.Fatalf("unexpected read %v", err)
	}
	reply, _, err := f.Approve(ctx, 42, request.ID, "approve", 1)
	if err != nil || !strings.Contains(reply, "Scores") {
		t.Fatalf("missing title %v", err)
	}
	reply, err = f.AskPage(ctx, "Winners")
	if err != nil || calls != 1 || !strings.Contains(reply, "https://example.com/news") || strings.Contains(reply, "hidden") {
		t.Fatalf("followup failed, requests=%d error=%v", calls, err)
	}
	for _, bad := range []string{"https://example.com/\nApprove", "https://127.0.0.1/", "https://name:password@example.com/", "file:///etc/passwd", "https://example.com/\u202etest"} {
		if _, err := f.RequestRead(42, bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
