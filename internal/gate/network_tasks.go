package gate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/publicnet"
)

var errReleaseRedirectRejected = errors.New("release_redirect_rejected")

func (a *Agent) networkTask(ctx context.Context, t contracts.Task) (json.RawMessage, error) {
	client := a.workerHTTP(publicnet.Client(30 * time.Second))
	defer client.CloseIdleConnections()
	return executeNetworkTask(ctx, t, client)
}

func executeNetworkTask(ctx context.Context, t contracts.Task, client *http.Client) (json.RawMessage, error) {
	var response contracts.SubscriptionFetchResult
	var rawURL, ua, authorization, method string
	var content []byte
	var contentType string
	var limit int64
	method = http.MethodGet
	switch t.Kind {
	case contracts.TaskSubscriptionFetch:
		var r contracts.SubscriptionFetchTask
		if e := contracts.DecodeStrict(t.Payload, &r, contracts.MaxTaskPayload); e != nil {
			return nil, e
		}
		rawURL, ua, authorization, limit = r.Credentials.URL, r.UserAgent, r.Credentials.Authorization, r.MaxBytes
	case contracts.TaskReleaseQuery:
		var r contracts.ReleaseQueryTask
		if e := contracts.DecodeStrict(t.Payload, &r, contracts.MaxTaskPayload); e != nil {
			return nil, e
		}
		return executeReleaseQuery(ctx, r, client)
	default:
		return nil, errors.New("network_task_unknown")
	}
	// Base64 overhead must also fit the result envelope.
	if limit < 1 || limit > 10<<20 {
		return nil, errors.New("network_result_limit_invalid")
	}
	if _, err := publicnet.URL(rawURL); err != nil {
		return nil, err
	}
	for _, value := range []string{ua, authorization, contentType} {
		if strings.ContainsAny(value, "\r\n") {
			return nil, errors.New("network_header_invalid")
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader(content))
	if err != nil {
		return nil, errors.New("network_request_invalid")
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept-Encoding", "gzip")
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("network_request_failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("network_upstream_rejected")
	}
	response.Body, err = publicnet.ReadBody(resp, limit, limit)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(response.Body)
	response.SHA256 = hex.EncodeToString(sum[:])
	response.ContentType = resp.Header.Get("Content-Type")
	response.UserInfo = resp.Header.Get("Subscription-Userinfo")
	response.Title = resp.Header.Get("Profile-Title")
	return json.Marshal(response)
}

func executeReleaseQuery(ctx context.Context, q contracts.ReleaseQueryTask, client *http.Client) (json.RawMessage, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	checked := *client
	checked.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || req.URL.Scheme != "https" || req.URL.Host != "api.github.com" || req.URL.User != nil || req.URL.Fragment != "" || !strings.HasPrefix(req.URL.Path, "/repos/"+q.Repository+"/releases") {
			return errReleaseRedirectRejected
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		return nil
	}
	gh := ghrelease.Client{HTTP: &checked, MaxBody: q.MaxBytes}
	var releases []ghrelease.Release
	var err error
	if q.PerPage > 0 {
		releases, err = gh.ListPage(ctx, q.Repository, q.PerPage, q.Page)
	} else {
		var release ghrelease.Release
		if q.Tag != "" {
			release, err = gh.Tag(ctx, q.Repository, q.Tag)
		} else {
			release, _, err = gh.Latest(ctx, q.Repository)
		}
		if err == nil {
			releases = []ghrelease.Release{release}
		}
	}
	if err != nil {
		return nil, errors.New(classifyReleaseQueryError(err))
	}
	raw, err := json.Marshal(releases)
	if err != nil {
		return nil, fmt.Errorf("release_result_invalid: %w", err)
	}
	result := contracts.ReleaseQueryResult{Repository: q.Repository}
	if err = json.Unmarshal(raw, &result.Releases); err != nil {
		return nil, fmt.Errorf("release_result_invalid: %w", err)
	}
	if err = result.Validate(q); err != nil {
		return nil, err
	}
	body, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("release_result_too_large: %w", err)
	}
	if int64(len(body)) > q.MaxBytes {
		return nil, errors.New("release_result_too_large")
	}
	sum := sha256.Sum256(body)
	return json.Marshal(contracts.SubscriptionFetchResult{Body: body, SHA256: hex.EncodeToString(sum[:]), ContentType: "application/json"})
}

// classifyReleaseQueryError maps ghrelease and transport errors to fixed local
// codes so URLs, headers, and upstream-controlled text never cross the task boundary.
func classifyReleaseQueryError(err error) string {
	switch {
	case errors.Is(err, ghrelease.ErrNotFound):
		return "release_not_found"
	case errors.Is(err, ghrelease.ErrRateLimited):
		return "release_rate_limited"
	case errors.Is(err, errReleaseRedirectRejected):
		return "release_redirect_rejected"
	case errors.Is(err, ghrelease.ErrResponseTooLarge):
		return "release_response_too_large"
	case errors.Is(err, ghrelease.ErrResponseInvalid):
		return "release_response_invalid"
	case errors.Is(err, ghrelease.ErrReadFailed):
		return "release_read_failed"
	case errors.Is(err, context.DeadlineExceeded):
		return "release_timeout"
	case errors.Is(err, context.Canceled):
		return "task_cancelled"
	}
	var statusErr ghrelease.StatusError
	if errors.As(err, &statusErr) {
		switch {
		case statusErr.Code == http.StatusUnauthorized:
			return "release_http_unauthorized"
		case statusErr.Code >= 500 && statusErr.Code <= 599:
			return "release_http_server_error"
		default:
			return "release_http_rejected"
		}
	}
	// Check wrapped publicnet sentinel strings before generic network errors.
	for cur := err; cur != nil; cur = errors.Unwrap(cur) {
		switch cur.Error() {
		case "release_redirect_rejected":
			return "release_redirect_rejected"
		case "public_address_unresolvable":
			return "release_dns_failed"
		case "public_address_private", "public_url_private":
			return "release_address_private"
		case "public_connection_failed":
			return "release_connection_failed"
		}
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "release_dns_failed"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "release_timeout"
	}
	var unknownAuth x509.UnknownAuthorityError
	var certInvalid x509.CertificateInvalidError
	var hostErr x509.HostnameError
	var recordErr tls.RecordHeaderError
	if errors.As(err, &unknownAuth) || errors.As(err, &certInvalid) || errors.As(err, &hostErr) || errors.As(err, &recordErr) {
		return "release_tls_failed"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "release_connection_failed"
	}
	return "release_query_failed"
}

// releaseErrorRetryable reports whether a failed release.query may succeed on
// a different Gate (network/DNS/timeout/rate-limit/5xx) vs deterministic errors.
func releaseErrorRetryable(code string) bool {
	switch code {
	case "release_timeout", "release_dns_failed", "release_connection_failed",
		"release_rate_limited", "release_read_failed", "release_http_server_error",
		"release_query_failed", "network_request_failed":
		return true
	default:
		return false
	}
}

// Only fixed local codes cross the task boundary; transport errors may embed
// subscription URLs, authorization values or upstream-controlled text.
func networkErrorCode(err error) string {
	if err != nil {
		switch err.Error() {
		case "release_not_found", "release_rate_limited", "release_redirect_rejected",
			"release_timeout", "release_dns_failed", "release_address_private",
			"release_tls_failed", "release_connection_failed",
			"release_http_unauthorized", "release_http_server_error", "release_http_rejected",
			"release_read_failed", "release_response_too_large", "release_response_invalid",
			"release_query_failed", "release_query_invalid", "release_result_invalid",
			"release_result_ownership_invalid", "release_asset_invalid", "release_digest_invalid",
			"release_latest_invalid", "release_result_too_large", "network_header_invalid",
			"network_result_limit_invalid", "network_upstream_rejected", "network_request_failed",
			"task_cancelled":
			return err.Error()
		}
	}
	return "network_task_failed"
}
