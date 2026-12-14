package prober

import "golang.org/x/sys/windows"

// Errors the classifier leaves unavailable, which tcp.go therefore never names.
const (
	errTCPRefused    = windows.WSAECONNREFUSED
	errTCPNetUnreach = windows.WSAENETUNREACH
)
