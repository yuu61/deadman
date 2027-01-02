//go:build linux

package prober

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net"
	"os"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

func TestNeighborRequestTargetsOneEntry(t *testing.T) {
	for _, address := range []string{"192.0.2.1", "2001:db8::1"} {
		ip := net.ParseIP(address)

		raw, family, err := neighborRequest(7, ip)
		if err != nil {
			t.Fatal(err)
		}

		msgs, err := syscall.ParseNetlinkMessage(raw)
		if err != nil || len(msgs) != 1 {
			t.Fatalf("invalid request: %v, messages=%d", err, len(msgs))
		}

		m := msgs[0]
		if m.Header.Type != unix.RTM_GETNEIGH || m.Header.Flags != unix.NLM_F_REQUEST ||
			m.Header.Seq != 1 {
			t.Fatalf("request must query a single entry: %+v", m.Header)
		}

		var nd unix.NdMsg

		_, err = binary.Decode(m.Data, binary.NativeEndian, &nd)
		if err != nil || nd.Ifindex != 7 || int(nd.Family) != family {
			t.Fatalf("wrong neighbor selector: %+v, %v", nd, err)
		}

		attr := m.Data[unix.SizeofNdMsg:]
		if binary.NativeEndian.Uint16(attr[2:]) != unix.NDA_DST ||
			!net.IP(attr[unix.SizeofRtAttr:]).Equal(ip) {
			t.Fatalf("wrong destination attribute: %x", attr)
		}
	}
}

func neighborMessage(t *testing.T, kind uint16, value any) []byte {
	t.Helper()

	data, err := binary.Append(nil, binary.NativeEndian, value)
	if err != nil {
		t.Fatal(err)
	}

	n := uint64(len(data)) + unix.SizeofNlMsghdr
	if n > math.MaxUint32 {
		t.Fatal("test reply exceeds netlink message length")

		return nil
	}

	header := unix.NlMsghdr{Len: uint32(n), Type: kind, Seq: 1}

	raw, err := binary.Append(nil, binary.NativeEndian, header)
	if err != nil {
		t.Fatal(err)
	}

	return append(raw, data...)
}

func TestNeighborReplyDistinguishesCacheErrors(t *testing.T) {
	for _, c := range []struct {
		name string
		raw  []byte
		want error
	}{
		{"absent", neighborMessage(t, unix.NLMSG_ERROR, -int32(unix.ENOENT)), nil},
		{"permission", neighborMessage(t, unix.NLMSG_ERROR, -int32(unix.EPERM)), unix.EPERM},
		{"interrupted", neighborMessage(t, unix.NLMSG_ERROR, -int32(unix.EINTR)), unix.EINTR},
		{"short error", neighborMessage(t, unix.NLMSG_ERROR, uint16(0)), errors.New("short")},
		{"ack", neighborMessage(t, unix.NLMSG_ERROR, int32(0)), errors.New("ack")},
		{"empty", nil, errors.New("empty")},
		{"truncated", []byte{1, 2, 3}, errors.New("truncated")},
	} {
		t.Run(c.name, func(t *testing.T) {
			mac, state, err := neighborReply(c.raw, unix.AF_INET, 7, net.ParseIP("192.0.2.1"))
			if mac != nil || state != unix.NUD_NONE {
				t.Fatalf("error response produced a neighbor: %s, %d", mac, state)
			}

			if (err == nil) != (c.want == nil) {
				t.Fatalf("error=%v, want %v", err, c.want)
			}

			var errno syscall.Errno
			if errors.As(c.want, &errno) && !errors.Is(err, errno) {
				t.Fatalf("error=%v, want %v", err, errno)
			}
		})
	}
}

func TestNeighborReplyReadsARPAndNDP(t *testing.T) {
	mac := net.HardwareAddr{0, 1, 2, 3, 4, 5}

	for _, address := range []string{"192.0.2.1", "2001:db8::1"} {
		ip := net.ParseIP(address)

		raw, family, err := neighborRequest(7, ip)
		if err != nil {
			t.Fatal(err)
		}

		for _, state := range []uint16{
			unix.NUD_INCOMPLETE, unix.NUD_REACHABLE, unix.NUD_STALE, unix.NUD_DELAY,
			unix.NUD_PROBE, unix.NUD_FAILED, unix.NUD_NOARP, unix.NUD_PERMANENT,
		} {
			// Reuse the selector's destination attribute in a kernel-style reply.
			data := bytes.Clone(raw[unix.SizeofNlMsghdr:])
			nd := unix.NdMsg{Family: data[0], Ifindex: 7, State: state}

			_, err = binary.Encode(data, binary.NativeEndian, nd)
			if err != nil {
				t.Fatal(err)
			}

			attr := unix.RtAttr{Len: unix.SizeofRtAttr + 6, Type: unix.NDA_LLADDR}

			data, err = binary.Append(data, binary.NativeEndian, attr)
			if err != nil {
				t.Fatal(err)
			}

			data = append(data, mac...)
			data = append(data, 0, 0) // rtattr alignment.

			got, st, err := neighborReply(
				neighborMessage(t, unix.RTM_NEWNEIGH, data),
				family, 7, ip,
			)
			if err != nil {
				t.Fatal(err)
			}

			var want net.HardwareAddr // only a state that vouches for one hands it out.

			switch state {
			case unix.NUD_INCOMPLETE, unix.NUD_FAILED, unix.NUD_NOARP:
			default:
				want = mac
			}

			if st != nudState(state) || !bytes.Equal(got, want) {
				t.Fatalf("%s state=%#x: MAC=%s state=%#x, want %s", address, state, got, st, want)
			}
		}
	}
}

// A permanent entry on a link without addresses (a tun) is confirmed, but there is no MAC to
// send to.
func TestNeighborReplyWithoutAMACIsNoEntry(t *testing.T) {
	ip := net.ParseIP("2001:db8::1")

	raw, family, err := neighborRequest(7, ip)
	if err != nil {
		t.Fatal(err)
	}

	data := raw[unix.SizeofNlMsghdr:]
	nd := unix.NdMsg{Family: data[0], Ifindex: 7, State: unix.NUD_PERMANENT}

	_, err = binary.Encode(data, binary.NativeEndian, nd)
	if err != nil {
		t.Fatal(err)
	}

	attr := unix.RtAttr{Len: unix.SizeofRtAttr, Type: unix.NDA_LLADDR}

	data, err = binary.Append(data, binary.NativeEndian, attr)
	if err != nil {
		t.Fatal(err)
	}

	mac, state, err := neighborReply(
		neighborMessage(t, unix.RTM_NEWNEIGH, data), family, 7, ip,
	)
	if err != nil || mac != nil || state != unix.NUD_NONE {
		t.Fatalf("MAC=%v state=%#x error=%v, want no entry", mac, state, err)
	}
}

func TestNeighLookupMissingEntryOnKernel(t *testing.T) {
	iface, err := net.InterfaceByName("lo")
	if err != nil {
		t.Skip(err)
	}

	for _, ip := range []net.IP{net.ParseIP("192.0.2.254"), net.ParseIP("2001:db8::ffff")} {
		mac, state, err := neighLookup(t.Context(), iface.Index, ip)
		if err != nil || mac != nil || state != unix.NUD_NONE {
			t.Fatalf("absent neighbor: MAC=%s state=%d error=%v", mac, state, err)
		}
	}
}

func TestResolveNeighborCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	kicked := false
	start := time.Now()

	_, err := resolveNeighbor(
		ctx,
		func(context.Context) (net.HardwareAddr, nudState, error) { return nil, unix.NUD_NONE, nil },
		func(context.Context) error {
			kicked = true

			cancel()

			return nil
		},
	)
	if !kicked || !errors.Is(err, context.Canceled) || time.Since(start) >= neighborResolveTimeout {
		t.Fatalf("cancellation: kicked=%v error=%v elapsed=%s", kicked, err, time.Since(start))
	}
}

// neighborIn is the MAC neighLookup hands out for an entry in state whose MAC is mac.
func neighborIn(state nudState, mac net.HardwareAddr) net.HardwareAddr {
	if !state.usable() {
		return nil
	}

	return mac
}

// The outcome of a gateway that never becomes REACHABLE, by the states the kernel goes
// through once it was kicked. Only a gateway the kernel was seen asking can be silent.
func TestResolveNeighborTellsSilenceFromNotAsking(t *testing.T) {
	mac := net.HardwareAddr{0, 1, 2, 3, 4, 5}

	type reading struct {
		since time.Duration // since the kick.
		state nudState
	}

	for _, c := range []struct {
		name   string
		before nudState
		after  []reading
		want   error // nil when the MAC the kernel still has is used.
		kick   error
	}{
		{
			name: "no answer", before: unix.NUD_NONE,
			after: []reading{{0, unix.NUD_INCOMPLETE}}, want: errGatewayUnresolved,
		},
		{
			name: "the kick failed, but other traffic made the kernel ask", before: unix.NUD_NONE,
			after: []reading{{0, unix.NUD_INCOMPLETE}}, want: errGatewayUnresolved,
			kick: unix.EPERM,
		},
		{
			name: "the kick failed while the kernel was asking already", before: unix.NUD_INCOMPLETE,
			after: []reading{{0, unix.NUD_INCOMPLETE}}, want: errGatewayUnresolved,
			kick: unix.EPERM,
		},
		{
			name: "no answer, asked again after an earlier failure", before: unix.NUD_FAILED,
			after: []reading{{0, unix.NUD_INCOMPLETE}},
			want:  errGatewayUnresolved,
		},
		{
			name: "an earlier question is over by the kick", before: unix.NUD_INCOMPLETE,
			after: []reading{{0, unix.NUD_NONE}},
			want:  errGatewayUnresolved,
		},
		{
			name: "the question is over before the first poll", before: unix.NUD_NONE,
			after: []reading{{0, unix.NUD_INCOMPLETE}, {time.Millisecond, unix.NUD_FAILED}},
			want:  errGatewayUnresolved,
		},
		{
			name: "the kernel drops the entry while asking", before: unix.NUD_NONE,
			after: []reading{{0, unix.NUD_INCOMPLETE}, {100 * time.Millisecond, unix.NUD_NONE}},
			want:  errGatewayUnresolved,
		},
		{
			name: "a known gateway stops answering", before: unix.NUD_DELAY,
			after: []reading{
				{0, unix.NUD_DELAY},
				{100 * time.Millisecond, unix.NUD_PROBE},
				{300 * time.Millisecond, unix.NUD_FAILED},
			},
			want: errGatewayUnresolved,
		},
		{
			name: "a known gateway, unconfirmed", before: unix.NUD_STALE,
			after: []reading{{0, unix.NUD_DELAY}}, want: nil,
		},
		{
			name: "a known gateway, asked again", before: unix.NUD_STALE,
			after: []reading{{0, unix.NUD_PROBE}}, want: nil,
		},
		{
			name: "nothing to resolve", before: unix.NUD_NONE,
			after: []reading{{0, unix.NUD_NONE}}, want: errGatewayUnasked,
		},
		{
			name: "a link without ARP", before: unix.NUD_NONE,
			after: []reading{{0, unix.NUD_NOARP}}, want: errGatewayUnasked,
		},
		{
			name: "a failure left from earlier", before: unix.NUD_FAILED,
			after: []reading{{0, unix.NUD_FAILED}},
			want:  errGatewayUnasked,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var kicked time.Time

				got, err := resolveNeighbor(t.Context(),
					func(context.Context) (net.HardwareAddr, nudState, error) {
						state := c.before

						if !kicked.IsZero() {
							for _, r := range c.after {
								if time.Since(kicked) >= r.since {
									state = r.state
								}
							}
						}

						return neighborIn(state, mac), state, nil
					},
					func(context.Context) error {
						kicked = time.Now()

						return c.kick
					},
				)
				if !errors.Is(err, c.want) {
					t.Fatalf("error = %v, want %v", err, c.want)
				}

				if c.want == nil && !bytes.Equal(got, mac) {
					t.Fatalf("MAC = %s, want the kernel's %s", got, mac)
				}
			})
		})
	}
}

// A confirmed entry is used at once, without a kick.
func TestResolveNeighborUsesAConfirmedEntry(t *testing.T) {
	mac := net.HardwareAddr{0, 1, 2, 3, 4, 5}

	for _, state := range []nudState{unix.NUD_REACHABLE, unix.NUD_PERMANENT} {
		got, err := resolveNeighbor(t.Context(),
			func(context.Context) (net.HardwareAddr, nudState, error) { return mac, state, nil },
			func(context.Context) error {
				t.Errorf("state %#x: kicked a confirmed gateway", state)

				return nil
			},
		)
		if err != nil || !bytes.Equal(got, mac) {
			t.Errorf("state %#x: MAC=%s error=%v, want %s", state, got, err, mac)
		}
	}
}

// The neighbor socket runs out at the same instant as the context, and either timer can
// win. Once the gateway was asked, a poll cut off by it is the gateway's silence whichever
// did, not a lookup error.
func TestResolveNeighborLookupTimeoutIsNotAnError(t *testing.T) {
	for range 200 {
		synctest.Test(t, func(t *testing.T) {
			kicked, polled := false, false

			_, err := resolveNeighbor(t.Context(),
				func(ctx context.Context) (net.HardwareAddr, nudState, error) {
					if !kicked {
						return nil, unix.NUD_NONE, nil
					}

					if !polled {
						polled = true

						return nil, unix.NUD_INCOMPLETE, nil
					}

					deadline, _ := ctx.Deadline()
					<-time.After(time.Until(deadline))

					return nil, unix.NUD_NONE, os.ErrDeadlineExceeded
				},
				func(context.Context) error {
					kicked = true

					return nil
				},
			)
			if !errors.Is(err, errGatewayUnresolved) {
				t.Fatalf("silent gateway: error=%v, want unresolved", err)
			}
		})
	}
}

// A lookup that fails says nothing about the gateway, so it is never the silence that
// counts as loss: neither one refused, before or after the gateway was asked, nor one that
// ran out of time before it was.
func TestResolveNeighborPropagatesLookupError(t *testing.T) {
	expire := func(ctx context.Context) error {
		deadline, _ := ctx.Deadline()
		<-time.After(time.Until(deadline))

		return os.ErrDeadlineExceeded
	}
	deny := func(context.Context) error { return unix.EPERM }

	for _, c := range []struct {
		name  string
		asked bool // the gateway was asked before the lookup fails.
		fail  func(context.Context) error
		want  error
	}{
		{"refused before asking", false, deny, unix.EPERM},
		{"refused after asking", true, deny, unix.EPERM},
		{"out of time before asking", false, expire, os.ErrDeadlineExceeded},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				asked := false

				_, err := resolveNeighbor(t.Context(),
					func(ctx context.Context) (net.HardwareAddr, nudState, error) {
						if asked != c.asked {
							return nil, unix.NUD_NONE, nil
						}

						return nil, unix.NUD_NONE, c.fail(ctx)
					},
					func(context.Context) error {
						asked = true

						return nil
					},
				)
				if !errors.Is(err, c.want) || errors.Is(err, errGatewayUnresolved) {
					t.Errorf("error = %v, want %v", err, c.want)
				}

				if asked != c.asked {
					t.Errorf("gateway asked = %v, want %v", asked, c.asked)
				}
			})
		})
	}
}

// A gateway that could not be asked was not silent: without an entry to fall back on, the
// outcome is why it was not asked. An entry the kernel still has serves either way.
func TestResolveNeighborUnaskedGatewayIsNotSilent(t *testing.T) {
	mac := net.HardwareAddr{0, 1, 2, 3, 4, 5}

	for _, c := range []struct {
		name  string
		state nudState
		want  error
	}{
		{"no entry", unix.NUD_NONE, unix.EPERM},
		{"stale entry", unix.NUD_STALE, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got, err := resolveNeighbor(
					t.Context(),
					func(context.Context) (net.HardwareAddr, nudState, error) {
						return neighborIn(c.state, mac), c.state, nil
					},
					func(context.Context) error { return unix.EPERM },
				)
				if !errors.Is(err, c.want) || errors.Is(err, errGatewayUnresolved) {
					t.Errorf("error = %v, want %v", err, c.want)
				}

				if c.want == nil && !bytes.Equal(got, mac) {
					t.Errorf("MAC = %s, want the stale %s", got, mac)
				}
			})
		})
	}
}

// kickNeighbor says whether the datagram left.
func TestKickNeighborReportsItsFailure(t *testing.T) {
	gone := &net.Interface{Index: 999999, Name: "deadman-gone0"}

	err := kickNeighbor(t.Context(), gone, net.ParseIP("127.0.0.1"))
	if err == nil {
		t.Error("asked out of an interface that does not exist")
	}

	lo, err := net.InterfaceByName("lo")
	if err != nil || lo.Flags&net.FlagUp == 0 {
		t.Skip("no loopback interface that is up")
	}

	err = kickNeighbor(t.Context(), lo, net.ParseIP("127.0.0.1"))
	if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
		t.Skipf("may not bind a socket to %s (CAP_NET_RAW before Linux 5.7): %v", lo.Name, err)
	}

	if err != nil {
		t.Errorf("asking out of %s: %v", lo.Name, err)
	}
}
