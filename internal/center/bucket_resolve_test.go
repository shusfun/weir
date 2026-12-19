package center

import (
	"net/netip"
	"testing"

	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/store/ent"
)

func TestBucketResolveOrderMatrix(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)

	xdbPath := buildEdgeScoreTestXDB(t, []edgeTestSegment{
		{
			start:  netip.MustParseAddr("113.108.0.1"),
			end:    netip.MustParseAddr("113.108.255.254"),
			region: "中国|广东省|深圳市|电信|CN",
		},
		{
			start:  netip.MustParseAddr("198.51.100.1"),
			end:    netip.MustParseAddr("198.51.100.254"),
			region: "美国|加利福尼亚|洛杉矶|0|US",
		},
	})
	cache, err := netbucket.Open(xdbPath, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		setNetbucketCacheForTest(s, nil)
		_ = cache.Close()
	})
	setNetbucketCacheForTest(s, cache)

	domesticIP := "113.108.10.2"
	overseasIP := "198.51.100.20"
	privateIP := "10.0.0.8"

	cases := []struct {
		name     string
		link     *ent.Link
		clientIP string
		want     string
	}{
		// 国内直连 IP（cn:*）始终优先于 LastBucketID（包括空 / unknown / 另一历史桶）
		{name: "cn_ip_overrides_last_bucket", link: &ent.Link{LastBucketID: "cn:cu:guangdong"}, clientIP: domesticIP, want: "cn:ct:guangdong"},
		{name: "cn_ip_with_empty_last_bucket", link: &ent.Link{LastBucketID: ""}, clientIP: domesticIP, want: "cn:ct:guangdong"},
		{name: "cn_ip_with_unknown_last_bucket", link: &ent.Link{LastBucketID: netbucket.BucketUnknown}, clientIP: domesticIP, want: "cn:ct:guangdong"},
		{name: "cn_ip_with_nil_link", link: nil, clientIP: domesticIP, want: "cn:ct:guangdong"},

		// 海外 IP（非 cn:*）回退到有效 LastBucketID，否则 global
		{name: "intl_ip_falls_back_to_last_bucket", link: &ent.Link{LastBucketID: "cn:cu:guangdong"}, clientIP: overseasIP, want: "cn:cu:guangdong"},
		{name: "intl_ip_empty_last_bucket_returns_global", link: &ent.Link{LastBucketID: ""}, clientIP: overseasIP, want: netbucket.BucketGlobal},
		{name: "intl_ip_whitespace_last_bucket_returns_global", link: &ent.Link{LastBucketID: "   "}, clientIP: overseasIP, want: netbucket.BucketGlobal},
		{name: "intl_ip_unknown_last_bucket_returns_global", link: &ent.Link{LastBucketID: netbucket.BucketUnknown}, clientIP: overseasIP, want: netbucket.BucketGlobal},
		{name: "intl_ip_nil_link_returns_global", link: nil, clientIP: overseasIP, want: netbucket.BucketGlobal},

		// 私网 IP 回退到有效 LastBucketID，否则 global
		{name: "private_ip_falls_back_to_last_bucket", link: &ent.Link{LastBucketID: "cn:cu:guangdong"}, clientIP: privateIP, want: "cn:cu:guangdong"},
		{name: "private_ip_empty_last_bucket_returns_global", link: &ent.Link{LastBucketID: ""}, clientIP: privateIP, want: netbucket.BucketGlobal},
		{name: "private_ip_unknown_last_bucket_returns_global", link: &ent.Link{LastBucketID: netbucket.BucketUnknown}, clientIP: privateIP, want: netbucket.BucketGlobal},

		// 空 IP / 无效 IP 回退到有效 LastBucketID，否则 global
		{name: "empty_ip_falls_back_to_last_bucket", link: &ent.Link{LastBucketID: "cn:cu:guangdong"}, clientIP: "", want: "cn:cu:guangdong"},
		{name: "empty_ip_empty_last_bucket_returns_global", link: &ent.Link{LastBucketID: ""}, clientIP: "", want: netbucket.BucketGlobal},
		{name: "empty_ip_unknown_last_bucket_returns_global", link: &ent.Link{LastBucketID: netbucket.BucketUnknown}, clientIP: "", want: netbucket.BucketGlobal},
		{name: "invalid_ip_falls_back_to_last_bucket", link: &ent.Link{LastBucketID: "  cn:cu:guangdong  "}, clientIP: "not-an-ip", want: "cn:cu:guangdong"},
		{name: "invalid_ip_unknown_last_bucket_returns_global", link: &ent.Link{LastBucketID: netbucket.BucketUnknown}, clientIP: "not-an-ip", want: netbucket.BucketGlobal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.resolveSubscriptionBucket(tc.link, tc.clientIP); got != tc.want {
				t.Fatalf("resolveSubscriptionBucket(link=%+v, ip=%q) = %q, want %q", tc.link, tc.clientIP, got, tc.want)
			}
		})
	}
}
