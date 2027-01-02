package prober

import (
	"context"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// startReplyWait is the context of an ICMP probe's reply wait, started within the caller's
// ctx.
func startReplyWait(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, icmpTimeout)
}

// unansweredResult is the result of an echo whose reply wait ended in readErr: the time ran
// out on a silent target, which is loss, or the socket failed, which observed nothing.
func unansweredResult(readErr error) probe.Result {
	if isTimeout(readErr) {
		return probe.FailedResult()
	}

	return probe.UnavailableResult()
}
