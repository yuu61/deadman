package logfile

import "maps"

// logHealth tracks whose log writes are failing now, so the writer reports a failure while
// it lasts rather than for the rest of the run. A monitored row is failing from a failed
// write until its next write succeeds; a row that is no longer monitored never writes again,
// so it is not failing.
type logHealth struct {
	rows    map[string]struct{} // the monitored rows, by ID.
	failing map[string]struct{} // those of them whose latest write failed.
	last    error               // the most recent failure, reported while any row is failing.
}

func newLogHealth() logHealth { return logHealth{failing: make(map[string]struct{})} }

// setRows makes ids the monitored rows, which forgets the failures of every other row.
func (h *logHealth) setRows(ids []string) {
	h.rows = make(map[string]struct{}, len(ids))
	for _, id := range ids {
		h.rows[id] = struct{}{}
	}

	maps.DeleteFunc(h.failing, func(id string, _ struct{}) bool { return !h.monitors(id) })
}

// record notes the outcome of writing row id's line. A line queued before a reload removed
// its row can still be written after it, and says nothing about the rows monitored now.
func (h *logHealth) record(id string, err error) {
	if !h.monitors(id) {
		return
	}

	if err == nil {
		delete(h.failing, id)

		return
	}

	h.failing[id] = struct{}{}
	h.last = err
}

func (h *logHealth) monitors(id string) bool {
	_, ok := h.rows[id]

	return ok
}

// current is the storage failure the writer is in: the most recent failure while any row's
// latest write failed, nil once every such row has written again or is gone.
func (h *logHealth) current() error {
	if len(h.failing) == 0 {
		return nil
	}

	return h.last
}
