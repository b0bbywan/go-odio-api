package dbusx

import "github.com/godbus/dbus/v5"

// Arg returns sig.Body[i] as T, false if absent or of another type.
func Arg[T any](sig *dbus.Signal, i int) (T, bool) {
	if i >= len(sig.Body) {
		var zero T
		return zero, false
	}
	v, ok := sig.Body[i].(T)
	return v, ok
}

// Extract returns the variant's value as T, false if it holds another type.
func Extract[T any](v dbus.Variant) (T, bool) {
	val, ok := v.Value().(T)
	return val, ok
}

// Prop returns props[key] as T, false if absent or of another type.
func Prop[T any](props map[string]dbus.Variant, key string) (T, bool) {
	v, ok := props[key]
	if !ok {
		var zero T
		return zero, false
	}
	return Extract[T](v)
}

// PropertiesChanged decodes the body of an org.freedesktop.DBus.Properties
// PropertiesChanged signal; invalidated is nil when the sender omits it.
func PropertiesChanged(sig *dbus.Signal) (iface string, changed map[string]dbus.Variant, invalidated []string, ok bool) {
	if iface, ok = Arg[string](sig, 0); !ok {
		return "", nil, nil, false
	}
	if changed, ok = Arg[map[string]dbus.Variant](sig, 1); !ok {
		return "", nil, nil, false
	}
	invalidated, _ = Arg[[]string](sig, 2)
	return iface, changed, invalidated, true
}
