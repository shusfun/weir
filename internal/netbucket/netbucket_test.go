package netbucket

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

type testSegment struct {
	start  netip.Addr
	end    netip.Addr
	region string
}

// buildTestXDB 构造最小合法的 ip2region v3 xdb 文件（含 256B Header + 512 KiB VectorIndex + SegmentIndex + Region Data）。
func buildTestXDB(t *testing.T, v6 bool, segs []testSegment) string {
	t.Helper()
	var buf bytes.Buffer
	const headerLen = xdb.HeaderInfoLength
	const vIndexLen = xdb.VectorIndexRows * xdb.VectorIndexCols * xdb.VectorIndexSize
	dataStart := uint32(headerLen + vIndexLen)

	// 先占位 Header + VectorIndex
	buf.Write(make([]byte, int(dataStart)))

	// 写入 Region 数据并记录每条的 offset/len
	type regionPtr struct {
		offset uint32
		length uint16
	}
	ptrs := make([]regionPtr, len(segs))
	for i, seg := range segs {
		ptrs[i] = regionPtr{
			offset: uint32(buf.Len()),
			length: uint16(len(seg.region)),
		}
		buf.WriteString(seg.region)
	}

	// 按 (il0, il1) 桶组织 SegmentIndex（调用前已确保按起止 IP 排序）
	type vecEntry struct {
		sPtr uint32
		ePtr uint32
	}
	vec := make([]vecEntry, xdb.VectorIndexRows*xdb.VectorIndexCols)
	segStartPtr := uint32(buf.Len())

	ipBytesFor := func(addr netip.Addr) []byte {
		if v6 {
			a := addr.As16()
			return a[:]
		}
		a := addr.As4()
		return a[:]
	}

	writeIndexAddr := func(ip []byte) {
		if v6 {
			buf.Write(ip)
			return
		}
		// ip2region IPv4 段索引以小端存储 4 字节 IP
		buf.Write([]byte{ip[3], ip[2], ip[1], ip[0]})
	}

	segSize := uint32(xdb.IPv4.SegmentIndexSize)
	if v6 {
		segSize = uint32(xdb.IPv6.SegmentIndexSize)
	}

	for i, seg := range segs {
		sb := ipBytesFor(seg.start)
		eb := ipBytesFor(seg.end)
		if sb[0] != eb[0] || sb[1] != eb[1] {
			t.Fatalf("test segment %v-%v must stay within single /16 vector bucket", seg.start, seg.end)
		}
		pos := uint32(buf.Len())
		writeIndexAddr(sb)
		writeIndexAddr(eb)
		var meta [6]byte
		binary.LittleEndian.PutUint16(meta[0:2], ptrs[i].length)
		binary.LittleEndian.PutUint32(meta[2:6], ptrs[i].offset)
		buf.Write(meta[:])

		vIdx := int(sb[0])*xdb.VectorIndexCols + int(sb[1])
		if vec[vIdx].sPtr == 0 {
			vec[vIdx].sPtr = pos
		}
		vec[vIdx].ePtr = pos
	}
	segEndPtr := uint32(buf.Len() - int(segSize))
	if len(segs) == 0 {
		segEndPtr = segStartPtr
	}

	raw := buf.Bytes()
	// 填充 Header
	binary.LittleEndian.PutUint16(raw[0:2], xdb.Structure30)
	binary.LittleEndian.PutUint16(raw[2:4], uint16(xdb.VectorIndexPolicy))
	binary.LittleEndian.PutUint32(raw[4:8], 1700000000)
	binary.LittleEndian.PutUint32(raw[8:12], segStartPtr)
	binary.LittleEndian.PutUint32(raw[12:16], segEndPtr)
	ipVer := xdb.IPv4VersionNo
	if v6 {
		ipVer = xdb.IPv6VersionNo
	}
	binary.LittleEndian.PutUint16(raw[16:18], uint16(ipVer))
	binary.LittleEndian.PutUint16(raw[18:20], 4)

	// 填充 VectorIndex
	for i, v := range vec {
		if v.sPtr == 0 {
			continue
		}
		off := headerLen + i*xdb.VectorIndexSize
		binary.LittleEndian.PutUint32(raw[off:off+4], v.sPtr)
		binary.LittleEndian.PutUint32(raw[off+4:off+8], v.ePtr)
	}

	name := "ip2region_v4.xdb"
	if v6 {
		name = "ip2region_v6.xdb"
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVIndexCacheLookupIPv4IPv6AndConcurrency(t *testing.T) {
	v4Path := buildTestXDB(t, false, []testSegment{
		{netip.MustParseAddr("1.1.0.0"), netip.MustParseAddr("1.1.255.255"), "Australia|Queensland|0|0|AU"},
		{netip.MustParseAddr("14.16.0.0"), netip.MustParseAddr("14.16.255.255"), "中国|广东省|广州市|中国电信|CN"},
		{netip.MustParseAddr("36.110.0.0"), netip.MustParseAddr("36.110.255.255"), "中国|北京市|北京市|中国联通|CN"},
		{netip.MustParseAddr("111.19.0.0"), netip.MustParseAddr("111.19.255.255"), "中国|陕西省|西安市|中国移动|CN"},
		{netip.MustParseAddr("114.80.0.0"), netip.MustParseAddr("114.80.255.255"), "中国|上海市|上海市|教育网|CN"},
		{netip.MustParseAddr("183.14.0.0"), netip.MustParseAddr("183.14.255.255"), "中国|山西省|太原市|中国电信|CN"},
		{netip.MustParseAddr("202.45.0.0"), netip.MustParseAddr("202.45.255.255"), "中国|香港特别行政区|香港|PCCW|CN"},
		{netip.MustParseAddr("203.80.0.0"), netip.MustParseAddr("203.80.255.255"), "中国|台湾省|台北市|中华电信|CN"},
		{netip.MustParseAddr("210.14.0.0"), netip.MustParseAddr("210.14.255.255"), "中国|0|0|中国电信|CN"},
	})
	v6Path := buildTestXDB(t, true, []testSegment{
		{netip.MustParseAddr("2001:4860::"), netip.MustParseAddr("2001:4860:ffff:ffff:ffff:ffff:ffff:ffff"), "United States|California|Mountain View|Google|US"},
		{netip.MustParseAddr("2409:8a00::"), netip.MustParseAddr("2409:8a00:ffff:ffff:ffff:ffff:ffff:ffff"), "中国|浙江省|杭州市|中国移动|CN"},
		{netip.MustParseAddr("240e:3b0::"), netip.MustParseAddr("240e:3b0:ffff:ffff:ffff:ffff:ffff:ffff"), "中国|武汉|0|中国电信|CN"},
	})

	cache, err := Open(v4Path, v6Path)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer cache.Close()

	v4OK, v6OK := cache.Ready()
	if !v4OK || !v6OK {
		t.Fatalf("Ready = (%v, %v)", v4OK, v6OK)
	}

	cases := []struct {
		ip   string
		want string
	}{
		{"1.1.1.1", "intl:au"},
		{"14.16.1.2", "cn:ct:guangdong"},
		{"::ffff:14.16.1.2", "cn:ct:guangdong"},
		{"36.110.1.1", "cn:cu:beijing"},
		{"111.19.2.3", "cn:cm:shaanxi"},
		{"114.80.1.1", "cn:other:shanghai"},
		{"183.14.5.6", "cn:ct:shanxi"},
		{"202.45.1.1", "intl:hk"},
		{"203.80.1.1", "intl:tw"},
		{"210.14.1.1", "cn:ct"},
		{"2001:4860:4860::8888", "intl:us"},
		{"2409:8a00::1", "cn:cm:zhejiang"},
		{"240e:3b0::1", "cn:ct:hubei"},
		// 私网与保留地址严返 unknown
		{"127.0.0.1", BucketUnknown},
		{"10.0.0.1", BucketUnknown},
		{"172.16.0.1", BucketUnknown},
		{"192.168.1.1", BucketUnknown},
		{"100.64.0.1", BucketUnknown},
		{"198.18.0.1", BucketUnknown},
		{"::ffff:10.0.0.1", BucketUnknown},
		{"::1", BucketUnknown},
		{"fc00::1", BucketUnknown},
		{"fe80::1", BucketUnknown},
		{"2001:db8::1", BucketUnknown},
		{"not-an-ip", BucketUnknown},
		{"", BucketUnknown},
	}
	for _, tc := range cases {
		if got := cache.Lookup(tc.ip); got != tc.want {
			t.Errorf("Lookup(%q) = %q, want %q", tc.ip, got, tc.want)
		}
	}

	// 并发安全：100 goroutines 同时查询
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := range 20 {
				tc := cases[(idx+j)%len(cases)]
				if got := cache.Lookup(tc.ip); got != tc.want {
					t.Errorf("concurrent Lookup(%q) = %q, want %q", tc.ip, got, tc.want)
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestParentBucketAndRegionMapping(t *testing.T) {
	rollup := []struct {
		in   string
		want string
	}{
		{"cn:ct:guangdong", "cn:ct"},
		{"cn:ct", "cn"},
		{"cn", "global"},
		{"intl:jp", "global"},
		{"global", ""},
		{"unknown", ""},
		{"", ""},
	}
	for _, tc := range rollup {
		if got := ParentBucket(tc.in); got != tc.want {
			t.Errorf("ParentBucket(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	chain := BucketChain("cn:cu:shaanxi")
	if len(chain) != 4 || chain[0] != "cn:cu:shaanxi" || chain[1] != "cn:cu" || chain[2] != "cn" || chain[3] != "global" {
		t.Fatalf("BucketChain = %v", chain)
	}
	if MapRegion("Reserved|Reserved|Reserved|0|0") != BucketUnknown {
		t.Fatal("reserved mapped to non-unknown")
	}
	if MapRegion("中国|新疆|乌鲁木齐|China Unicom|CN") != "cn:cu:xinjiang" {
		t.Fatal("xinjiang unicom mapping mismatch")
	}
	if MapRegion("中国|澳门特别行政区|澳门|CTM|MO") != "intl:mo" {
		t.Fatal("macao mapping mismatch")
	}
}

func TestVIndexCacheNotReadyAndCorruptFiles(t *testing.T) {
	var nilCache *VIndexCache
	if nilCache.Lookup("1.1.1.1") != BucketUnknown {
		t.Fatal("nil cache must return unknown")
	}
	emptyDir := t.TempDir()
	unready := OpenDir(emptyDir)
	defer unready.Close()
	if v4, v6 := unready.Ready(); v4 || v6 {
		t.Fatalf("empty dir reported ready: %v %v", v4, v6)
	}
	if unready.Lookup("8.8.8.8") != BucketUnknown || unready.Lookup("2001:4860::1") != BucketUnknown {
		t.Fatal("unready cache must return unknown")
	}

	// 损坏的 xdb 文件被拒绝，且通过 OpenDir 加载时安全降级为 unknown
	badPath := filepath.Join(t.TempDir(), "ip2region_v4.xdb")
	if err := os.WriteFile(badPath, []byte("corrupt-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(badPath, ""); err == nil {
		t.Fatal("corrupt short xdb accepted")
	}

	// 家族错配（把 v6 当作 v4 打开）必须拒绝
	v6Path := buildTestXDB(t, true, []testSegment{
		{netip.MustParseAddr("2001:4860::"), netip.MustParseAddr("2001:4860:ffff:ffff:ffff:ffff:ffff:ffff"), "United States|0|0|Google|US"},
	})
	if _, err := Open(v6Path, ""); err == nil {
		t.Fatal("v6 xdb accepted as v4")
	}

	// 在 OpenDir 中写入截断的假文件也不会导致崩溃，依然返回 unknown
	corruptDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(corruptDir, "ip2region_v4.xdb"), make([]byte, 600*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	corruptCache := OpenDir(corruptDir)
	defer corruptCache.Close()
	if corruptCache.Lookup("1.1.1.1") != BucketUnknown {
		t.Fatal("corrupt dir cache must return unknown")
	}
}

func TestVIndexCacheReloadFamiliesIndependent(t *testing.T) {
	cache := OpenDir(t.TempDir())
	defer cache.Close()
	if v4, v6 := cache.Ready(); v4 || v6 {
		t.Fatalf("expected unready cache initially, got v4=%v v6=%v", v4, v6)
	}

	v4Path := buildTestXDB(t, false, []testSegment{
		{netip.MustParseAddr("1.0.0.0"), netip.MustParseAddr("1.0.255.255"), "中国|广东省|深圳市|电信|CN"},
	})
	v6Path := buildTestXDB(t, true, []testSegment{
		{netip.MustParseAddr("240e:100::"), netip.MustParseAddr("240e:100:ffff:ffff:ffff:ffff:ffff:ffff"), "中国|北京市|北京市|电信|CN"},
	})
	badPath := filepath.Join(t.TempDir(), "bad.xdb")
	if err := os.WriteFile(badPath, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 先热加载 v4（v6 损坏）：v4 就绪且 v6 不破坏，返回对应族错误。
	v4Err, v6Err := cache.ReloadFamilies(v4Path, badPath)
	if v4Err != nil || v6Err == nil {
		t.Fatalf("expected v4 ok + v6 err, got v4Err=%v v6Err=%v", v4Err, v6Err)
	}
	if v4, v6 := cache.Ready(); !v4 || v6 {
		t.Fatalf("expected partial ready (v4=true, v6=false), got v4=%v v6=%v", v4, v6)
	}
	if got := cache.Lookup("1.0.1.1"); got != "cn:ct:guangdong" {
		t.Fatalf("Lookup v4 after partial reload = %q", got)
	}

	// 再独立热加载 v6，同时故意传损坏 v4：已就绪的 v4 必须保持可用，且 v6 切换就绪。
	v4Err, v6Err = cache.ReloadFamilies(badPath, v6Path)
	if v4Err == nil || v6Err != nil {
		t.Fatalf("expected v4 err + v6 ok, got v4Err=%v v6Err=%v", v4Err, v6Err)
	}
	if v4, v6 := cache.Ready(); !v4 || !v6 {
		t.Fatalf("expected both ready, got v4=%v v6=%v", v4, v6)
	}
	if got := cache.Lookup("1.0.1.1"); got != "cn:ct:guangdong" {
		t.Fatalf("existing v4 disrupted by failed reload: %q", got)
	}
	if got := cache.Lookup("240e:100::1"); got != "cn:ct:beijing" {
		t.Fatalf("Lookup v6 after reload = %q", got)
	}
}
