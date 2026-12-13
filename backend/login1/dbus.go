package login1

import "github.com/b0bbywan/go-odio-api/backend/dbusx"

// manager addresses the login1 Manager object.
func (l *Login1Backend) manager() dbusx.Object {
	return l.bus.Object(LOGIN1_PREFIX, LOGIN1_PATH)
}

// callString calls a login1 Manager method replying with a string.
func (l *Login1Backend) callString(method string) (string, error) {
	var result string
	if err := l.manager().Store(&result, method); err != nil {
		return "", err
	}
	return result, nil
}
