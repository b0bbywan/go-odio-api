package systemd

import (
	"fmt"
	"strings"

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

func serviceFromProps(name string, scope UnitScope, props map[string]dbusx.Variant) Service {
	svc := Service{
		Name:  name,
		Scope: scope,
	}

	fileState, _ := dbusx.Prop[string](props, "UnitFileState")
	if fileState == "" {
		svc.Exists = false
		svc.Enabled = false
		return svc
	}

	svc.Exists = true
	svc.Enabled = fileState == "enabled"
	svc.ActiveState, _ = dbusx.Prop[string](props, "ActiveState")

	subState, _ := dbusx.Prop[string](props, "SubState")
	svc.Running = svc.ActiveState == "active" && subState == "running"

	if desc, ok := dbusx.Prop[string](props, "Description"); ok {
		svc.Description = desc
	}

	return svc
}

func ParseUnitScope(v string) (UnitScope, bool) {
	switch UnitScope(v) {
	case ScopeSystem, ScopeUser:
		return UnitScope(v), true
	default:
		return "", false
	}
}
