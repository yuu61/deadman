package tui

import (
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/yuu61/deadman/internal/application/monitoring"
)

// inbox gathers the events of finished tasks until Update takes them all at once. Bubble
// Tea renders a frame after every message, and an async round finishes every row's probe
// at about the same time: with a message for each, hundreds of rows would spend the
// round's second on frames that nobody sees.
//
// Tasks put their events from their own goroutines and never wait for Update.
type inbox struct {
	mu     sync.Mutex
	events []monitoring.Event
}

// eventsReady tells Update that the inbox holds events. One is under way whenever it does,
// and never two.
type eventsReady struct{}

// put adds event, and reports whether the inbox was empty: Update must then be told.
func (b *inbox) put(event monitoring.Event) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.events = append(b.events, event)

	return len(b.events) == 1
}

// take empties the inbox, returning its events in the order they were put.
func (b *inbox) take() []monitoring.Event {
	b.mu.Lock()
	defer b.mu.Unlock()

	events := b.events
	b.events = nil

	return events
}

// command runs task as a command that leaves its event in the inbox. It sends no message,
// and so causes no frame, when the task has nothing to report or an eventsReady that will
// deliver the event is already under way.
func (b *inbox) command(task monitoring.Task) tea.Cmd {
	return func() tea.Msg {
		event, ok := task()
		if !ok || !b.put(event) {
			return nil
		}

		return eventsReady{}
	}
}
