// Package visitor tells who asks.
package visitor

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// The networks of IPv6 around an address.
const (
	visitorBits   = 64
	householdBits = 56
	siteBits      = 48

	// How many visitors they count for.
	householdVisitors = 2
	siteVisitors      = 4
)

// Visitor is somebody on the other side of the connection.
type Visitor struct {
	// Address is the network address.
	Address string
	// Network is the address, or with IPv6 the whole network, because one visitor has all of it.
	Network string
	// Around are the wider networks of IPv6, the narrowest first.
	Around []Around
	// Shared is set when the address belongs to a proxy that says nothing about who came through it.
	Shared bool
}

// Around is a network around a visitor.
type Around struct {
	Network string
	// Visitors is how many visitors it counts for.
	Visitors int
}

// networks are all of them, with that of the visitor first.
func (v *Visitor) networks() []Around {
	return append([]Around{{Network: v.Network, Visitors: 1}}, v.Around...)
}

// Household is what one connection to the internet has as a rule: an address, or with IPv6 the network of a customer.
func (v *Visitor) Household() string {
	if len(v.Around) > 0 {
		return v.Around[0].Network
	}

	return v.Network
}

// Of looks at a request. Behind a proxy the visitor is the last address that the proxy wrote down. Whoever is on this
// side of the proxy may lie about it.
func Of(request *http.Request) Visitor {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		host = request.RemoteAddr
	}

	peer, err := netip.ParseAddr(host)
	if err != nil {
		return Visitor{Address: host, Network: host, Shared: true}
	}

	peer = peer.WithZone("").Unmap()
	if !peer.IsLoopback() && !peer.IsPrivate() {
		return visitor(peer)
	}

	came := request.Header.Values("X-Forwarded-For")
	if len(came) == 0 {
		return Visitor{Address: peer.String(), Network: peer.String(), Shared: true}
	}

	last := came[len(came)-1]

	address, err := netip.ParseAddr(strings.TrimSpace(last[strings.LastIndexByte(last, ',')+1:]))
	if err != nil {
		return Visitor{Address: peer.String(), Network: peer.String(), Shared: true}
	}

	return visitor(address.WithZone("").Unmap())
}

// Proxied tells whether a request came from this side of a proxy, so that what it says about the visitor counts.
func Proxied(request *http.Request) bool {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		return false
	}

	peer, err := netip.ParseAddr(host)

	return err == nil && (peer.Unmap().IsLoopback() || peer.Unmap().IsPrivate())
}

// visitor finds the networks around an address. A customer gets one of those of IPv6 from his provider. With IPv4 many
// people share what is wider than one address.
func visitor(address netip.Addr) Visitor {
	found := Visitor{Address: address.String(), Network: address.String()}
	if !address.Is6() {
		return found
	}

	within := func(bits int) string { return netip.PrefixFrom(address, bits).Masked().String() }
	found.Network = within(visitorBits)
	found.Around = []Around{{within(householdBits), householdVisitors}, {within(siteBits), siteVisitors}}

	return found
}
