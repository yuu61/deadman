//go:build dragonfly || freebsd || netbsd || openbsd

package prober

// bindIPv4Egress has nothing to bind: on these an IPv4 echo, like an IPv6 one, names its
// interface in the control message alone. unsendableOn refuses the rows of an OS that does
// not read it.
func bindIPv4Egress(_, _ int) error { return nil }
