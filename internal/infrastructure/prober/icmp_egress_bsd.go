//go:build dragonfly || freebsd || netbsd || openbsd

package prober

import "errors"

// bindIPv4Egress has no socket option to use here, so unsendableOn refuses the rows that
// would need one; it never sends by the routes instead.
func bindIPv4Egress(_, _ int) error {
	return errors.New("an IPv4 echo cannot be bound to an interface on this OS")
}
