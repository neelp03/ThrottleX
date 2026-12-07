package clientip

import (
	"net/netip"
	"testing"
)

func TestKey(t *testing.T) {
	tests := map[string]string{
		"192.0.2.1":                 "192.0.2.1",
		"::ffff:192.0.2.1":          "192.0.2.1",
		"2001:db8:1:2:3:4:5:6":      "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff::1":      "2001:db8:1:2::/64",
		"2001:db8:1:3::1":           "2001:db8:1:3::/64",
		"::1":                       "::/64",
		"fe80::1234:5678:9abc:def0": "fe80::/64",
	}
	for in, want := range tests {
		if got := Key(netip.MustParseAddr(in)); got != want {
			t.Errorf("Key(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestParseHostPort(t *testing.T) {
	tests := map[string]string{
		"192.0.2.1:1234":    "192.0.2.1",
		"192.0.2.1":         "192.0.2.1",
		"[2001:db8::1]:443": "2001:db8::1",
		"2001:db8::1":       "2001:db8::1",
		"[fe80::1%eth0]:80": "fe80::1",
	}
	for in, want := range tests {
		got, err := ParseHostPort(in)
		if err != nil || got.String() != want {
			t.Errorf("ParseHostPort(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	for _, in := range []string{"", "bufconn", "example.com:80", "300.1.1.1"} {
		if _, err := ParseHostPort(in); err == nil {
			t.Errorf("ParseHostPort(%q): expected an error", in)
		}
	}
}

func TestFromForwardedFor(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	tests := []struct {
		name         string
		remote       string
		forwardedFor []string
		want         string
		wantErr      bool
	}{
		{"direct client, header ignored", "198.51.100.7", []string{"1.2.3.4"}, "198.51.100.7", false},
		{"one proxy", "10.0.0.1", []string{"198.51.100.7"}, "198.51.100.7", false},
		{"two proxies", "10.0.0.1", []string{"198.51.100.7, 10.0.0.2"}, "198.51.100.7", false},
		{"two headers", "10.0.0.1", []string{"198.51.100.7", "10.0.0.2"}, "198.51.100.7", false},
		// A client sends a fake address on the left. The proxy appends the real address.
		{"spoofed address on the left", "10.0.0.1", []string{"1.2.3.4, 198.51.100.7"}, "198.51.100.7", false},
		{"all trusted", "10.0.0.1", []string{"10.0.0.3, 10.0.0.2"}, "10.0.0.3", false},
		{"no header", "10.0.0.1", nil, "10.0.0.1", false},
		{"address with a port", "10.0.0.1", []string{"[2001:db8::1]:5555"}, "2001:db8::1", false},
		{"not valid", "10.0.0.1", []string{"not-an-ip"}, "", true},
	}
	for _, tt := range tests {
		got, err := FromForwardedFor(netip.MustParseAddr(tt.remote), tt.forwardedFor, trusted)
		if (err != nil) != tt.wantErr || (err == nil && got.String() != tt.want) {
			t.Errorf("%s: FromForwardedFor = %v, %v; want %s", tt.name, got, err, tt.want)
		}
	}
}

func TestPrivateNetworks(t *testing.T) {
	for _, in := range []string{"10.1.2.3", "172.16.0.1", "192.168.1.1", "127.0.0.1", "fd00::1", "::1"} {
		if !isTrusted(netip.MustParseAddr(in), PrivateNetworks()) {
			t.Errorf("%s is not in PrivateNetworks", in)
		}
	}
	for _, in := range []string{"8.8.8.8", "2001:db8::1", "172.32.0.1"} {
		if isTrusted(netip.MustParseAddr(in), PrivateNetworks()) {
			t.Errorf("%s is in PrivateNetworks", in)
		}
	}
}
