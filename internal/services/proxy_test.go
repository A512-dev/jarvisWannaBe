package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestWebProxyTunnel(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "CONNECT" || req.Host != "1.1.1.1:80" {
			t.Errorf("unexpected proxy request %s %s", req.Method, req.Host)
			w.WriteHeader(400)
			return
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		fmt.Fprint(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
		get, err := http.ReadRequest(rw.Reader)
		if err != nil {
			t.Error(err)
			return
		}
		if get.Method != "GET" || get.RequestURI != "/test" {
			t.Errorf("unexpected tunneled request %v", get)
		}
		fmt.Fprint(conn, "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: 2\r\n\r\nok")
	}))
	defer proxy.Close()
	addr, _ := url.Parse(proxy.URL)
	reader := NewWebReaderWithProxy(nil, addr, false)
	reader.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})
	req, _ := http.NewRequest("GET", "http://1.1.1.1/test", nil)
	resp, err := reader.fetch(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || string(body) != "ok" {
		t.Fatalf("proxy response %q, error %v", body, err)
	}
	private, _ := http.NewRequest("GET", "http://127.0.0.1/test", nil)
	if _, err := reader.fetch(private); !errors.Is(err, errNoPublicAddress) {
		t.Fatalf("expected private address rejection, got %v", err)
	}
}

func TestWebProxyStatusPolicy(t *testing.T) {
	for _, tt := range []struct {
		status    int
		on403     bool
		wantProxy bool
	}{{200, true, false}, {302, true, false}, {403, false, false}, {403, true, true}, {500, true, false}} {
		proxied := false
		reader := NewWebReaderWithProxy(nil, &url.URL{}, tt.on403)
		reader.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tt.status, Body: http.NoBody}, nil
		})
		reader.fallback.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
			proxied = true
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		})
		req, _ := http.NewRequest("GET", "https://example.com/", nil)
		resp, err := reader.fetch(req)
		if err != nil || proxied != tt.wantProxy {
			t.Fatalf("case %+v: proxied=%v, error=%v", tt, proxied, err)
		}
		resp.Body.Close()
	}
}

func TestCodexProxyRetry(t *testing.T) {
	for _, tt := range []struct {
		kind      string
		status    string
		on403     bool
		wantRetry bool
	}{
		{"httpConnectionFailed", "null", false, true},
		{"responseStreamConnectionFailed", "403", false, false},
		{"responseStreamConnectionFailed", "403", true, true},
		{"httpConnectionFailed", "401", true, false},
		{"responseStreamDisconnected", "null", true, false},
	} {
		server := strings.NewReader(fmt.Sprintf(`{"id":2,"result":{"turn":{"id":"t"}}}
{"method":"error","params":{"threadId":"s","turnId":"t","error":{"codexErrorInfo":{"%s":{"httpStatusCode":%s}}}}}`, tt.kind, tt.status))
		session := newCodexSession(&bytes.Buffer{}, server)
		session.threadID = "s"
		session.allowFallback = true
		session.proxyOn403 = tt.on403
		_, err := session.turn("test")
		if errors.Is(err, errCodexConnect) != tt.wantRetry {
			t.Fatalf("case %+v: %v", tt, err)
		}
	}
}
