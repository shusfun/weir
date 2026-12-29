package subout

import "testing"

func TestSingboxDomesticDNSServersBounds(t *testing.T) {
	if _, err := singboxDomesticDNSServers(nil); err == nil {
		t.Fatal("expected error for nil domestic plain DNS list")
	}
	if _, err := singboxDomesticDNSServers([]string{}); err == nil {
		t.Fatal("expected error for empty domestic plain DNS list")
	}
	single, err := singboxDomesticDNSServers([]string{"223.5.5.5"})
	if err != nil {
		t.Fatalf("single entry error: %v", err)
	}
	if len(single) != 1 || single[0]["tag"] != "dns-cn" || single[0]["server"] != "223.5.5.5" {
		t.Fatalf("single entry servers = %#v", single)
	}
	dual, err := singboxDomesticDNSServers([]string{"223.5.5.5", "119.29.29.29"})
	if err != nil {
		t.Fatalf("dual entry error: %v", err)
	}
	if len(dual) != 2 || dual[0]["tag"] != "dns-cn" || dual[1]["tag"] != "dns-cn-backup" || dual[1]["server"] != "119.29.29.29" {
		t.Fatalf("dual entry servers = %#v", dual)
	}
}
