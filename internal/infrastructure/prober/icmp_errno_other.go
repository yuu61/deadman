//go:build !windows

package prober

import "syscall"

// The reports of an ICMP socket that the native echo path does not end its probe on.
const (
	errSendQueueFull   = syscall.ENOBUFS  // the output queue is full.
	errMessageTooLarge = syscall.EMSGSIZE // only Windows reports it for a received message.
)
