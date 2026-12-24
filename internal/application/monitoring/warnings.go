package monitoring

// Diagnostic is a fact about a monitoring or configuration problem, independent of
// terminal layout or language: application selects it, presentation words it. Each kind
// carries only the facts its wording needs.
//
//sumtype:decl
type Diagnostic interface{ diagnostic() }

// BuildFailures is how many targets could not be built. Each is a Rejected line of the
// table, which says why.
type BuildFailures struct{ Count int }

func (BuildFailures) diagnostic() {}
