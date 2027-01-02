package tui

import (
	"time"

	"github.com/yuu61/deadman/internal/domain/monitor"
)

// The time marks of a RESULT bar, each one cell between two results. They are no glyph of a
// result, and need no color.
const (
	tenSecondMark = ":"
	minuteMark    = "|"
)

// markStep is the shortest time between two marks.
const markStep = 10 * time.Second

// barSpan is a run of the results in a RESULT bar, from the one at from until before the
// one at to, newest first. mark is the time mark that follows it, "" after the last.
type barSpan struct {
	from, to int
	mark     string
}

// barSpans divides the results that the target's RESULT bar has room for, with the timeline
// on, at the time marks between them. The last span ends at the last result shown.
func (m Model) barSpans(target monitor.Snapshot) []barSpan {
	var spans []barSpan

	marks := marksFor(target, min(target.Len(), m.resW))
	from, room := 0, m.resW

	for i := range target.Len() {
		if i > 0 && room > 0 {
			if mark := marks.between(target.SentAt(i), target.SentAt(i-1)); mark != "" {
				spans = append(spans, barSpan{from: from, to: i, mark: mark})
				from = i
				room--
			}
		}

		if room == 0 {
			return append(spans, barSpan{from: from, to: i})
		}

		room--
	}

	return append(spans, barSpan{from: from, to: target.Len()})
}

// shownResults is how many of t's results its RESULT bar shows.
func (m Model) shownResults(t monitor.Snapshot) int {
	if !m.timeline {
		return min(t.Len(), m.resW)
	}

	spans := m.barSpans(t)

	return spans[len(spans)-1].to
}

// timeMarks tells which marks a row takes.
type timeMarks struct{ tenSeconds, minutes bool }

// marksFor leaves out a mark that would follow nearly every one of t's n newest results,
// where it takes their room and tells nothing: the ten-second one where most of them are ten
// seconds apart or more, and likewise the minute one. Most, since a single pause, as of a
// suspended machine, is where a mark is wanted.
func marksFor(t monitor.Snapshot, n int) timeMarks {
	tens, minutes := 0, 0 // the gaps shorter than each.

	for i := 1; i < n; i++ {
		gap := t.SentAt(i - 1).Sub(t.SentAt(i))
		if gap < markStep {
			tens++
		}

		if gap < time.Minute {
			minutes++
		}
	}

	return timeMarks{tenSeconds: 2*tens >= n-1, minutes: 2*minutes >= n-1}
}

// between is the mark between two successive results sent at older and newer: of the longest
// boundary of the clock that lies between them, or "".
func (k timeMarks) between(older, newer time.Time) string {
	crossed := func(unit time.Duration) bool {
		seconds := int64(unit / time.Second)

		return older.Unix()/seconds != newer.Unix()/seconds
	}

	switch {
	case k.minutes && crossed(time.Minute):
		return minuteMark
	case k.tenSeconds && crossed(markStep):
		return tenSecondMark
	default:
		return ""
	}
}
