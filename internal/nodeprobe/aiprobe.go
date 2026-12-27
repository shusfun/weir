package nodeprobe

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

const aiProbeTimeout = 8 * time.Second

// ClassifyAIResponse 按实测规则将三家 AI 端点的响应或错误分类为 contracts.AIProbe* 状态。
func ClassifyAIResponse(provider string, status int, header http.Header, body []byte, err error) string {
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return contracts.AIProbeUnknown
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return contracts.AIProbeUnreachable
		}
		var netErr net.Error
		if errors.As(err, &netErr) {
			return contracts.AIProbeUnreachable
		}
		var unkAuth x509.UnknownAuthorityError
		var certInv x509.CertificateInvalidError
		var hostErr x509.HostnameError
		if errors.As(err, &unkAuth) || errors.As(err, &certInv) || errors.As(err, &hostErr) {
			return contracts.AIProbeUnreachable
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) && urlErr.Err != nil {
			if errors.Is(urlErr.Err, context.Canceled) {
				return contracts.AIProbeUnknown
			}
			if errors.Is(urlErr.Err, io.EOF) || errors.Is(urlErr.Err, io.ErrUnexpectedEOF) {
				return contracts.AIProbeUnreachable
			}
		}
		lowerErr := strings.ToLower(err.Error())
		if containsAny(lowerErr,
			"timeout", "deadline exceeded", "connection refused", "connection reset",
			"no such host", "network is unreachable", "no route to host",
			"tls", "x509", "handshake", "certificate", "socks", "dial tcp", "eof",
		) {
			return contracts.AIProbeUnreachable
		}
		return contracts.AIProbeUnknown
	}

	if header != nil && strings.EqualFold(strings.TrimSpace(header.Get("cf-mitigated")), "challenge") {
		return contracts.AIProbeCFChallenge
	}

	lower := strings.ToLower(string(body))
	if (status == http.StatusForbidden || status == http.StatusServiceUnavailable) &&
		containsAny(lower, "cf-chl", "challenge-platform", "just a moment") {
		return contracts.AIProbeCFChallenge
	}

	switch provider {
	case contracts.AIProviderOpenAI:
		if status == http.StatusOK || status == http.StatusUnauthorized {
			return contracts.AIProbeReachable
		}
		if status == http.StatusForbidden && containsAny(lower, "unsupported_country_region_territory", "region") {
			return contracts.AIProbeGeoBlocked
		}
	case contracts.AIProviderAnthropic:
		if status == http.StatusOK || status == http.StatusUnauthorized {
			return contracts.AIProbeReachable
		}
		if status == http.StatusForbidden && containsAny(lower, "region", "country", "not available") {
			return contracts.AIProbeGeoBlocked
		}
	case contracts.AIProviderGoogle:
		if status == http.StatusOK || status == http.StatusUnauthorized {
			return contracts.AIProbeReachable
		}
		if status == http.StatusBadRequest && strings.Contains(lower, "api_key_invalid") {
			return contracts.AIProbeReachable
		}
		if (status == http.StatusBadRequest || status == http.StatusForbidden) &&
			containsAny(lower, "failed_precondition", "user location is not supported") {
			return contracts.AIProbeGeoBlocked
		}
	}

	return contracts.AIProbeUnknown
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// ProbeAI 经 hc（调用方已配好代理）并发请求三家固定端点，
// 返回 provider（contracts.AIProvider*）→ 状态（contracts.AIProbe*）。不带任何凭据，不跟随任何跳转，每家单请求。
func ProbeAI(ctx context.Context, hc *http.Client) map[string]string {
	return probeAIWithURLs(ctx, hc, contracts.AIProbeURL)
}

func probeAIWithURLs(ctx context.Context, hc *http.Client, resolveURL func(provider string) (string, bool)) map[string]string {
	providers := contracts.AIProbeProviders()
	out := make(map[string]string, len(providers))

	var tr http.RoundTripper
	if hc != nil {
		tr = hc.Transport
	}
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	results := make([]string, len(providers))
	var wg sync.WaitGroup
	for i, provider := range providers {
		wg.Add(1)
		go func(idx int, p string) {
			defer wg.Done()
			results[idx] = probeSingleAI(ctx, client, p, resolveURL)
		}(i, provider)
	}
	wg.Wait()

	for i, provider := range providers {
		out[provider] = results[i]
	}
	return out
}

func probeSingleAI(ctx context.Context, client *http.Client, provider string, resolveURL func(string) (string, bool)) string {
	if resolveURL == nil {
		return contracts.AIProbeUnknown
	}
	endpoint, ok := resolveURL(provider)
	if !ok || endpoint == "" {
		return contracts.AIProbeUnknown
	}
	reqCtx, cancel := context.WithTimeout(ctx, aiProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ClassifyAIResponse(provider, 0, nil, nil, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return ClassifyAIResponse(provider, 0, nil, nil, err)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, contracts.AIProbeMaxBodyBytes))
	if readErr != nil && len(body) == 0 {
		return ClassifyAIResponse(provider, resp.StatusCode, resp.Header, nil, readErr)
	}
	return ClassifyAIResponse(provider, resp.StatusCode, resp.Header, body, nil)
}
