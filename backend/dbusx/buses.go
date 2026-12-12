package dbusx

import "errors"

func (b *Buses) System() (*Bus, error) {
	return b.get(&b.system, ConnectSystem)
}

func (b *Buses) Session() (*Bus, error) {
	return b.get(&b.session, ConnectSession)
}

func (b *Buses) get(bus **Bus, connect func() (*Bus, error)) (*Bus, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if *bus == nil {
		opened, err := connect()
		if err != nil {
			return nil, err
		}
		*bus = opened
	}
	return *bus, nil
}

func (b *Buses) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var errs []error
	for _, bus := range []**Bus{&b.system, &b.session} {
		if *bus != nil {
			errs = append(errs, (*bus).Close())
			*bus = nil
		}
	}
	return errors.Join(errs...)
}
