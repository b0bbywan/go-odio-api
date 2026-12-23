package pulseaudio

// NotFoundError indicates that a pulseaudio resource (sink, client, output) was not found.
type NotFoundError struct {
	Resource string
	Name     string
}

func (e *NotFoundError) Error() string {
	return e.Resource + " not found: " + e.Name
}

// NotReadyError indicates that the backend is not yet ready (cache not populated).
type NotReadyError struct {
	Message string
}

func (e *NotReadyError) Error() string {
	return e.Message
}

// DisabledError indicates that a feature is disabled in config.
type DisabledError struct {
	Feature string
}

func (e *DisabledError) Error() string {
	return e.Feature + " is disabled"
}

// ValidationError reports input the backend rejected: bad request material
// rather than a server fault.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string {
	return e.Message
}
