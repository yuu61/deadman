package logfile

import (
	"errors"
	"testing"
)

// A failure lasts until the row that failed writes again, however long it lasted.
func TestLogHealthClearsWhenFailedRowsWriteAgain(t *testing.T) {
	h := newLogHealth()
	h.setRows([]string{"a", "b"})

	full := errors.New("disk full")

	for range 3 {
		h.record("a", full)
		h.record("b", full)
	}

	h.record("a", nil)

	if !errors.Is(h.current(), full) {
		t.Fatalf("current = %v while b still fails, want %v", h.current(), full)
	}

	h.record("b", nil)

	if h.current() != nil {
		t.Fatalf("current = %v after every row wrote again, want nil", h.current())
	}
}

// One row's failing file keeps the failure steady while the other rows write fine.
func TestLogHealthHoldsOneRowsFailure(t *testing.T) {
	h := newLogHealth()
	h.setRows([]string{"a", "b", "c"})

	denied := errors.New("permission denied")

	for range 5 {
		h.record("a", nil)
		h.record("b", denied)
		h.record("c", nil)

		if !errors.Is(h.current(), denied) {
			t.Fatalf("current = %v, want %v", h.current(), denied)
		}
	}
}

// A reload cuts a pass short, so a row can go unwritten for longer than a pass while it is
// still monitored. Its failure lasts until it writes again.
func TestLogHealthHoldsAFailureAcrossReloads(t *testing.T) {
	h := newLogHealth()
	denied := errors.New("permission denied")

	for range 3 {
		h.setRows([]string{"a", "b", "failing"})
		h.record("a", nil)
		h.record("b", nil)
		h.record("failing", denied)

		for range 3 {
			h.setRows([]string{"a", "b", "failing"})
			h.record("a", nil)
			h.record("b", nil)

			if !errors.Is(h.current(), denied) {
				t.Fatalf("current = %v before the row wrote again, want %v", h.current(), denied)
			}
		}
	}
}

// A row a reload removed can never recover, so its failure goes with it, and a line of it
// that was still queued does not bring the failure back. A row that stays keeps its own.
func TestLogHealthForgetsRemovedRows(t *testing.T) {
	h := newLogHealth()
	h.setRows([]string{"gone", "kept"})

	full := errors.New("disk full")

	h.record("gone", full)
	h.record("kept", full)
	h.setRows([]string{"kept"})

	if !errors.Is(h.current(), full) {
		t.Fatalf("current = %v while the row that stays fails, want %v", h.current(), full)
	}

	h.record("kept", nil)
	h.record("gone", full)

	if h.current() != nil {
		t.Fatalf("current = %v after the removed row's last line, want nil", h.current())
	}
}
