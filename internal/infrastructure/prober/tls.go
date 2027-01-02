package prober

import (
	"crypto/tls"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// newTLSPinger times a TCP connection and the TLS handshake on it, from the start of the
// connection as the QUIC probe does, so the RTT covers two round trips (three before TLS 1.3)
// and the crypto work of both ends.
func newTLSPinger(dest probe.Destination, params probe.TLS) *tcpPinger {
	p := newTCPPinger(dest, probe.TCP{
		Port: params.Port, Family: params.Family, Timeout: params.Timeout,
	})

	dialer := tls.Dialer{Config: handshakeTLSConfig(dest, probe.Handshake(params))}
	p.connect = dialer.DialContext

	return p
}

// handshakeTLSConfig is the TLS side of a probe that times a handshake. The SNI is sent even
// with verification off, and some front ends require it, so a bare-IP target, whose plan has
// none, may need an explicit sni= to complete the handshake (documented in
// docs/configuration.md).
func handshakeTLSConfig(dest probe.Destination, params probe.Handshake) *tls.Config {
	serverName := params.SNI

	// With verification on, an address is what its certificate is checked against. crypto/tls
	// sends no SNI for one. A certificate names no zone.
	if ip, ok := dest.IP(); ok && serverName == "" {
		serverName = ip.WithZone("").String()
	}

	// #nosec G402 -- TLS verification is opt-in via verify=on; these probes target
	// endpoints (often by IP) where a SAN/cert check would otherwise fail every probe.
	return &tls.Config{
		InsecureSkipVerify: params.Verify != probe.VerifyEnabled,
		ServerName:         serverName,
	}
}
