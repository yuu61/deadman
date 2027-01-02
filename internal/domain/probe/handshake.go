package probe

import (
	"errors"
	"strings"
)

// Handshake is the shape of the parameters that the methods timing a handshake with the
// target share: TLS has no others, and QUIC adds its ALPN.
type Handshake struct {
	Port Port   // port=, 443 by default.
	SNI  string // sni=; by default the target's host name, or none for an IP literal.
	// Family is resolve_family=, as for Direct.
	Family Family
	// Verify is verify=, off by default: these probes commonly target an endpoint by IP,
	// where a certificate check would fail every probe.
	Verify  Verification
	Timeout Timeout // timeout=: how long to wait for the handshake.
}

// defaultHandshakePort is the port dialed without an explicit one: HTTPS's, which HTTP/3
// takes too.
const defaultHandshakePort = 443

// resolve is the part of Compile the methods share; m names the one in an error.
func (h Handshake) resolve(m Method, dest Destination) (Handshake, error) {
	port, err := h.Port.resolve(m, PortNumber(defaultHandshakePort))
	if err != nil {
		return Handshake{}, err
	}

	verify, err := h.Verify.resolve(VerifyDisabled)
	if err != nil {
		return Handshake{}, err
	}

	family, err := resolveFamily(dest, h.Family)
	if err != nil {
		return Handshake{}, err
	}

	err = checkName("sni", h.SNI)
	if err != nil {
		return Handshake{}, err
	}

	if name, ok := dest.Name(); ok && h.SNI == "" {
		h.SNI = name
	}

	timeout, err := h.Timeout.resolveWait(handshakeWait)
	if err != nil {
		return Handshake{}, err
	}

	h.Port, h.Verify, h.Family, h.Timeout = port, verify, family, timeout

	return h, nil
}

// TLS times a TCP connection and the TLS handshake on it (MethodTLS). A device on the path
// can complete the connection for a target it never reaches, but not the handshake.
type TLS Handshake

func (TLS) local() {}

func (TLS) method() Method { return MethodTLS }

func (t TLS) compile(dest Destination) (Params, error) {
	h, err := Handshake(t).resolve(MethodTLS, dest)
	if err != nil {
		return nil, err
	}

	return TLS(h), nil
}

func (t TLS) identity(b *strings.Builder) {
	writeKey(b, t.Port.String())
	writeKey(b, t.Family.resolveSpelling())
	writeKey(b, t.SNI)
	writeKey(b, t.Verify.resolveSpelling())
}

// QUIC times a QUIC handshake with the target (MethodQUIC).
type QUIC struct {
	Handshake

	ALPN string // alpn=, "h3" by default.
}

// defaultQUICALPN is the protocol offered by a QUIC probe without an explicit ALPN.
const defaultQUICALPN = "h3"

const maxALPNLength = 255

func (QUIC) local() {}

func (QUIC) method() Method { return MethodQUIC }

func (q QUIC) compile(dest Destination) (Params, error) {
	h, err := q.resolve(MethodQUIC, dest)
	if err != nil {
		return nil, err
	}

	q.Handshake = h
	if q.ALPN == "" {
		q.ALPN = defaultQUICALPN
	}

	if len(q.ALPN) > maxALPNLength {
		return nil, errors.New("ALPN exceeds 255 bytes")
	}

	return q, nil
}

func (q QUIC) identity(b *strings.Builder) {
	writeKey(b, q.Port.String())
	writeKey(b, q.Family.resolveSpelling())
	writeKey(b, q.ALPN)
	writeKey(b, q.SNI)
	writeKey(b, q.Verify.resolveSpelling())
}
