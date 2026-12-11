package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestHostNames(t *testing.T) {
	for n, ok := range map[string]bool{"ai": true, "ai-box": true, "ai.example.lan": true, "x1": true,
		"": false, "-ai": false, "ai-": false, "a_b": false, "AI": false, "10.0.0.5": false, "localhost": false,
		"localhost.lan": false, "a..b": false, "a b": false, "--help": false} {
		if validHostName(n) != ok {
			t.Errorf("validHostName(%q) != %v", n, ok)
		}
	}
	for z, ok := range map[string]bool{"UTC": true, "Europe/Berlin": true, "America/Argentina/Buenos_Aires": true, "Etc/GMT+5": true,
		"-UTC": false, "--yes": false, "../x": false, "Europe/../x": false, "Europe//Berlin": false, "a/b/c/d": false} {
		if validTimeZone(z) != ok {
			t.Errorf("validTimeZone(%q) != %v", z, ok)
		}
	}
}

func TestParseStatic(t *testing.T) {
	for _, tc := range []struct {
		w  []string
		ok bool
	}{
		{[]string{"192.168.1.20/24", "192.168.1.1"}, true},
		{[]string{"192.168.1.20/24", "192.168.1.1", "1.1.1.1,9.9.9.9"}, true},
		{[]string{"192.168.1.20/24", "192.168.1.1", "2620:fe::fe"}, false}, // ipv4.dns takes no IPv6
		{[]string{"192.168.1.20/24", "192.168.1.1", "1.1.1.1,2.2.2.2,3.3.3.3,4.4.4.4"}, false},
		{[]string{"192.168.1.20/24", "10.0.0.1"}, false},
		{[]string{"192.168.1.0/24", "192.168.1.1"}, false},
		{[]string{"192.168.1.255/24", "192.168.1.1"}, false},
		{[]string{"192.168.1.20/24", "192.168.1.255"}, false},
		{[]string{"192.168.1.20/31", "192.168.1.21"}, false},
		{[]string{"192.168.1.20", "192.168.1.1"}, false},
		{[]string{"::ffff:192.168.1.20/120", "192.168.1.1"}, false},
		{[]string{"192.168.1.20/24"}, false},
	} {
		if _, err := parseStatic(tc.w); (err == nil) != tc.ok {
			t.Errorf("parseStatic(%q) = %v, want ok=%v", tc.w, err, tc.ok)
		}
	}
}

func TestRouteAndARP(t *testing.T) {
	d := t.TempDir()
	route := filepath.Join(d, "route")
	os.WriteFile(route, []byte("Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n"+
		"enp1s0\t00000000\t0101A8C0\t0003\t0\t0\t101\t00000000\t0\t0\t0\n"+
		"enp2s0\t00000000\t0102A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n"+
		"enp3s0\t00000000\t0103A8C0\t0002\t0\t0\t1\t00000000\t0\t0\t0\n"+ // not up
		"enp1s0\t0001A8C0\t00000000\t0001\t0\t0\t101\t00FFFFFF\t0\t0\t0\n"), 0o644)
	if dev, gw := defaultRoute(route, ""); dev != "enp2s0" || gw.String() != "192.168.2.1" {
		t.Errorf("lowest metric: %s %s", dev, gw)
	}
	if dev, gw := defaultRoute(route, "enp1s0"); dev != "enp1s0" || gw.String() != "192.168.1.1" {
		t.Errorf("on enp1s0: %s %s", dev, gw)
	}
	if dev, gw := defaultRoute(route, "enp3s0"); dev != "" || gw != nil {
		t.Errorf("a route that isn't up: %s %s", dev, gw)
	}
	arp := filepath.Join(d, "arp")
	os.WriteFile(arp, []byte("IP address       HW type     Flags       HW address            Mask     Device\n"+
		"192.168.1.1      0x1         0x2         52:54:00:12:34:56     *        enp1s0\n"+
		"192.168.1.2      0x1         0x0         00:00:00:00:00:00     *        enp1s0\n"+
		"192.168.1.3      0x1         0x2         00:00:00:00:00:00     *        enp1s0\n"+
		"192.168.2.1      0x1         0x2         52:54:00:12:34:57     *        enp2s0\n"), 0o644)
	for ip, want := range map[string]bool{"192.168.1.1": true, "192.168.1.2": false, "192.168.1.3": false, "192.168.2.1": false} {
		if got := arpComplete(arp, "enp1s0", parseIP(ip)); got != want {
			t.Errorf("arpComplete(%s) = %v", ip, got)
		}
	}
}

func parseIP(s string) net.IP { return net.ParseIP(s) }
