//go:build !windows

package prober

import "syscall"

// Errors the classifier leaves unavailable, which tcp.go therefore never names.
const (
	errTCPRefused    = syscall.ECONNREFUSED
	errTCPNetUnreach = syscall.ENETUNREACH
)
