// Package clientip finds the IP address of a client and makes a rate-limit
// key from it. The packages httplimit and grpclimit use it.
package clientip

import (
	"errors"
	"net"
	"net/netip"
	"strings"
)

// IPv6Bits is the number of bits of an IPv6 address that Key keeps. One
// client usually has a full /64 network. Without the mask, a client could
// use a different address for each request and get a new limit each time.
const IPv6Bits = 64

// ErrNoAddress is the error when a request has no valid client address.
var ErrNoAddress = errors.New("clientip: no valid client address")

// Key returns the rate-limit key for an IP address. An IPv4 address is the
// key itself. An IPv6 address becomes its /64 network, for example
// "2001:db8:1:2::/64". An IPv4 address in IPv6 form becomes an IPv4 address.
func Key(addr netip.Addr) string {
	addr = addr.Unmap()
	if addr.Is4() {
		return addr.String()
	}
	prefix, _ := addr.Prefix(IPv6Bits)
	return prefix.String()
}

// ParseHostPort returns the IP address in an address of the form "host:port"
// or "host", for example the RemoteAddr of an HTTP request.
func ParseHostPort(hostport string) (netip.Addr, error) {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	// Remove the zone of an IPv6 address, for example "fe80::1%eth0"
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, ErrNoAddress
	}
	return addr, nil
}

// FromForwardedFor returns the address of the client of a request that went
// through proxies. remote is the address of the connection. forwardedFor
// contains the values of the X-Forwarded-For headers, in order.
//
// FromForwardedFor reads the addresses from right to left, starting with
// remote. It returns the first address that is not in trusted. Each proxy
// adds the address of its client to the right of X-Forwarded-For, so the
// addresses on the right are the most reliable. A client can only add
// addresses on the left, and FromForwardedFor stops before them.
//
// If remote is not in trusted, the request did not come through a trusted
// proxy, and FromForwardedFor returns remote. If all addresses are trusted,
// it returns the leftmost address.
func FromForwardedFor(remote netip.Addr, forwardedFor []string, trusted []netip.Prefix) (netip.Addr, error) {
	if !isTrusted(remote, trusted) {
		return remote, nil
	}
	var hops []string
	for _, header := range forwardedFor {
		for _, hop := range strings.Split(header, ",") {
			if hop = strings.TrimSpace(hop); hop != "" {
				hops = append(hops, hop)
			}
		}
	}
	client := remote
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := ParseHostPort(hops[i])
		if err != nil {
			// A trusted proxy wrote an address that is not valid
			return netip.Addr{}, ErrNoAddress
		}
		client = addr
		if !isTrusted(addr, trusted) {
			return addr, nil
		}
	}
	return client, nil
}

// isTrusted returns true if addr is in one of the prefixes.
func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	addr = addr.Unmap()
	for _, p := range trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// PrivateNetworks returns the private and loopback networks: 10.0.0.0/8,
// 172.16.0.0/12, 192.168.0.0/16, 127.0.0.0/8, fc00::/7 and ::1/128. Use it as
// the trusted proxies when your proxies are in your private network.
func PrivateNetworks() []netip.Prefix {
	return []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("::1/128"),
	}
}
