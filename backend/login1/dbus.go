package login1

import "github.com/godbus/dbus/v5"

func (l *Login1Backend) callMethod(busName, method string, args ...interface{}) error {
	return l.bus.Object(busName, LOGIN1_PATH).Call(method, args...).Err
}

// callDBusMethod calls a D-Bus method and returns the call for further processing
func (l *Login1Backend) callDBusMethod(method string, args ...interface{}) (*dbus.Call, error) {
	call := l.bus.Object(LOGIN1_PREFIX, LOGIN1_PATH).Call(method, args...)
	if call.Err != nil {
		return nil, call.Err
	}
	return call, nil
}

// extractString extracts a string from a dbus.Call result
func extractString(call *dbus.Call) (string, error) {
	var result string
	if err := call.Store(&result); err != nil {
		return "", err
	}
	return result, nil
}
