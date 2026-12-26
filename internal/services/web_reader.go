package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"example.com/jarvis/internal/permissions"
	"golang.org/x/net/html"
)

const maxPageBytes = 1024 * 1024

var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

// WebPage contains the text or HTML returned by a website.
type WebPage struct {
	URL         string
	ContentType string
	Content     string
}

// WebReader reads a specific URL after a matching one-use network approval.
type WebReader struct {
	gate   *permissions.Gate
	client *http.Client
}

func NewWebReader(gate *permissions.Gate) *WebReader {
	transport := &http.Transport{
		DialContext: publicDialContext,
	}
	return &WebReader{
		gate: gate,
		client: &http.Client{
			Transport: transport,
			Timeout:   15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Read consumes approval for this exact URL before making the request.
// Redirects are returned as errors and require a separate approval.
func (r *WebReader) Read(ctx context.Context, userID int64, approvalID, address string) (WebPage, error) {
	if err := validateWebURL(address); err != nil {
		return WebPage{}, err
	}
	if r.gate == nil {
		return WebPage{}, errors.New("website reader requires a permission gate")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return WebPage{}, fmt.Errorf("prepare website request: %w", err)
	}
	request.Header.Set("Accept", "text/html, text/plain")
	if err := r.gate.Consume(userID, approvalID, []permissions.Action{permissions.NetworkAccess}, address); err != nil {
		return WebPage{}, fmt.Errorf("authorize website request: %w", err)
	}
	response, err := r.client.Do(request)
	if err != nil {
		return WebPage{}, fmt.Errorf("read website: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		location, err := response.Location()
		if err == nil && len(location.String()) <= 2000 && validateWebURL(location.String()) == nil {
			return WebPage{}, fmt.Errorf("website redirects to %s; request and approve that URL separately", location.String())
		}
		return WebPage{}, errors.New("website redirected; the new URL requires separate approval")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return WebPage{}, fmt.Errorf("website returned HTTP status %d", response.StatusCode)
	}
	contentType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || (contentType != "text/html" && contentType != "text/plain") {
		return WebPage{}, errors.New("website response is not HTML or plain text")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxPageBytes+1))
	if err != nil {
		return WebPage{}, fmt.Errorf("read website body: %w", err)
	}
	if len(body) > maxPageBytes {
		return WebPage{}, errors.New("website response exceeds the size limit")
	}
	return WebPage{URL: address, ContentType: contentType, Content: string(body)}, nil
}

func validateWebURL(address string) error {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("website URL must be an HTTP or HTTPS URL without credentials")
	}
	return nil
}

// Text extracts readable text without treating page content as instructions.
func (p WebPage) Text() (string, error) {
	if p.ContentType == "text/plain" {
		return strings.TrimSpace(p.Content), nil
	}
	if p.ContentType != "text/html" {
		return "", errors.New("unsupported website content type")
	}
	tokenizer := html.NewTokenizer(strings.NewReader(p.Content))
	var words []string
	hiddenTag := ""
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			if err := tokenizer.Err(); err != nil && err != io.EOF {
				return "", fmt.Errorf("extract website text: %w", err)
			}
			return strings.Join(words, " "), nil
		case html.StartTagToken:
			name, _ := tokenizer.TagName()
			if hiddenTag == "" && (string(name) == "head" || string(name) == "script" || string(name) == "style" || string(name) == "noscript") {
				hiddenTag = string(name)
			}
		case html.EndTagToken:
			name, _ := tokenizer.TagName()
			if hiddenTag == string(name) {
				hiddenTag = ""
			}
		case html.TextToken:
			if hiddenTag == "" {
				words = append(words, strings.Fields(string(tokenizer.Text()))...)
			}
		}
	}
}

// Resolve and connect to a public address directly, avoiding DNS rebinding
// between an address check and the connection.
func publicDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	var dialer net.Dialer
	for _, ip := range addresses {
		ip = ip.Unmap()
		if !isPublicAddress(ip) {
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, errors.New("website has no reachable public address")
}

func isPublicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, prefix := range nonPublicPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
