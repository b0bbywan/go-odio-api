package dbusx

import (
	"strings"

	"github.com/godbus/dbus/v5"
)

// Match selects signals, both as the rule registered on the bus and as the
// filter routing a received signal to its subscriber, so the two cannot drift.
// Empty fields match anything.
//
// Sender is only enforced by the bus: signals carry the sender's unique name,
// which can't be compared to a well-known one here. On a shared connection a
// Match therefore has to tell its signals apart by its other fields.
type Match struct {
	Sender        string
	Interface     string
	Member        string
	Path          dbus.ObjectPath
	PathNamespace dbus.ObjectPath
	Arg0          string
	Arg0Namespace string
}

func (m Match) options() []dbus.MatchOption {
	var opts []dbus.MatchOption
	if m.Sender != "" {
		opts = append(opts, dbus.WithMatchSender(m.Sender))
	}
	if m.Interface != "" {
		opts = append(opts, dbus.WithMatchInterface(m.Interface))
	}
	if m.Member != "" {
		opts = append(opts, dbus.WithMatchMember(m.Member))
	}
	if m.Path != "" {
		opts = append(opts, dbus.WithMatchObjectPath(m.Path))
	}
	if m.PathNamespace != "" {
		opts = append(opts, dbus.WithMatchPathNamespace(m.PathNamespace))
	}
	if m.Arg0 != "" {
		opts = append(opts, dbus.WithMatchArg(0, m.Arg0))
	}
	if m.Arg0Namespace != "" {
		opts = append(opts, dbus.WithMatchArg0Namespace(m.Arg0Namespace))
	}
	return opts
}

func (m Match) matches(iface, member string, sig *dbus.Signal) bool {
	if m.Interface != "" && m.Interface != iface {
		return false
	}
	if m.Member != "" && m.Member != member {
		return false
	}
	if m.Path != "" && m.Path != sig.Path {
		return false
	}
	if m.PathNamespace != "" && !inNamespace(string(sig.Path), string(m.PathNamespace), "/") {
		return false
	}
	if m.Arg0 == "" && m.Arg0Namespace == "" {
		return true
	}
	arg0, ok := Arg[string](sig, 0)
	if !ok {
		return false
	}
	if m.Arg0 != "" && m.Arg0 != arg0 {
		return false
	}
	return m.Arg0Namespace == "" || inNamespace(arg0, m.Arg0Namespace, ".")
}

// inNamespace reports whether s is ns or one of its children, sep being the
// element separator: "a.b" holds "a.b" and "a.b.c" but not "a.bc".
func inNamespace(s, ns, sep string) bool {
	if s == ns || ns == sep {
		return true
	}
	return strings.HasPrefix(s, ns+sep)
}
