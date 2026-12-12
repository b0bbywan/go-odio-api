package dbusx

import (
	"strings"

	"github.com/godbus/dbus/v5"
)

// The bus' standard signals: by member for a Match, by full name to compare
// with a received signal's Name.
const (
	DBUS_PROP_CHANGED       = "PropertiesChanged"
	DBUS_NAME_OWNER_CHANGED = "NameOwnerChanged"

	DBUS_PROP_CHANGED_SIGNAL       = DBUS_PROP_IFACE + "." + DBUS_PROP_CHANGED
	DBUS_NAME_OWNER_CHANGED_SIGNAL = DBUS_INTERFACE + "." + DBUS_NAME_OWNER_CHANGED
)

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
