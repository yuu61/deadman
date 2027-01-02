package prober

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/domain/probe"
)

func TestTCPDialResults(t *testing.T) {
	hostUnreach := os.NewSyscallError("connect", errTCPHostUnreach)

	for _, c := range []struct {
		name       string
		err        error
		routeFails bool // whether this host's own route to the target fails.
		want       probe.ResultCode
	}{
		{"connected", nil, false, probe.Success},
		// RST, ICMP port-unreachable and local rejection can share this errno.
		{
			"ambiguous_refusal", os.NewSyscallError("connect", errTCPRefused), false,
			probe.Unavailable,
		},
		{"socket_timeout", os.NewSyscallError("connect", errTCPTimeout), false, probe.Failed},
		// A neighbor that never answered, or a router's host unreachable.
		{"host_unreachable", hostUnreach, false, probe.Failed},
		{"host_down", os.NewSyscallError("connect", errTCPHostDown), false, probe.Failed},
		// This host's own unreachable route raises the same errno before sending anything.
		{"local_unreachable_route", hostUnreach, true, probe.Unavailable},
		{"deadline", context.DeadlineExceeded, false, probe.Failed},
		// This host's missing route and a router's net unreachable share this errno.
		{"no_route", os.NewSyscallError("connect", errTCPNetUnreach), false, probe.Unavailable},
		// IPv6's administratively prohibited and a local refusal share this errno.
		{"access_denied", os.NewSyscallError("connect", syscall.EACCES), false, probe.Unavailable},
		{"socket_error", errors.New("too many open files"), false, probe.Unavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := c.err
			if err != nil {
				err = &net.OpError{Op: "dial", Net: "tcp", Err: fmt.Errorf("dial failed: %w", err)}
			}

			asked := false
			result := tcpDialResult(err, 1.25, func() bool {
				asked = true

				return c.routeFails
			})

			if result.Code != c.want {
				t.Fatalf("result = %+v, want %v", result, c.want)
			}

			// Only an unreachable notice costs the route check its socket.
			unreachable := errors.Is(c.err, errTCPHostUnreach) || errors.Is(c.err, errTCPHostDown)
			if asked != unreachable {
				t.Errorf("route checked = %v, want %v", asked, unreachable)
			}

			if c.want == probe.Success && result.RTT != 1.25 {
				t.Errorf("RTT = %v, want 1.25", result.RTT)
			}

			if c.want != probe.Success && result.RTT != 0 {
				t.Errorf("unobserved RTT = %v, want 0", result.RTT)
			}

			target := monitor.NewTarget("tcp", "host", "192.0.2.1")
			target.Consume(result)

			if c.want == probe.Unavailable && target.Snapshot().Stats != (monitor.Stats{}) {
				t.Fatal("unobserved result entered statistics")
			}

			if c.want == probe.Failed && target.Snapshot().Loss != 1 {
				t.Fatal("unanswered connection was not counted as loss")
			}
		})
	}
}

// Every successful round must close its connection without sending application data.
func TestTCPConnectAndClose(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1"} {
		t.Run(host, func(t *testing.T) {
			listener := listenTCP(t, host)
			p := tcpForEndpoint(t, listener.Addr().String())

			const rounds = 12

			closed := make(chan error, 1)

			go func() {
				for range rounds {
					conn, err := listener.Accept()
					if err != nil {
						closed <- err

						return
					}

					err = conn.SetReadDeadline(time.Now().Add(time.Second))
					if err == nil {
						var data [1]byte

						count, readErr := conn.Read(data[:])
						if count != 0 || !errors.Is(readErr, io.EOF) {
							err = fmt.Errorf(
								"connection did not close without data: count=%d, err=%w",
								count,
								readErr,
							)
						}
					}

					discard(conn.Close())

					if err != nil {
						closed <- err

						return
					}
				}

				closed <- nil
			}()

			for range rounds {
				if result := p.Send(t.Context()); result.Code != probe.Success {
					t.Fatalf("connect result = %+v", result)
				}
			}

			select {
			case err := <-closed:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("server did not observe all connections closing")
			}
		})
	}
}

// Even a real loopback RST is ambiguous through the ordinary dial API.
func TestTCPConnectionRefusedIsUnobserved(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1"} {
		t.Run(host, func(t *testing.T) {
			listener := listenTCP(t, host)
			p := tcpForEndpoint(t, listener.Addr().String())

			err := listener.Close()
			if err != nil {
				t.Fatal(err)
			}

			assertUnobservedProbe(t, p.Send(t.Context()), probe.Unavailable)
		})
	}
}

func listenTCP(t *testing.T, host string) net.Listener {
	t.Helper()

	var config net.ListenConfig

	listener, err := config.Listen(t.Context(), "tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		if host == "::1" {
			t.Skipf("IPv6 loopback unavailable: %v", err)
		}

		t.Fatal(err)
	}

	t.Cleanup(func() { discard(listener.Close()) })

	return listener
}

func tcpForEndpoint(t *testing.T, endpoint string) probe.Pinger {
	t.Helper()

	host, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		t.Fatal(err)
	}

	number, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}

	p, err := New(
		compiled(t, probe.Spec{Addr: host, Params: probe.TCP{Port: probe.PortNumber(number)}}),
		"tcp",
	)
	if err != nil {
		t.Fatal(err)
	}

	return p
}

// Both adapters of a connection take their family from the plan. A name of no family is IPv4's
// for a TCP probe, and the resolver's choice for a TLS one.
func TestNewTCPPingerFamily(t *testing.T) {
	port := probe.PortNumber(53)

	for _, c := range []struct {
		addr    string
		params  probe.LocalParams
		network string
	}{
		{"example.com", probe.TCP{Port: port}, networkIPv4},
		{"example.com", probe.TCP{Port: port, Family: probe.FamilyIPv4}, networkIPv4},
		{"example.com", probe.TCP{Port: port, Family: probe.FamilyIPv6}, networkIPv6},
		{"::1", probe.TCP{Port: port}, networkIPv6},
		{"example.com", probe.TLS{Port: port}, networkAny},
		{"example.com", probe.TLS{Port: port, Family: probe.FamilyIPv4}, networkIPv4},
		{"example.com", probe.TLS{Port: port, Family: probe.FamilyIPv6}, networkIPv6},
		{"::1", probe.TLS{Port: port}, networkIPv6},
	} {
		plan := compiled(t, probe.Spec{Addr: c.addr, Params: c.params})

		p, err := New(plan, "row#1")
		if err != nil {
			t.Fatal(err)
		}

		tcp, ok := p.(*tcpPinger)
		if !ok || tcp.network != c.network || tcp.dest != plan.Destination() || tcp.port != "53" {
			t.Errorf("%s %+v: unexpected pinger %+v", c.addr, c.params, p)
		}
	}
}
