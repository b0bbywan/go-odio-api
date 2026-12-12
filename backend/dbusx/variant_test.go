package dbusx

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestArg(t *testing.T) {
	sig := &dbus.Signal{Body: []any{"iface", uint32(3)}}

	if got, ok := Arg[string](sig, 0); !ok || got != "iface" {
		t.Errorf("Arg[string](0) = %q, %v", got, ok)
	}
	if _, ok := Arg[string](sig, 1); ok {
		t.Error("Arg[string](1) accepted a uint32")
	}
	if _, ok := Arg[string](sig, 2); ok {
		t.Error("Arg[string](2) accepted a missing argument")
	}
}

func TestExtract(t *testing.T) {
	v := dbus.MakeVariant(true)

	if got, ok := Extract[bool](v); !ok || !got {
		t.Errorf("Extract[bool] = %v, %v", got, ok)
	}
	if _, ok := Extract[string](v); ok {
		t.Error("Extract[string] accepted a bool")
	}
}

func TestProp(t *testing.T) {
	props := map[string]dbus.Variant{"Name": dbus.MakeVariant("speaker")}

	if got, ok := Prop[string](props, "Name"); !ok || got != "speaker" {
		t.Errorf("Prop[string](Name) = %q, %v", got, ok)
	}
	if _, ok := Prop[bool](props, "Name"); ok {
		t.Error("Prop[bool](Name) accepted a string")
	}
	if _, ok := Prop[string](props, "Missing"); ok {
		t.Error("Prop[string](Missing) accepted a missing key")
	}
}

func TestPropertiesChanged(t *testing.T) {
	changed := map[string]dbus.Variant{"Powered": dbus.MakeVariant(true)}

	iface, got, invalidated, ok := PropertiesChanged(&dbus.Signal{Body: []any{"org.bluez.Adapter1", changed, []string{"Name"}}})
	if !ok || iface != "org.bluez.Adapter1" || len(got) != 1 || len(invalidated) != 1 || invalidated[0] != "Name" {
		t.Errorf("full body = %q, %v, %v, %v", iface, got, invalidated, ok)
	}
	if v, _ := Prop[bool](got, "Powered"); !v {
		t.Errorf("changed[Powered] = %v, want true", got["Powered"])
	}

	if _, _, invalidated, ok := PropertiesChanged(&dbus.Signal{Body: []any{"iface", changed}}); !ok || invalidated != nil {
		t.Errorf("body without invalidated = %v, %v, want nil, true", invalidated, ok)
	}

	for name, body := range map[string][]any{
		"empty":           {},
		"iface only":      {"iface"},
		"iface not str":   {uint32(1), changed},
		"changed not map": {"iface", []string{"Powered"}},
	} {
		if _, _, _, ok := PropertiesChanged(&dbus.Signal{Body: body}); ok {
			t.Errorf("%s body accepted", name)
		}
	}
}
