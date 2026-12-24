package prober

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// errReplyTimeout is the cause of an ICMP probe's own reply deadline. It tells the target's
// silence, which is loss, from the end of the caller's context, which observed nothing.
var errReplyTimeout = errors.New("no ICMP reply in time")

// startReplyWait is the context of an ICMP probe's reply wait, started within the caller's
// ctx. Every path starts its wait here: without the cause, a target's silence would read as
// the caller's deadline (echoReadError).
func startReplyWait(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(ctx, icmpTimeout, errReplyTimeout)
}

// awaitExpiry waits for ctx to end when err is a timeout and ctx's deadline has passed, and
// returns at once otherwise. A socket given the same deadline can time out before the
// context's own timer fires; only the ended context tells whose deadline it was.
func awaitExpiry(ctx context.Context, err error) {
	if deadline, ok := ctx.Deadline(); ok && isTimeout(err) && !time.Now().Before(deadline) {
		<-ctx.Done()
	}
}

// echoReadError treats the probe's response deadline as loss (nil), while preserving
// caller cancellation and socket failures as unobserved results.
func echoReadError(ctx context.Context, readErr error) error {
	awaitExpiry(ctx, readErr)

	if ctx.Err() != nil && !errors.Is(context.Cause(ctx), errReplyTimeout) {
		return ctx.Err()
	}

	if isTimeout(readErr) {
		return nil
	}

	return fmt.Errorf("read an ICMP reply: %w", readErr)
}

// unansweredResult is the result of a direct echo whose reply wait ended in readErr.
func unansweredResult(ctx context.Context, readErr error) probe.Result {
	if echoReadError(ctx, readErr) != nil {
		return probe.UnavailableResult()
	}

	return probe.FailedResult()
}
