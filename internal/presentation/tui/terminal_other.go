//go:build !unix

package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"
)

// WatchTerminal is a no-op on platforms without SIGHUP (e.g. Windows), where the 'R'
// key triggers a reload instead.
func WatchTerminal(_ context.Context, _ *tea.Program) <-chan error {
	done := make(chan error)
	close(done)

	return done
}
