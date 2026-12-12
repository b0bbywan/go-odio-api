package dbusx

type TimeoutError struct{}

func (e *TimeoutError) Error() string {
	return "D-Bus call timeout"
}
