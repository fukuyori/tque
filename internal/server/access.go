package server

import (
	"net"
	"net/netip"
)

// Access limits the PCs that may connect to the LAN listener (§8.3). Deny
// wins over Allow. With no Allow, every address not denied is accepted.
type Access struct {
	Allow, Deny []netip.Prefix
}

// Permits reports whether a connection from addr is accepted.
func (a Access) Permits(addr netip.Addr) bool {
	// A link-local IPv6 peer carries a zone (fe80::1%12), which no prefix
	// contains; compare the address alone.
	addr = addr.WithZone("").Unmap()
	for _, p := range a.Deny {
		if p.Contains(addr) {
			return false
		}
	}
	if len(a.Allow) == 0 {
		return true
	}
	for _, p := range a.Allow {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// limitListener closes connections from refused addresses before the TLS
// handshake, so a refused PC sees neither the certificate nor the API.
type limitListener struct {
	net.Listener
	access Access
	logf   func(string, ...any)
}

func (l limitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ap, perr := netip.ParseAddrPort(c.RemoteAddr().String())
		if perr == nil && l.access.Permits(ap.Addr()) {
			return c, nil
		}
		l.logf("refused a connection from %s (allow/deny)", c.RemoteAddr())
		c.Close()
	}
}
