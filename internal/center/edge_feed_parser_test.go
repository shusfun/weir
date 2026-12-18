package center

import (
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestParseEdgeFeedFormatsAndValidation(t *testing.T) {
	parallelTest(t)
	t.Run("text format with comments ports ipv6 and private filtering", func(t *testing.T) {
		raw := []byte("\xef\xbb\xbf# comment header\n" +
			"198.51.100.10#HKG-fast\n" +
			"198.51.100.11:8443 # SJC node\n" +
			"[2606:4700:4700::1111]:2087#LAX\n" +
			"198.51.100.10:2053\n" + // duplicate resolved port with defaultPort=2053
			"edge.example.com 2096 SIN\n" +
			"127.0.0.1\n" +
			"10.0.0.1:443\n" +
			"169.254.169.254\n" +
			"100.64.1.1\n" +
			"999.1.1.1\n" +
			"localhost\n" +
			"198.51.100.12:99999\n")

		res, err := ParseEdgeFeed(raw, contracts.EdgeFeedFormatAuto, 2053, 20)
		if err != nil {
			t.Fatalf("ParseEdgeFeed(text) error: %v", err)
		}
		if res.ResolvedFormat != contracts.EdgeFeedFormatText {
			t.Fatalf("ResolvedFormat = %q, want text", res.ResolvedFormat)
		}
		if len(res.Entries) != 4 {
			t.Fatalf("len(Entries) = %d, want 4 (%+v)", len(res.Entries), res.Entries)
		}
		if res.DuplicateCount != 1 {
			t.Fatalf("DuplicateCount = %d, want 1", res.DuplicateCount)
		}
		if res.InvalidCount != 7 {
			t.Fatalf("InvalidCount = %d, want 7", res.InvalidCount)
		}
		if res.Entries[0].Addr != "198.51.100.10" || res.Entries[0].Port != 2053 || res.Entries[0].ColoHint != "HKG" {
			t.Fatalf("entry[0] = %+v", res.Entries[0])
		}
		if res.Entries[1].Addr != "198.51.100.11" || res.Entries[1].Port != 8443 || res.Entries[1].ColoHint != "SJC" {
			t.Fatalf("entry[1] = %+v", res.Entries[1])
		}
		if res.Entries[2].Addr != "2606:4700:4700::1111" || res.Entries[2].Port != 2087 || res.Entries[2].ColoHint != "LAX" {
			t.Fatalf("entry[2] = %+v", res.Entries[2])
		}
		if res.Entries[3].Addr != "edge.example.com" || res.Entries[3].Port != 2096 || res.Entries[3].ColoHint != "SIN" {
			t.Fatalf("entry[3] = %+v", res.Entries[3])
		}
	})

	t.Run("cfst_csv filters 100% loss rows and extracts colo", func(t *testing.T) {
		raw := []byte("IP 地址,已发送,已接收,丢包率,平均延迟,下载速度(MB/s),地区码\n" +
			"203.0.113.10,4,4,0.00%,35.20,28.50,HKG\n" +
			"203.0.113.11,4,0,100.00%,9999.00,0.00,LAX\n" +
			"203.0.113.12,4,1,75.00%,200.00,1.20,SJC\n" +
			"192.168.1.50,4,4,0.00%,1.00,99.00,LAN\n" +
			"203.0.113.13,4,4,0.00%,41.00,0.00,NRT\n")
		res, err := ParseEdgeFeed(raw, contracts.EdgeFeedFormatAuto, 8443, 10)
		if err != nil {
			t.Fatalf("ParseEdgeFeed(cfst_csv) error: %v", err)
		}
		if res.ResolvedFormat != contracts.EdgeFeedFormatCFSTCSV {
			t.Fatalf("ResolvedFormat = %q, want cfst_csv", res.ResolvedFormat)
		}
		if len(res.Entries) != 2 {
			t.Fatalf("len(Entries) = %d, want 2 (%+v)", len(res.Entries), res.Entries)
		}
		if res.Entries[0].Addr != "203.0.113.10" || res.Entries[0].Port != 8443 || res.Entries[0].ColoHint != "HKG" {
			t.Fatalf("csv entry[0] = %+v", res.Entries[0])
		}
		if res.Entries[1].Addr != "203.0.113.13" || res.Entries[1].ColoHint != "NRT" {
			t.Fatalf("csv entry[1] = %+v", res.Entries[1])
		}
		if res.InvalidCount != 3 {
			t.Fatalf("InvalidCount = %d, want 3", res.InvalidCount)
		}
	})

	t.Run("cfst_csv handles un-suffixed 0..1 loss scale", func(t *testing.T) {
		raw := []byte("IP,Sent,Received,Loss,Latency,Download Speed(MB/s),Colo\n" +
			"203.0.113.20,4,4,0.00,30.0,15.0,HKG\n" +
			"203.0.113.21,4,3,0.25,45.0,8.0,SJC\n" +
			"203.0.113.22,4,2,0.50,80.0,1.0,LAX\n" +
			"203.0.113.23,4,0,1.00,999.0,0.0,SIN\n")
		res, err := ParseEdgeFeed(raw, contracts.EdgeFeedFormatCFSTCSV, 0, 10)
		if err != nil {
			t.Fatalf("ParseEdgeFeed(cfst_csv 0..1) error: %v", err)
		}
		if len(res.Entries) != 2 || res.Entries[0].Addr != "203.0.113.20" || res.Entries[1].Addr != "203.0.113.21" {
			t.Fatalf("unexpected entries for 0..1 loss scale: %+v", res.Entries)
		}
		if res.InvalidCount != 2 {
			t.Fatalf("InvalidCount = %d, want 2", res.InvalidCount)
		}
	})

	t.Run("json carrier map deterministic sorted order on truncation", func(t *testing.T) {
		raw := []byte(`{
			"code": 200,
			"info": {
				"CU": [{"ip": "192.0.2.32", "port": 2053, "colo": "sjc"}],
				"CM": [
					{"ip": "192.0.2.21", "port": 8443, "colo": "hkg", "line": "CM-HKG"},
					{"ip": "192.0.2.22", "port": "2053", "colo": "sin", "name": "SIN-Edge"}
				],
				"CT": [
					{"ip": "10.1.1.1", "port": 443},
					{"ip": "192.0.2.23", "port": 70000},
					{"ip": "192.0.2.31", "port": 443, "colo": "lax"}
				]
			}
		}`)
		for i := 0; i < 8; i++ {
			res, err := ParseEdgeFeed(raw, contracts.EdgeFeedFormatAuto, 0, 3)
			if err != nil {
				t.Fatalf("ParseEdgeFeed(json) error: %v", err)
			}
			if res.ResolvedFormat != contracts.EdgeFeedFormatJSON {
				t.Fatalf("ResolvedFormat = %q, want json", res.ResolvedFormat)
			}
			if len(res.Entries) != 3 {
				t.Fatalf("len(Entries) = %d, want 3 (%+v)", len(res.Entries), res.Entries)
			}
			// Keys sorted alphabetically: CM -> CT -> CU
			if res.Entries[0].Addr != "192.0.2.21" || res.Entries[1].Addr != "192.0.2.22" || res.Entries[2].Addr != "192.0.2.31" {
				t.Fatalf("non-deterministic JSON order on iter %d: %+v", i, res.Entries)
			}
		}
	})

	t.Run("comma-separated multi-endpoint lines split cleanly while preserving single ip,port,colo", func(t *testing.T) {
		raw := []byte("172.64.159.206,104.18.45.14,104.19.1.2\n" +
			"198.51.100.10:2053, [2606:4700::1]:8443, edge.example.com:2096 # Top3\n" +
			"198.51.100.10,127.0.0.1,198.51.100.11\n" +
			"198.51.100.10,8443,SJC\n" +
			"198.51.100.12,HKG\n")

		res, err := ParseEdgeFeed(raw, contracts.EdgeFeedFormatText, 0, 20)
		if err != nil {
			t.Fatalf("ParseEdgeFeed(comma multi) error: %v", err)
		}
		if res.InvalidCount != 1 {
			t.Fatalf("InvalidCount = %d, want 1 (from 127.0.0.1)", res.InvalidCount)
		}
		// Total unique valid entries:
		// Line 1: 3 (172.64.159.206, 104.18.45.14, 104.19.1.2 @ port 0)
		// Line 2: 3 (198.51.100.10:2053, 2606:4700::1:8443, edge.example.com:2096)
		// Line 3: 2 valid (198.51.100.10@0, 198.51.100.11@0), 1 invalid (127.0.0.1)
		// Line 4: 1 (198.51.100.10:8443, colo=SJC)
		// Line 5: 1 (198.51.100.12@0, colo=HKG)
		if len(res.Entries) != 10 {
			t.Fatalf("len(Entries) = %d, want 10 (%+v)", len(res.Entries), res.Entries)
		}
		for i := 0; i < 3; i++ {
			if res.Entries[i].Label != "" || res.Entries[i].Port != 0 {
				t.Fatalf("line1 entry[%d] unexpected label/port: %+v", i, res.Entries[i])
			}
		}
		if res.Entries[0].Addr != "172.64.159.206" || res.Entries[1].Addr != "104.18.45.14" || res.Entries[2].Addr != "104.19.1.2" {
			t.Fatalf("line1 addrs mismatch: %+v", res.Entries[:3])
		}
		if res.Entries[3].Addr != "198.51.100.10" || res.Entries[3].Port != 2053 || res.Entries[3].Label != "Top3" ||
			res.Entries[4].Addr != "2606:4700::1" || res.Entries[4].Port != 8443 || res.Entries[4].Label != "Top3" ||
			res.Entries[5].Addr != "edge.example.com" || res.Entries[5].Port != 2096 || res.Entries[5].Label != "Top3" {
			t.Fatalf("line2 mismatch: %+v", res.Entries[3:6])
		}
		if res.Entries[6].Addr != "198.51.100.10" || res.Entries[6].Port != 0 ||
			res.Entries[7].Addr != "198.51.100.11" || res.Entries[7].Port != 0 {
			t.Fatalf("line3 mismatch: %+v", res.Entries[6:8])
		}
		if res.Entries[8].Addr != "198.51.100.10" || res.Entries[8].Port != 8443 || res.Entries[8].ColoHint != "SJC" {
			t.Fatalf("line4 ip,port,colo regression: %+v", res.Entries[8])
		}
		if res.Entries[9].Addr != "198.51.100.12" || res.Entries[9].Port != 0 || res.Entries[9].ColoHint != "HKG" {
			t.Fatalf("line5 ip,colo regression: %+v", res.Entries[9])
		}
	})

	t.Run("auto format ipv6 leading line comma invalid host and json wrapper metadata", func(t *testing.T) {
		ipv6Text := []byte("[2606:4700:4700::1111]:443#LAX\n2001:4860:4860::8888\n")
		ipv6Res, err := ParseEdgeFeed(ipv6Text, contracts.EdgeFeedFormatAuto, 0, 20)
		if err != nil {
			t.Fatalf("ParseEdgeFeed(auto leading ipv6) error: %v", err)
		}
		if ipv6Res.ResolvedFormat != contracts.EdgeFeedFormatText || len(ipv6Res.Entries) != 2 {
			t.Fatalf("unexpected auto ipv6 result: %+v", ipv6Res)
		}
		if ipv6Res.Entries[0].Addr != "2606:4700:4700::1111" || ipv6Res.Entries[0].Port != 443 || ipv6Res.Entries[0].ColoHint != "LAX" {
			t.Fatalf("unexpected bracket ipv6 entry: %+v", ipv6Res.Entries[0])
		}
		if _, err := ParseEdgeFeed(ipv6Text, contracts.EdgeFeedFormatJSON, 0, 20); err == nil {
			t.Fatal("expected explicit json format on ipv6 text to fail")
		}

		mixedComma := []byte("198.51.100.10,localhost,198.51.100.11\n")
		mixedRes, err := ParseEdgeFeed(mixedComma, contracts.EdgeFeedFormatText, 2053, 20)
		if err != nil {
			t.Fatalf("ParseEdgeFeed(mixed comma) error: %v", err)
		}
		if len(mixedRes.Entries) != 2 || mixedRes.InvalidCount != 1 {
			t.Fatalf("expected 2 valid + 1 invalid for mixed comma line, got valid=%d invalid=%d (%+v)", len(mixedRes.Entries), mixedRes.InvalidCount, mixedRes.Entries)
		}

		wrappedJSON := []byte(`{"domain":"api.example.com","code":200,"data":[{"ip":"104.16.0.1","port":443,"colo":"SJC"}]}`)
		jsonRes, err := ParseEdgeFeed(wrappedJSON, contracts.EdgeFeedFormatAuto, 0, 20)
		if err != nil {
			t.Fatalf("ParseEdgeFeed(wrapped json) error: %v", err)
		}
		if len(jsonRes.Entries) != 1 || jsonRes.Entries[0].Addr != "104.16.0.1" || jsonRes.Entries[0].Port != 443 {
			t.Fatalf("expected wrapper domain skipped and data extracted, got %+v", jsonRes.Entries)
		}
	})
}
