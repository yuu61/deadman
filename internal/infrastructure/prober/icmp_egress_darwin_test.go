package prober

import (
	"net"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// An IPv4 echo that names its interface is bound to it, as XNU ignores the control message
// on an ICMP socket, and its reply still arrives.
func TestDarwinIPv4EchoIsBoundToItsInterface(t *testing.T) {
	loopback, err := net.InterfaceByName("lo0")
	if err != nil {
		t.Fatal(err)
	}

	for _, privileged := range []bool{false, true} {
		t.Run("raw="+strconv.FormatBool(privileged), func(t *testing.T) {
			direct := probe.Direct{Source: probe.SourceInterface("lo0")}
			p := &icmpPinger{
				dest: compiled(
					t,
					probe.Spec{Addr: "127.0.0.1", Params: direct},
				).Destination(),
				source:     direct.Source,
				privileged: privileged,
				echo:       probe.EchoOptions{Size: probe.PayloadBytes(probe.DirectPayloadSize)},
			}

			discard(
				unix.Close(openBSDTestEchoSocket(t, p, "127.0.0.1")),
			) // skips without the privilege.

			conn, err := p.listenNativeEcho(&net.IPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()

			if got := boundInterface(t, conn.PacketConn); got != loopback.Index {
				t.Errorf("bound to interface %d, want lo0 (%d)", got, loopback.Index)
			}

			if result := p.sendNativeEcho(t.Context()); !result.IsSuccess() {
				t.Errorf("loopback: %+v", result)
			}
		})
	}
}

func boundInterface(t *testing.T, conn net.PacketConn) int {
	t.Helper()

	socket, ok := conn.(syscall.Conn)
	if !ok {
		t.Fatalf("%T has no file descriptor", conn)
	}

	raw, err := socket.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}

	var (
		index  int
		optErr error
	)

	err = raw.Control(func(fd uintptr) {
		index, optErr = unix.GetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF)
	})
	if err != nil || optErr != nil {
		t.Fatal(err, optErr)
	}

	return index
}
