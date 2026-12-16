package contracts

import (
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
)

const (
	NetbucketTag = "v3.19.0"

	NetbucketV4Name   = "ip2region_v4.xdb"
	NetbucketV4Size   = int64(11122742)
	NetbucketV4SHA256 = "a12ad5aca1277d67e525efcda531a20cc0d654ff4f087150d45bc17fca4bc260"

	NetbucketV6Name   = "ip2region_v6.xdb"
	NetbucketV6Size   = int64(37277813)
	NetbucketV6SHA256 = "939f6b46bd2b8bec3cf7c5ceb8ba782266ae9b1f35b5ba7916700dec0b7506ed"

	MaxNetbucketBytes int64 = 128 << 20
)

var (
	NetbucketV4URLs = []string{
		"https://raw.githubusercontent.com/lionsoul2014/ip2region/v3.19.0/data/ip2region_v4.xdb",
		"https://github.com/lionsoul2014/ip2region/raw/v3.19.0/data/ip2region_v4.xdb",
	}
	NetbucketV6URLs = []string{
		"https://raw.githubusercontent.com/lionsoul2014/ip2region/v3.19.0/data/ip2region_v6.xdb",
		"https://github.com/lionsoul2014/ip2region/raw/v3.19.0/data/ip2region_v6.xdb",
	}
)

type NetbucketAsset struct {
	Family string   `json:"family"`
	Tag    string   `json:"tag"`
	Name   string   `json:"name"`
	URLs   []string `json:"urls"`
	SHA256 string   `json:"sha256"`
	Size   int64    `json:"size"`
}

func DefaultNetbucketAssets() map[string]NetbucketAsset {
	return map[string]NetbucketAsset{
		"v4": {
			Family: "v4",
			Tag:    NetbucketTag,
			Name:   NetbucketV4Name,
			URLs:   append([]string(nil), NetbucketV4URLs...),
			SHA256: NetbucketV4SHA256,
			Size:   NetbucketV4Size,
		},
		"v6": {
			Family: "v6",
			Tag:    NetbucketTag,
			Name:   NetbucketV6Name,
			URLs:   append([]string(nil), NetbucketV6URLs...),
			SHA256: NetbucketV6SHA256,
			Size:   NetbucketV6Size,
		},
	}
}

func NetbucketAssetFor(family string) (NetbucketAsset, bool) {
	assets := DefaultNetbucketAssets()
	a, ok := assets[family]
	return a, ok
}

func (a NetbucketAsset) Validate() error {
	if a.Family != "v4" && a.Family != "v6" {
		return errors.New("netbucket_family_invalid")
	}
	if strings.TrimSpace(a.Tag) == "" || len(a.Tag) > 64 || strings.TrimSpace(a.Name) == "" || len(a.Name) > 128 {
		return errors.New("netbucket_metadata_invalid")
	}
	sum, err := hex.DecodeString(a.SHA256)
	if err != nil || len(sum) != 32 || strings.ToLower(a.SHA256) != a.SHA256 || a.SHA256 == strings.Repeat("0", 64) {
		return errors.New("netbucket_sha256_invalid")
	}
	if a.Size < 1 || a.Size > MaxNetbucketBytes {
		return errors.New("netbucket_size_invalid")
	}
	if len(a.URLs) < 1 || len(a.URLs) > 20 {
		return errors.New("netbucket_urls_invalid")
	}
	for _, raw := range a.URLs {
		u, err := url.Parse(raw)
		if err != nil || len(raw) > 4096 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || strings.ContainsAny(raw, "\r\n\x00") {
			return errors.New("netbucket_url_invalid")
		}
	}
	return nil
}
