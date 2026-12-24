//go:build !linux

package prober

import (
	"context"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// Send sends the echo and times its reply in user space (icmp_native.go).
func (p *icmpPinger) Send(ctx context.Context) probe.Result { return p.sendNativeEcho(ctx) }
