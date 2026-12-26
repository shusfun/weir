package subscription

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/publicnet"
)

const (
	maxUserAgentLen     = 512
	defaultFetchTimeout = 10 * time.Second
	defaultDialTimeout  = 10 * time.Second
	defaultKeepAlive    = 30 * time.Second
)

// HTTPFetcher retrieves subscription payloads while enforcing SSRF protections and body limits.
type HTTPFetcher struct {
	Client    *http.Client
	UserAgent string
}

// ValidateUserAgent rejects overly long User-Agent headers and non-printable ASCII characters.
func ValidateUserAgent(value string) error {
	if len(value) > maxUserAgentLen {
		return errors.New("invalid subscription user agent")
	}
	for _, r := range value {
		if r < 0x20 || r > 0x7e {
			return errors.New("invalid subscription user agent")
		}
	}
	return nil
}

// Fetch downloads the raw subscription body from rawURL.
func (f HTTPFetcher) Fetch(ctx context.Context, rawURL string, allowPrivate bool) ([]byte, error) {
	body, _, err := f.doGet(ctx, rawURL, allowPrivate)
	return body, err
}

// FetchInventory downloads the subscription body along with validated usage metadata headers.
func (f HTTPFetcher) FetchInventory(ctx context.Context, rawURL string, allowPrivate bool) (FetchedInventory, error) {
	body, headers, err := f.doGet(ctx, rawURL, allowPrivate)
	if err != nil {
		return FetchedInventory{}, err
	}
	usage := ParseUsageMetadata(headers.Values("Subscription-Userinfo"))
	return FetchedInventory{Body: body, Usage: usage}, nil
}

func (f HTTPFetcher) doGet(ctx context.Context, rawURL string, allowPrivate bool) ([]byte, http.Header, error) {
	if err := ValidateUserAgent(f.UserAgent); err != nil {
		return nil, nil, err
	}
	target, err := parseAndCheckURL(ctx, rawURL, allowPrivate)
	if err != nil {
		return nil, nil, err
	}

	client := newRestrictedClient(f.Client, allowPrivate)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	ua := f.UserAgent
	if ua == "" {
		ua = UserAgent
	}
	req.Header.Set("User-Agent", ua)

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, nil, fmt.Errorf("subscription upstream returned %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(data) > MaxBodyBytes {
		return nil, nil, fmt.Errorf("subscription body exceeds %d bytes", MaxBodyBytes)
	}
	return data, resp.Header.Clone(), nil
}

// newRestrictedClient always builds its own transport to prevent caller-supplied
// transports or environment proxies from bypassing dial-time address checks.
func newRestrictedClient(caller *http.Client, allowPrivate bool) *http.Client {
	transport := buildSafeTransport(allowPrivate)
	client := &http.Client{
		Timeout:   defaultFetchTimeout,
		Transport: transport,
	}
	var priorRedirect func(*http.Request, []*http.Request) error
	if caller != nil {
		if caller.Timeout > 0 {
			client.Timeout = caller.Timeout
		}
		client.Jar = caller.Jar
		priorRedirect = caller.CheckRedirect
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if priorRedirect != nil {
			if err := priorRedirect(req, via); err != nil {
				return err
			}
		}
		_, err := parseAndCheckURL(req.Context(), req.URL.String(), allowPrivate)
		return err
	}
	return client
}

func buildSafeTransport(allowPrivate bool) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	dialer := &net.Dialer{Timeout: defaultDialTimeout, KeepAlive: defaultKeepAlive}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ip, err := pickDialAddr(ctx, host, allowPrivate)
		if err != nil {
			return nil, err
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	return tr
}

func parseAndCheckURL(ctx context.Context, rawURL string, allowPrivate bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("subscription url must be http or https")
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("subscription url host cannot be empty")
	}
	if _, err := pickDialAddr(ctx, host, allowPrivate); err != nil {
		return nil, err
	}
	return u, nil
}

func pickDialAddr(ctx context.Context, host string, allowPrivate bool) (netip.Addr, error) {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return netip.Addr{}, errors.New("subscription url host cannot be empty")
	}
	if literal, err := netip.ParseAddr(strings.Trim(trimmed, "[]")); err == nil {
		if !allowPrivate && !publicnet.Public(literal) {
			return netip.Addr{}, errors.New("subscription url resolves to private or local address")
		}
		return literal, nil
	}
	resolved, err := net.DefaultResolver.LookupIPAddr(ctx, trimmed)
	if err != nil {
		return netip.Addr{}, err
	}
	if len(resolved) == 0 {
		return netip.Addr{}, errors.New("subscription url host has no addresses")
	}
	for _, candidate := range resolved {
		addr, ok := netip.AddrFromSlice(candidate.IP)
		if !ok {
			continue
		}
		if allowPrivate || publicnet.Public(addr) {
			return addr, nil
		}
	}
	return netip.Addr{}, errors.New("subscription url resolves to private or local address")
}
