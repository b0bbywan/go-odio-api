package login1

func (l *Login1Backend) callMethod(busName, method string, args ...interface{}) error {
	return l.bus.Object(busName, LOGIN1_PATH).Call(method, args...)
}

// callString calls a login1 Manager method replying with a string.
func (l *Login1Backend) callString(method string) (string, error) {
	var result string
	if err := l.bus.Object(LOGIN1_PREFIX, LOGIN1_PATH).Store(&result, method); err != nil {
		return "", err
	}
	return result, nil
}
