package center

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"
	"unicode/utf8"

	"github.com/shusfun/weir/packages/contracts"
)

// maxReleaseBodyBytes caps each release's notes before persisting to worker_tasks:
// downstream kernel.release observations redact and truncate at 8192 runes
// (internal/diagnostic/redact.go), and 12 KiB keeps a 100-release base64-wrapped
// SubscriptionFetchResult envelope within 2 MiB while keeping full ASCII notes
// and ~4k CJK characters.
const maxReleaseBodyBytes = 12 << 10

type trimmedReleaseAsset struct {
	Name   string `json:"name"`
	State  string `json:"state,omitempty"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest,omitempty"`
	Size   int64  `json:"size"`
	// download_count is kept (omitted when zero) because kernel recommendation
	// ranks eligible releases by download count (docs/design.html KERNEL-06,
	// internal/kernels/fetch.go, internal/center/notices.go).
	Downloads int64 `json:"download_count,omitempty"`
}

type trimmedReleaseRecord struct {
	Tag        string                `json:"tag_name"`
	Name       string                `json:"name,omitempty"`
	Draft      bool                  `json:"draft,omitempty"`
	Prerelease bool                  `json:"prerelease,omitempty"`
	Published  time.Time             `json:"published_at"`
	Body       string                `json:"body,omitempty"`
	HTMLURL    string                `json:"html_url"`
	Assets     []trimmedReleaseAsset `json:"assets"`
}

type trimmedReleaseQueryResult struct {
	Repository string                 `json:"repository"`
	Releases   []trimmedReleaseRecord `json:"releases"`
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func marshalCompactJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// Avoid expanding Markdown/HTML punctuation (<, >, &) into 6-byte \u00xx escapes.
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// trimReleaseQueryResult re-encodes a validated release.query envelope before
// host encryption/persistence, bounding each release body and recomputing SHA256
// so callers (queryReleases) still pass DecodeStrict, Validate and digest checks.
func trimReleaseQueryResult(raw json.RawMessage) (json.RawMessage, error) {
	var env contracts.SubscriptionFetchResult
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if len(env.Body) == 0 {
		return nil, errors.New("release_result_empty")
	}
	var src contracts.ReleaseQueryResult
	dec := json.NewDecoder(bytes.NewReader(env.Body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&src); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("trailing JSON input")
	}
	if src.Repository == "" {
		return nil, errors.New("release_result_missing_repository")
	}
	var releases []trimmedReleaseRecord
	if src.Releases != nil {
		releases = make([]trimmedReleaseRecord, len(src.Releases))
		for i, rel := range src.Releases {
			var assets []trimmedReleaseAsset
			if rel.Assets != nil {
				assets = make([]trimmedReleaseAsset, len(rel.Assets))
				for j, a := range rel.Assets {
					assets[j] = trimmedReleaseAsset{
						Name:      a.Name,
						State:     a.State,
						URL:       a.URL,
						Digest:    a.Digest,
						Size:      a.Size,
						Downloads: a.Downloads,
					}
				}
			}
			releases[i] = trimmedReleaseRecord{
				Tag:        rel.Tag,
				Name:       rel.Name,
				Draft:      rel.Draft,
				Prerelease: rel.Prerelease,
				Published:  rel.Published,
				Body:       truncateUTF8(rel.Body, maxReleaseBodyBytes),
				HTMLURL:    rel.HTMLURL,
				Assets:     assets,
			}
		}
	}
	trimmedBody, err := marshalCompactJSON(trimmedReleaseQueryResult{
		Repository: src.Repository,
		Releases:   releases,
	})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(trimmedBody)
	env.Body = trimmedBody
	env.SHA256 = hex.EncodeToString(sum[:])
	return json.Marshal(env)
}
