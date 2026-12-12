package systemd

import (
	"context"
	"fmt"
	"strings"

	sysdbus "github.com/coreos/go-systemd/v22/dbus"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
)

// unitNameFromPath extracts the unit name from the D-Bus path
// Ex: /org/freedesktop/systemd1/unit/spotifyd_2eservice -> spotifyd.service
func unitNameFromPath(path dbusx.ObjectPath) string {
	s := string(path)
	if !strings.HasPrefix(s, SYSTEMD_UNIT_PATH_PREFIX) {
		return ""
	}
	encoded := s[len(SYSTEMD_UNIT_PATH_PREFIX):]
	// Decode escaped characters (ex: _2e -> .)
	return decodeUnitName(encoded)
}

// unitPath is the D-Bus object path of a unit, the inverse of unitNameFromPath:
// systemd escapes every byte but letters, and digits past the first, as _xx.
func unitPath(name string) dbusx.ObjectPath {
	var b strings.Builder
	b.WriteString(SYSTEMD_UNIT_PATH_PREFIX)
	if name == "" {
		b.WriteByte('_')
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9') {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "_%02x", c)
	}
	return dbusx.ObjectPath(b.String())
}

// decodeUnitName decodes the unit name escaped by systemd
func decodeUnitName(encoded string) string {
	var result strings.Builder
	for i := 0; i < len(encoded); i++ {
		if encoded[i] == '_' && i+2 < len(encoded) {
			// Escape sequence _XX (hex)
			hex := encoded[i+1 : i+3]
			var b byte
			if parseHexByte(hex, &b) {
				result.WriteByte(b)
				i += 2
				continue
			}
		}
		result.WriteByte(encoded[i])
	}
	return result.String()
}

func parseHexByte(s string, b *byte) bool {
	if len(s) != 2 {
		return false
	}
	val := 0
	for _, c := range s {
		val <<= 4
		switch {
		case c >= '0' && c <= '9':
			val |= int(c - '0')
		case c >= 'a' && c <= 'f':
			val |= int(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			val |= int(c - 'A' + 10)
		default:
			return false
		}
	}
	*b = byte(val)
	return true
}

// stateKey generates a unique key for the service/scope pair
func stateKey(name string, scope UnitScope) string {
	return string(scope) + "/" + name
}

func serviceFromProps(name string, scope UnitScope, props map[string]interface{}) Service {
	svc := Service{
		Name:  name,
		Scope: scope,
	}

	if props == nil || props["UnitFileState"] == nil || props["UnitFileState"] == "" {
		svc.Exists = false
		svc.Enabled = false
		return svc
	}

	svc.Exists = true
	svc.Enabled = props["UnitFileState"] == "enabled"
	svc.ActiveState, _ = props["ActiveState"].(string)

	subState, _ := props["SubState"].(string)
	svc.Running = svc.ActiveState == "active" && subState == "running"

	if desc, ok := props["Description"].(string); ok {
		svc.Description = desc
	}

	return svc
}

func startUnit(ctx context.Context, conn *sysdbus.Conn, name string) error {
	return doUnitJob(ctx, func(ch chan<- string) (int, error) {
		return conn.StartUnitContext(ctx, name, "replace", ch)
	})
}

// triggerUnit enqueues a start job without awaiting it (nil channel); callers
// observe completion through service.updated events.
func triggerUnit(ctx context.Context, conn *sysdbus.Conn, name string) error {
	_, err := conn.StartUnitContext(ctx, name, "replace", nil)
	return err
}

func stopUnit(ctx context.Context, conn *sysdbus.Conn, name string) error {
	return doUnitJob(ctx, func(ch chan<- string) (int, error) {
		return conn.StopUnitContext(ctx, name, "replace", ch)
	})
}

func restartUnit(ctx context.Context, conn *sysdbus.Conn, name string) error {
	return doUnitJob(ctx, func(ch chan<- string) (int, error) {
		return conn.RestartUnitContext(ctx, name, "replace", ch)
	})
}

func enableUnit(ctx context.Context, conn *sysdbus.Conn, name string) error {
	if _, _, err := conn.EnableUnitFilesContext(ctx, []string{name}, false, true); err != nil {
		return err
	}
	if err := conn.ReloadContext(ctx); err != nil {
		return err
	}
	return startUnit(ctx, conn, name)
}

func disableUnit(ctx context.Context, conn *sysdbus.Conn, name string) error {
	if err := stopUnit(ctx, conn, name); err != nil {
		return err
	}
	if _, err := conn.DisableUnitFilesContext(ctx, []string{name}, false); err != nil {
		return err
	}
	return conn.ReloadContext(ctx)
}

func doUnitJob(
	ctx context.Context,
	f func(chan<- string) (int, error),
) error {
	ch := make(chan string, 1)

	if _, err := f(ch); err != nil {
		return err
	}

	<-ch
	return nil
}

func ParseUnitScope(v string) (UnitScope, bool) {
	switch UnitScope(v) {
	case ScopeSystem, ScopeUser:
		return UnitScope(v), true
	default:
		return "", false
	}
}
