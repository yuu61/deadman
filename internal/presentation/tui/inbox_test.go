package tui

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/application/monitoring"
	"github.com/yuu61/deadman/internal/domain/probe"
)

// pacedModel is an idleModel over rows targets that all answer at once. Its waits are over
// at once too, and recorded in the returned slice.
func pacedModel(t *testing.T, rows int, o testOptions) (Model, *[]time.Duration) {
	t.Helper()

	lines := make([]config.Line, rows)
	for i := range lines {
		lines[i] = config.Target{
			Name: fmt.Sprintf("host-%d", i), Addr: "192.0.2.1", Params: probe.Direct{},
		}
	}

	waits := &[]time.Duration{}
	m := idleModel(t, monitoring.NewService(monitoring.Ports{
		NewPinger: func(probe.Plan, string) (probe.Pinger, error) {
			return &repliesInTurn{
				reply: func(int) probe.Result { return probe.SuccessResult(5) },
			}, nil
		},
		LoadConfig: sourceOf(lines, o).load,
		Host:       stubHost{},
		Wait: func(ctx context.Context, d time.Duration) bool {
			*waits = append(*waits, d)

			return ctx.Err() == nil
		},
	}), o)

	return m, waits
}

// Only the first event of an empty inbox sends a message, which delivers those that join
// it, in order. A task with nothing to report sends none and leaves nothing.
func TestInboxTellsUpdateOnce(t *testing.T) {
	m, _ := pacedModel(t, 1, testOptions{})
	start := m.inbox.command(m.session.Start())
	silent := m.inbox.command(func() (monitoring.Event, bool) { return nil, false })

	for round := range 2 {
		if msg := silent(); msg != nil {
			t.Fatalf("round %d: a task without an event sent %T", round, msg)
		}

		if msg := start(); msg != (eventsReady{}) {
			t.Fatalf("round %d: the first event sent %T, want eventsReady", round, msg)
		}

		if msg := start(); msg != nil {
			t.Fatalf("round %d: the second event sent %T while the first waits", round, msg)
		}

		if events := m.inbox.take(); len(events) != 2 || slices.Contains(events, nil) {
			t.Fatalf("round %d: took %v, want the two events", round, events)
		}
	}
}

// The results of an async round that are there together reach their rows in one Update, so
// they cost one frame rather than one each.
func TestAsyncResultsShareOneUpdate(t *testing.T) {
	const rows = 40

	m, _ := pacedModel(t, rows, testOptions{Async: true})
	m, cmd := updateModel(t, m, m.inbox.command(m.session.Start())())

	probes, ok := cmd().(tea.BatchMsg)
	if !ok || len(probes) != rows {
		t.Fatalf("the round started %d probes, want %d", len(probes), rows)
	}

	var sent []tea.Msg

	for _, run := range probes {
		if msg := run(); msg != nil {
			sent = append(sent, msg)
		}
	}

	if len(sent) != 1 {
		t.Fatalf("%d results sent %d messages, want 1", rows, len(sent))
	}

	m, next := updateModel(t, m, sent[0])
	for i := range rows {
		if snapshotAt(t, m, i).Snt != 1 || m.inflight[i] {
			t.Fatalf("row %d was not recorded by the Update", i)
		}
	}

	if m.tick != 2 || next == nil {
		t.Fatalf(
			"tick=%d next=%v, want the round completed and the next scheduled",
			m.tick,
			next != nil,
		)
	}
}

// The default round has one task at a time, so gathering events changes nothing for it:
// each step of the arrow and each result still gets its own Update, the probes 50 ms apart
// and the rounds a second.
func TestSequentialRoundKeepsItsPace(t *testing.T) {
	const rows = 3

	m, waits := pacedModel(t, rows, testOptions{})
	cmd := m.inbox.command(m.session.Start())

	for round := range 2 {
		m, cmd = updateModel(t, m, cmd()) // the round starts.

		for row := range rows {
			m, cmd = updateModel(t, m, cmd())
			if m.arrowIdx != row || snapshotAt(t, m, row).Snt != round {
				t.Fatalf("round %d: arrow on %d, want %d with its result still to come",
					round, m.arrowIdx, row)
			}

			m, cmd = updateModel(t, m, cmd())
			if snapshotAt(t, m, row).Snt != round+1 {
				t.Fatalf("round %d: row %d has no result", round, row)
			}
		}
	}

	const gap = 50 * time.Millisecond

	want := []time.Duration{0, 0, gap, gap, time.Second, 0, gap, gap}
	if !slices.Equal(*waits, want) {
		t.Errorf("waits = %v, want %v", *waits, want)
	}
}
