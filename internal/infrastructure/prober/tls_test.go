package prober

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/domain/probe"
)

// tlsPinger is the TLS probe of host on the port of endpoint.
func tlsPinger(t *testing.T, host, endpoint string, params probe.TLS) *tcpPinger {
	t.Helper()

	address, err := netip.ParseAddrPort(endpoint)
	if err != nil {
		t.Fatal(err)
	}

	params.Port = probe.PortNumber(int(address.Port()))

	p, err := New(compiled(t, probe.Spec{Addr: host, Params: params}), "row#1")
	if err != nil {
		t.Fatal(err)
	}

	pinger, ok := p.(*tcpPinger)
	if !ok {
		t.Fatalf("unexpected adapter %T", p)
	}

	return pinger
}

// testCertificate is valid for 127.0.0.1, ::1 and example.com, and signed by no authority
// this host knows.
func testCertificate() (tls.Certificate, *x509.Certificate) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()

	return server.TLS.Certificates[0], server.Certificate()
}

// tlsSession is what a server saw of one connection: the SNI, and how reading after the
// handshake ended.
type tlsSession struct {
	serverName string
	end        error
}

// tlsLoopback is a server that shakes hands and waits for its client to close, one
// connection at a time.
func tlsLoopback(t *testing.T, certificate tls.Certificate) (string, <-chan tlsSession) {
	t.Helper()

	listener := listenTCP(t, "127.0.0.1")
	sessions := make(chan tlsSession, 1)

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}

			server := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{certificate}})

			_, err = server.Read(make([]byte, 1)) // shakes hands first.
			sessions <- tlsSession{server.ConnectionState().ServerName, err}

			discard(server.Close())
		}
	}()

	return listener.Addr().String(), sessions
}

func awaitTLSSession(t *testing.T, sessions <-chan tlsSession) tlsSession {
	t.Helper()

	select {
	case session := <-sessions:
		return session
	case <-time.After(3 * time.Second):
		t.Fatal("the probe left its connection open")

		return tlsSession{}
	}
}

// Every successful round shakes hands and then closes as TLS does, without application data.
func TestTLSShakesHandsAndCloses(t *testing.T) {
	certificate, _ := testCertificate()
	endpoint, sessions := tlsLoopback(t, certificate)
	p := tlsPinger(t, "127.0.0.1", endpoint, probe.TLS{})

	for round := range 12 {
		if result := p.Send(t.Context()); !result.IsSuccess() || result.RTT <= 0 {
			t.Fatalf("round %d: result = %+v, want a reply", round, result)
		}

		session := awaitTLSSession(t, sessions)
		if session.serverName != "" || !errors.Is(session.end, io.EOF) {
			t.Fatalf("round %d: session = %+v, want no SNI and a clean close", round, session)
		}
	}
}

// A device on the path may complete the connection for a target that never answers: that is
// the target's silence, which a TCP probe cannot see.
func TestTLSConnectionWithoutAHandshakeCountsAsLoss(t *testing.T) {
	endpoint := listenTCP(t, "127.0.0.1").Addr().String() // the kernel accepts for it.

	if result := tcpForEndpoint(t, endpoint).Send(t.Context()); !result.IsSuccess() {
		t.Fatalf("TCP connection = %+v, want a reply", result)
	}

	const timeout = 200 * time.Millisecond

	p := tlsPinger(t, "127.0.0.1", endpoint, probe.TLS{Timeout: probe.TimeoutAfter(timeout)})

	start := time.Now()
	result := p.Send(t.Context())
	elapsed := time.Since(start)

	assertTCPTimeout(t, result)

	if elapsed < timeout || elapsed > 2*time.Second {
		t.Errorf("gave up after %v, want %v", elapsed, timeout)
	}
}

func TestCancelEndsATLSHandshake(t *testing.T) {
	listener := listenTCP(t, "127.0.0.1")
	started := make(chan struct{})

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		_, err = conn.Read(make([]byte, 1))
		if err != nil {
			return
		}

		close(started)

		_, err = io.Copy(io.Discard, conn) // until the probe closes it.
		if err != nil {
			t.Log(err)
		}
	}()

	p := tlsPinger(t, "127.0.0.1", listener.Addr().String(), probe.TLS{})
	assertCancelEndsSend(t, p.Send, started)
}

// A handshake that fails is not the target's silence, and not the answer asked for either.
func TestTLSHandshakeErrorsAreUnobserved(t *testing.T) {
	certificate, _ := testCertificate()
	trustless, _ := tlsLoopback(t, certificate)

	answering := func(reply string) string {
		listener := listenTCP(t, "127.0.0.1")

		go func() {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			defer conn.Close()

			_, err = io.WriteString(conn, reply)
			if err != nil {
				t.Error(err)
			}
		}()

		return listener.Addr().String()
	}

	closed := listenTCP(t, "127.0.0.1")
	refusing := closed.Addr().String()

	err := closed.Close()
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name     string
		endpoint string
		params   probe.TLS
	}{
		{"untrusted_certificate", trustless, probe.TLS{Verify: probe.VerifyEnabled}},
		{"not_tls", answering("HTTP/1.1 400 Bad Request\r\n\r\n"), probe.TLS{}},
		{"closed_at_once", answering(""), probe.TLS{}},
		{"refused", refusing, probe.TLS{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := tlsPinger(t, "127.0.0.1", c.endpoint, c.params)
			assertUnobservedProbe(t, p.Send(t.Context()), probe.Unavailable)
		})
	}
}

// The server is asked for the plan's name, with verification off as well, which needs no
// authority and so leaves the probe as New made it.
func TestTLSSendsItsSNI(t *testing.T) {
	certificate, _ := testCertificate()
	endpoint, sessions := tlsLoopback(t, certificate)

	useProbeDNS(t, []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil)

	for _, c := range []struct{ host, sni, want string }{
		{"127.0.0.1", "", ""},
		{"127.0.0.1", "front.example", "front.example"},
		{"example.com", "", "example.com"},
		{"example.com", "front.example", "front.example"},
	} {
		p := tlsPinger(t, c.host, endpoint, probe.TLS{SNI: c.sni})
		if result := p.Send(t.Context()); !result.IsSuccess() {
			t.Fatalf("%s sni=%q: result = %+v, want a reply", c.host, c.sni, result)
		}

		if session := awaitTLSSession(t, sessions); session.serverName != c.want {
			t.Errorf("%s sni=%q: SNI = %q, want %q", c.host, c.sni, session.serverName, c.want)
		}
	}
}

// verify=on checks the certificate against the SNI, and against the address of a target that
// has none.
func TestTLSVerifiesTheNameItAsksFor(t *testing.T) {
	certificate, authority := testCertificate()
	endpoint, sessions := tlsLoopback(t, certificate)

	useProbeDNS(t, []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil)

	for _, c := range []struct {
		name     string
		host     string
		sni      string
		wantSNI  string
		verified bool
	}{
		{"address", "127.0.0.1", "", "", true},
		{"address_with_sni", "127.0.0.1", "example.com", "example.com", true},
		{"address_with_other_sni", "127.0.0.1", "other.example", "other.example", false},
		{"name", "example.com", "", "example.com", true},
		{"other_name", "monitor.example.invalid", "", "monitor.example.invalid", false},
		{"other_name_with_sni", "monitor.example.invalid", "example.com", "example.com", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			params := probe.TLS{SNI: c.sni, Verify: probe.VerifyEnabled, Family: probe.FamilyIPv4}
			p := tlsPinger(t, c.host, endpoint, params)

			compiledParams, ok := compiled(t, probe.Spec{Addr: c.host, Params: params}).Params().(probe.TLS)
			if !ok {
				t.Fatal("the TLS parameters compiled to another method's")
			}

			config := handshakeTLSConfig(p.dest, probe.Handshake(compiledParams))
			config.RootCAs = x509.NewCertPool()
			config.RootCAs.AddCert(authority)
			p.connect = (&tls.Dialer{Config: config}).DialContext

			result := p.Send(t.Context())
			if result.IsSuccess() != c.verified {
				t.Errorf("result = %+v, want verified = %v", result, c.verified)
			}

			if session := awaitTLSSession(t, sessions); session.serverName != c.wantSNI {
				t.Errorf("SNI = %q, want %q", session.serverName, c.wantSNI)
			}
		})
	}
}

// The route check is a plain connection's: it sends nothing, so it must not wait for a
// handshake.
func TestTLSRouteCheckIsPlain(t *testing.T) {
	endpoint := listenTCP(t, "127.0.0.1").Addr().String()
	p := tlsPinger(t, "127.0.0.1", endpoint, probe.TLS{})
	p.connect = func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errTCPHostUnreach}
	}

	target := monitor.NewTarget("row#1", "target", "127.0.0.1")
	target.Consume(p.Send(t.Context()))

	if got := target.Snapshot(); got.State != monitor.Down {
		t.Errorf("state = %v, want the notice counted as loss", got.State)
	}
}
