package prober

import (
	"context"
	"time"
)

// discard drops the error of a best-effort call on purpose: one whose failure leaves
// nothing to retry or report. Naming the drop keeps every one greppable, while errcheck
// still flags a `_ =` or a blank result written by accident.
func discard(error) {}

// deadliner is a connection, or a socket's file, whose reads and writes a deadline ends.
type deadliner interface{ SetDeadline(t time.Time) error }

// interruptOnDone ends the reads and writes of conn when ctx does: one that is parked, or
// that comes later, fails with a timeout. The returned stop cancels the interruption once
// the wait is over.
//
// It is the only way a connection here gets a deadline, and a function that waits on one
// calls it itself. ctx's deadline copied to the socket as well would be a second clock for
// the same wait: whoever saw one run out before the other would have to guess which it was.
//
// SetDeadline's error is dropped: it fails only on a connection that is already closed, where
// the parked call has returned with its own error anyway.
func interruptOnDone(ctx context.Context, conn deadliner) func() bool {
	return context.AfterFunc(ctx, func() { discard(conn.SetDeadline(time.Now())) })
}
