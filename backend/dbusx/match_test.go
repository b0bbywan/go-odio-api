package dbusx

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestMatchMatches(t *testing.T) {
	const (
		props = "org.freedesktop.DBus.Properties"
		mpris = "org.mpris.MediaPlayer2"
	)
	changed := func(path dbus.ObjectPath, body ...any) *dbus.Signal {
		return &dbus.Signal{Path: path, Name: props + ".PropertiesChanged", Body: body}
	}

	tests := []struct {
		name  string
		match Match
		iface string
		memb  string
		sig   *dbus.Signal
		want  bool
	}{
		{"empty match takes everything", Match{}, props, "PropertiesChanged", changed("/a"), true},
		{"interface", Match{Interface: props}, props, "PropertiesChanged", changed("/a"), true},
		{"other interface", Match{Interface: props}, "org.bluez.Device1", "PropertiesChanged", changed("/a"), false},
		{"member", Match{Member: "PropertiesChanged"}, props, "PropertiesChanged", changed("/a"), true},
		{"other member", Match{Member: "InterfacesAdded"}, props, "PropertiesChanged", changed("/a"), false},
		{"path", Match{Path: "/org/mpris/MediaPlayer2"}, props, "PropertiesChanged", changed("/org/mpris/MediaPlayer2"), true},
		{"path is exact", Match{Path: "/org/mpris"}, props, "PropertiesChanged", changed("/org/mpris/MediaPlayer2"), false},
		{"path namespace root", Match{PathNamespace: "/org/bluez"}, props, "PropertiesChanged", changed("/org/bluez"), true},
		{"path namespace child", Match{PathNamespace: "/org/bluez"}, props, "PropertiesChanged", changed("/org/bluez/hci0/dev_AA"), true},
		{"path namespace sibling", Match{PathNamespace: "/org/bluez"}, props, "PropertiesChanged", changed("/org/bluezfoo"), false},
		{"path namespace slash", Match{PathNamespace: "/"}, props, "PropertiesChanged", changed("/anything"), true},
		{"arg0", Match{Arg0: "org.bluez.Device1"}, props, "PropertiesChanged", changed("/a", "org.bluez.Device1"), true},
		{"arg0 is exact", Match{Arg0: "org.bluez"}, props, "PropertiesChanged", changed("/a", "org.bluez.Device1"), false},
		{"arg0 namespace root", Match{Arg0Namespace: mpris}, props, "PropertiesChanged", changed("/a", mpris), true},
		{"arg0 namespace child", Match{Arg0Namespace: mpris}, props, "PropertiesChanged", changed("/a", mpris+".Player"), true},
		{"arg0 namespace sibling", Match{Arg0Namespace: mpris}, props, "PropertiesChanged", changed("/a", mpris+"Foo"), false},
		{"arg0 missing", Match{Arg0Namespace: mpris}, props, "PropertiesChanged", changed("/a"), false},
		{"arg0 not a string", Match{Arg0Namespace: mpris}, props, "PropertiesChanged", changed("/a", []dbus.ObjectPath{"/x"}), false},
		{
			"sender is left to the bus",
			Match{Sender: "org.freedesktop.systemd1", PathNamespace: "/org/freedesktop/systemd1"},
			props, "PropertiesChanged",
			&dbus.Signal{Sender: ":1.7", Path: "/org/freedesktop/systemd1/unit/foo"},
			true,
		},
		{
			"all fields must hold",
			Match{Interface: props, Member: "PropertiesChanged", Arg0: "org.bluez.Adapter1"},
			props, "PropertiesChanged", changed("/a", "org.bluez.Device1"),
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.match.matches(tt.iface, tt.memb, tt.sig); got != tt.want {
				t.Errorf("matches = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMatchOptions(t *testing.T) {
	m := Match{
		Sender:        "org.bluez",
		Interface:     "org.freedesktop.DBus.Properties",
		Member:        "PropertiesChanged",
		Path:          "/org/bluez/hci0",
		PathNamespace: "/org/bluez",
		Arg0:          "org.bluez.Adapter1",
		Arg0Namespace: "org.bluez",
	}
	want := []dbus.MatchOption{
		dbus.WithMatchSender("org.bluez"),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
		dbus.WithMatchMember("PropertiesChanged"),
		dbus.WithMatchObjectPath("/org/bluez/hci0"),
		dbus.WithMatchPathNamespace("/org/bluez"),
		dbus.WithMatchArg(0, "org.bluez.Adapter1"),
		dbus.WithMatchArg0Namespace("org.bluez"),
	}

	got := m.options()
	if len(got) != len(want) {
		t.Fatalf("options = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("options[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	if opts := (Match{}).options(); len(opts) != 0 {
		t.Errorf("empty match options = %v, want none", opts)
	}
}
