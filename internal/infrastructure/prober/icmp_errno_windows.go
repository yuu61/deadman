package prober

import "golang.org/x/sys/windows"

// Winsock errors differ from syscall's POSIX errno constants on Windows, which are
// placeholders here that no call returns.
const (
	errSendQueueFull   = windows.WSAENOBUFS  // the output queue is full.
	errMessageTooLarge = windows.WSAEMSGSIZE // a received message did not fit the buffer.
)
