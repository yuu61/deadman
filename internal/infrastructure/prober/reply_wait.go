package prober

import "github.com/yuu61/deadman/internal/domain/probe"

// unansweredResult is the result of an echo whose reply wait ended in readErr: the time ran
// out on a silent target, which is loss, or the socket failed, which observed nothing.
func unansweredResult(readErr error) probe.Result {
	if isTimeout(readErr) {
		return probe.FailedResult()
	}

	return probe.UnavailableResult()
}
