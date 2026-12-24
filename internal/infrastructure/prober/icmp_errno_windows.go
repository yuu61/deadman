package prober

import "golang.org/x/sys/windows"

// errSendQueueFull is the report of a full output queue. Winsock has its own; syscall's
// ENOBUFS is a placeholder here that no call returns.
const errSendQueueFull = windows.WSAENOBUFS
