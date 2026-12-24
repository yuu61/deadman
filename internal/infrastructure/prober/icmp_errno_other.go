//go:build !windows

package prober

import "syscall"

// errSendQueueFull is the report of a full output queue.
const errSendQueueFull = syscall.ENOBUFS
