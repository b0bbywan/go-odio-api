package mpris

import (
	"fmt"
	"reflect"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/logger"
)

// newPlayer creates a new Player with backend connection
func newPlayer(backend *MPRISBackend, busName string) *Player {
	return &Player{
		backend: backend,
		BusName: busName,
	}
}

// Capability getter methods (shortcuts for shorter access)

// CanPlay returns whether the player can play
func (p *Player) CanPlay() bool {
	return p.Capabilities.CanPlay
}

// CanPause returns whether the player can pause
func (p *Player) CanPause() bool {
	return p.Capabilities.CanPause
}

// CanGoNext returns whether the player can skip to the next track
func (p *Player) CanGoNext() bool {
	return p.Capabilities.CanGoNext
}

// CanGoPrevious returns whether the player can go back to the previous track
func (p *Player) CanGoPrevious() bool {
	return p.Capabilities.CanGoPrevious
}

// CanSeek returns whether the player can seek within the track
func (p *Player) CanSeek() bool {
	return p.Capabilities.CanSeek
}

// CanControl returns whether the player can be controlled
func (p *Player) CanControl() bool {
	return p.Capabilities.CanControl
}

// loadFromDBus loads all player properties from D-Bus.
// This private function performs the necessary D-Bus calls to fill all Player fields
// using GetAll (2 calls) instead of individual Get calls (~15 calls).
// Property mapping to struct fields is done via reflection using
// the `dbus` and `iface` tags.
func (p *Player) loadFromDBus() error {
	// Retrieve the unique name via GetNameOwner
	owner, err := p.backend.bus.NameOwner(p.BusName)
	if err != nil {
		return err
	}
	p.uniqueName = owner

	// Retrieve all properties from both interfaces in 2 calls instead of ~15
	propsMediaPlayer2, err := p.backend.object(p.BusName).GetAll(MPRIS_INTERFACE)
	if err != nil {
		return err
	}

	propsPlayer, err := p.backend.object(p.BusName).GetAll(MPRIS_PLAYER_IFACE)
	if err != nil {
		return err
	}

	// Combine both maps
	allProps := make(map[string]map[string]dbus.Variant)
	allProps[MPRIS_INTERFACE] = propsMediaPlayer2
	allProps[MPRIS_PLAYER_IFACE] = propsPlayer

	// Map properties to struct fields
	val := reflect.ValueOf(p).Elem()
	typ := val.Type()

	for i := 0; i < val.NumField(); i++ {
		field := val.Field(i)
		fieldType := typ.Field(i)

		// Retrieve tags
		dbusTag := fieldType.Tag.Get("dbus")
		ifaceTag := fieldType.Tag.Get("iface")

		// Ignore fields without dbus tag (backend, BusName, Capabilities)
		if dbusTag == "" {
			continue
		}

		// Retrieve property from cache
		props, ok := allProps[ifaceTag]
		if !ok {
			continue
		}

		variant, ok := props[dbusTag]
		if !ok {
			continue
		}

		// Handle according to field type
		switch field.Kind() {
		case reflect.String:
			if val, ok := dbusx.Extract[string](variant); ok {
				field.SetString(val)
			}

		case reflect.Bool:
			if val, ok := dbusx.Extract[bool](variant); ok {
				field.SetBool(val)
			}

		case reflect.Float64:
			if val, ok := dbusx.Extract[float64](variant); ok {
				field.SetFloat(val)
			}

		case reflect.Ptr:
			// Volume is *float64 so we can distinguish "muted to 0" from
			// "player does not expose the property" (nil → JSON-omitted).
			if field.Type().Elem().Kind() == reflect.Float64 {
				if val, ok := dbusx.Extract[float64](variant); ok {
					field.Set(reflect.ValueOf(&val))
				}
			}

		case reflect.Int64:
			if val, ok := dbusx.Extract[int64](variant); ok {
				field.SetInt(val)
			}

		case reflect.Slice:
			if field.Type().Elem().Kind() == reflect.String {
				if val, ok := dbusx.Extract[[]string](variant); ok {
					field.Set(reflect.ValueOf(val))
				}
			}

		case reflect.Map:
			// Special case for Metadata
			if dbusTag == "Metadata" {
				field.Set(reflect.ValueOf(extractMetadata(variant.Value())))
			}
		}
	}

	// Load capabilities from already retrieved properties
	p.Capabilities = p.loadCapabilitiesFromProps(propsPlayer)

	p.loadTracklist()

	p.PositionUpdatedAt = time.Now()

	return nil
}

// loadTracklist probes the optional TrackList interface. Never fails:
// any error just leaves the player marked as not supporting tracklists.
func (p *Player) loadTracklist() {
	props, err := p.backend.object(p.BusName).GetAll(MPRIS_TRACKLIST_IFACE)
	if err != nil {
		logger.Debug("[mpris] no tracklist for %s: %v", p.BusName, err)
		return
	}

	tracksVariant, ok := props["Tracks"]
	if !ok {
		return
	}
	p.TracklistSupported = true

	if v, ok := props["CanEditTracks"]; ok {
		if canEdit, ok := dbusx.Extract[bool](v); ok {
			p.CanEditTracks = canEdit
		}
	}

	ids, ok := tracksVariant.Value().([]dbus.ObjectPath)
	if !ok || len(ids) == 0 {
		return
	}

	metas, err := p.getTracksMetadata(ids)
	if err != nil {
		logger.Debug("[mpris] GetTracksMetadata failed for %s, falling back to IDs only: %v", p.BusName, err)
		p.Tracklist = tracksFromIDs(ids)
		return
	}
	p.Tracklist = tracksFromMetadata(ids, metas)
}

// tracksFromMetadata zips ordered track IDs with their metadata.
// TrackID always comes from ids so players omitting mpris:trackid still work.
func tracksFromMetadata(ids []dbus.ObjectPath, metas []map[string]dbus.Variant) []Track {
	tracks := make([]Track, len(ids))
	for i, id := range ids {
		tracks[i] = Track{TrackID: string(id)}
		if i < len(metas) {
			tracks[i].Metadata = extractMetadata(metas[i])
		}
	}
	return tracks
}

func tracksFromIDs(ids []dbus.ObjectPath) []Track {
	tracks := make([]Track, len(ids))
	for i, id := range ids {
		tracks[i] = Track{TrackID: string(id)}
	}
	return tracks
}

// trackFromSignalMetadata builds a Track from signal-provided metadata,
// where the ID can only come from mpris:trackid.
func trackFromSignalMetadata(meta map[string]dbus.Variant) Track {
	track := Track{Metadata: extractMetadata(meta)}
	if v, ok := meta["mpris:trackid"]; ok {
		if id, ok := v.Value().(dbus.ObjectPath); ok {
			track.TrackID = string(id)
		}
	}
	return track
}

// setFromProp sets the Capabilities field whose `dbus` tag matches name;
// no-op when no field matches or the variant does not hold a bool.
func (c *Capabilities) setFromProp(name string, variant dbus.Variant) {
	val, ok := dbusx.Extract[bool](variant)
	if !ok {
		return
	}
	v := reflect.ValueOf(c).Elem()
	typ := v.Type()
	for i := 0; i < v.NumField(); i++ {
		if typ.Field(i).Tag.Get("dbus") == name {
			v.Field(i).SetBool(val)
			return
		}
	}
}

// loadCapabilitiesFromProps loads capabilities from already retrieved
// properties, avoiding additional D-Bus calls.
func (p *Player) loadCapabilitiesFromProps(props map[string]dbus.Variant) Capabilities {
	var caps Capabilities
	for name, variant := range props {
		caps.setFromProp(name, variant)
	}
	return caps
}

// extractMetadata extracts relevant metadata
func extractMetadata(raw interface{}) map[string]string {
	metadata := make(map[string]string)

	m, ok := raw.(map[string]dbus.Variant)
	if !ok {
		return metadata
	}

	// Extract common metadata
	metadataKeys := []string{
		"xesam:title",
		"xesam:artist",
		"xesam:album",
		"xesam:albumArtist",
		"xesam:genre",
		"mpris:trackid",
		"mpris:artUrl",
		"mpris:length",
	}

	for _, key := range metadataKeys {
		if v, ok := m[key]; ok {
			metadata[key] = formatMetadataValue(v.Value())
		}
	}

	return metadata
}

// formatMetadataValue formats a metadata value as string
func formatMetadataValue(value interface{}) string {
	switch v := value.(type) {
	case []string:
		// Join string arrays with commas
		result := ""
		for i, s := range v {
			if i > 0 {
				result += ", "
			}
			result += s
		}
		return result
	case []interface{}:
		// Handle generic slices
		result := ""
		for i, item := range v {
			if i > 0 {
				result += ", "
			}
			result += fmt.Sprintf("%v", item)
		}
		return result
	default:
		return fmt.Sprintf("%v", v)
	}
}
