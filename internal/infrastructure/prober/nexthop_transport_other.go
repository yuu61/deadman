//go:build !linux

package prober

import (
	"errors"
	"net"

	"github.com/yuu61/deadman/internal/domain/probe"
)

var errNoTransport = errors.New("next-hop forcing is only supported on Linux")

// newLinkTransport has no transport to return: next-hop forcing is a Linux-only feature,
// since the AF_PACKET L2 injection it relies on has no portable equivalent. New refuses a
// forced target here before it is reached (unsendableOn).
func newLinkTransport() (linkTransport, error) { return nil, errNoTransport }

// listenReplies fails for the same reason: a forced target is never built here, and the
// kernel-timestamped reply socket it reads on is Linux's.
func listenReplies(probe.Family, net.IP, int) (replyWaiter, error) { return nil, errNoTransport }
