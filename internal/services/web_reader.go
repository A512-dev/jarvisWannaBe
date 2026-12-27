package services

import (
	"bufio"
	"context"
	"crypto/tls"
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
	"unicode"

	"example.com/jarvis/internal/permissions"
	"golang.org/x/net/html"
)

const maxPageBytes = 8 * 1024 * 1024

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
	Truncated   bool
}

// WebReader reads a specific URL after a matching one-use network approval.
type WebReader struct {
	gate       *permissions.Gate
	client     *http.Client
	fallback   *http.Client
	proxyOn403 bool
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

// NewWebReaderWithProxy retries the same approved GET once through V2Ray.
func NewWebReaderWithProxy(gate *permissions.Gate, proxy *url.URL, on403 bool) *WebReader {
	reader := NewWebReader(gate)
	if proxy == nil {
		return reader
	}
	fallback := *reader.client
	fallback.Transport = &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return dialPublic(ctx, network, address, func(ctx context.Context, network, target string) (net.Conn, error) {
				return connectProxy(ctx, proxy.Host, target)
			})
		},
	}
	reader.fallback = &fallback
	reader.proxyOn403 = on403
	return reader
}

// CONNECT to the checked IP so the proxy cannot resolve the host to a private
// address. The original URL still controls the Host header and TLS verification.
func connectProxy(ctx context.Context, proxy, target string) (net.Conn, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", proxy)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		conn.Close()
		return nil, err
	}
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target}
	if err := req.Write(conn); err != nil {
		conn.Close()
		return nil, err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		conn.Close()
		return nil, fmt.Errorf("proxy CONNECT returned HTTP %d", resp.StatusCode)
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func (r *WebReader) fetch(req *http.Request) (*http.Response, error) {
	resp, err := r.client.Do(req)
	if r.fallback == nil || req.Context().Err() != nil {
		return resp, err
	}
	if err == nil {
		if !r.proxyOn403 || resp.StatusCode != http.StatusForbidden {
			return resp, nil
		}
		resp.Body.Close()
	} else {
		var certErr *tls.CertificateVerificationError
		if errors.As(err, &certErr) || errors.Is(err, errNoPublicAddress) {
			return nil, err
		}
	}
	return r.fallback.Do(req.Clone(req.Context()))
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
	response, err := r.fetch(request)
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
	if response.StatusCode == http.StatusForbidden {
		return WebPage{}, errors.New("HTTP 403 Forbidden. The site refused this request. Jarvis cannot run browser challenges or sign in.")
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
	truncated := len(body) > maxPageBytes
	if truncated {
		body = body[:maxPageBytes]
	}
	return WebPage{URL: address, ContentType: contentType, Content: string(body), Truncated: truncated}, nil
}

func validateWebURL(address string) error {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		strings.Contains(address, "\\") || strings.IndexFunc(address, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) >= 0 {
		return errors.New("website URL must be an HTTP or HTTPS URL without credentials")
	}
	if ip, err := netip.ParseAddr(parsed.Hostname()); err == nil && !isPublicAddress(ip) {
		return errNoPublicAddress
	}
	return nil
}

// Text extracts readable text without treating page content as instructions.
func (p WebPage) Text() (string, error) {
	return p.extract(false)
}

func (p WebPage) extract(withLinks bool) (string, error) {
	if p.ContentType == "text/plain" {
		return strings.TrimSpace(p.Content), nil
	}
	if p.ContentType != "text/html" {
		return "", errors.New("unsupported website content type")
	}
	tokenizer := html.NewTokenizer(strings.NewReader(p.Content))
	base, _ := url.Parse(p.URL)
	links := 0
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
			name, attrs := tokenizer.TagName()
			if withLinks && string(name) == "title" && (hiddenTag == "" || hiddenTag == "head") {
				if tokenizer.Next() == html.TextToken {
					words = append(words, "Page title:", strings.TrimSpace(string(tokenizer.Text())), "\n")
				}
				continue
			}
			if withLinks && base != nil && hiddenTag == "" && string(name) == "a" && links < 200 {
				for attrs {
					key, value, more := tokenizer.TagAttr()
					attrs = more
					if string(key) != "href" || len(value) > 512 || len(value) == 0 || value[0] == '#' {
						continue
					}
					link, err := base.Parse(string(value))
					if err == nil && link.Host == base.Host && link.Scheme == base.Scheme && validateWebURL(link.String()) == nil {
						words = append(words, "["+link.String()+"]")
						links++
					}
					break
				}
			}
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
	var dialer net.Dialer
	return dialPublic(ctx, network, address, dialer.DialContext)
}

var errNoPublicAddress = errors.New("website has no public address")

func dialPublic(ctx context.Context, network, address string, dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	lastErr := errNoPublicAddress
	for _, ip := range addresses {
		ip = ip.Unmap()
		if !isPublicAddress(ip) {
			continue
		}
		conn, err := dial(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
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
