package mpris

import (
	"strings"

	"github.com/godbus/dbus/v5"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
)

// validateBusName validates that a busName is MPRIS-compliant
func validateBusName(busName string) error {
	if busName == "" {
		return &InvalidBusNameError{BusName: busName, Reason: "empty bus name"}
	}
	if !strings.HasPrefix(busName, MPRIS_PREFIX+".") {
		return &InvalidBusNameError{BusName: busName, Reason: "must start with org.mpris.MediaPlayer2."}
	}
	// Check that it doesn't contain dangerous characters
	if strings.Contains(busName, "..") || strings.Contains(busName, "/") || strings.ContainsAny(busName, "\x00\r\n") {
		return &InvalidBusNameError{BusName: busName, Reason: "contains illegal characters"}
	}
	return nil
}

func (m *MPRISBackend) object(busName string) dbusx.Object {
	return m.bus.Object(busName, MPRIS_PATH)
}

func (m *MPRISBackend) callMethod(busName, method string, args ...interface{}) error {
	return m.object(busName).Call(method, args...).Err
}

func (m *MPRISBackend) setProperty(busName, property string, value interface{}) error {
	return m.object(busName).Set(MPRIS_PLAYER_IFACE, property, value)
}

func (m *MPRISBackend) getProperty(busName, iface, prop string) (dbus.Variant, error) {
	return m.object(busName).Get(iface, prop)
}

func (p *Player) call(method string, args ...interface{}) *dbus.Call {
	return p.backend.object(p.BusName).Call(method, args...)
}

// getTracksMetadata retrieves metadata for the given track IDs in a single call.
// The spec guarantees results in the same order as the requested IDs.
func (p *Player) getTracksMetadata(ids []dbus.ObjectPath) ([]map[string]dbus.Variant, error) {
	var metas []map[string]dbus.Variant

	call := p.call(MPRIS_METHOD_GET_TRACKS_METADATA, ids)
	if call.Err != nil {
		return nil, call.Err
	}

	err := call.Store(&metas)
	return metas, err
}
