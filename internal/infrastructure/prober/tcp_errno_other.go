//go:build !windows

package prober

import "syscall"

// A connect's report of no answer: its timeout, and the network's notice that the host
// cannot be reached (the BSDs report a neighbor that never answered ARP as EHOSTDOWN).
const (
	errTCPTimeout     = syscall.ETIMEDOUT
	errTCPHostUnreach = syscall.EHOSTUNREACH
	errTCPHostDown    = syscall.EHOSTDOWN
)
