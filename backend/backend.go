package backend

import (
	"context"

	"github.com/b0bbywan/go-odio-api/backend/action"
	"github.com/b0bbywan/go-odio-api/backend/bluetooth"
	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/backend/input"
	"github.com/b0bbywan/go-odio-api/backend/login1"
	"github.com/b0bbywan/go-odio-api/backend/mpris"
	"github.com/b0bbywan/go-odio-api/backend/pulseaudio"
	"github.com/b0bbywan/go-odio-api/backend/systemd"
	"github.com/b0bbywan/go-odio-api/backend/upgrade"
	"github.com/b0bbywan/go-odio-api/backend/zeroconf"
	"github.com/b0bbywan/go-odio-api/config"
	"github.com/b0bbywan/go-odio-api/logger"
)

type Backend struct {
	Bluetooth *bluetooth.BluetoothBackend
	Input     *input.InputBackend
	Login1    *login1.Login1Backend
	MPRIS     *mpris.MPRISBackend
	Pulse     *pulseaudio.PulseAudioBackend
	Systemd   *systemd.SystemdBackend
	Upgrade   *upgrade.UpgradeBackend
	Zeroconf  *zeroconf.ZeroConfBackend

	broadcaster *Broadcaster

	// Shared by the D-Bus backends, closed after them.
	buses dbusx.Buses
}

func New(
	ctx context.Context,
	btcfg *config.BluetoothConfig,
	inputcfg *config.InputConfig,
	login1cfg *config.Login1Config,
	mpriscfg *config.MPRISConfig,
	pulscfg *config.PulseAudioConfig,
	syscfg *config.SystemdConfig,
	upgcfg *config.UpgradeConfig,
	zerocfg *config.ZeroConfig,
) (*Backend, error) {
	var b Backend
	var err error

	if b.Bluetooth, err = bluetooth.New(ctx, btcfg, &b.buses); err != nil {
		return nil, err
	}

	if b.Login1, err = login1.New(ctx, login1cfg, &b.buses); err != nil {
		return nil, err
	}

	if b.MPRIS, err = mpris.New(ctx, mpriscfg, &b.buses); err != nil {
		return nil, err
	}

	if b.Pulse, err = pulseaudio.New(ctx, pulscfg); err != nil {
		return nil, err
	}

	if b.Systemd, err = systemd.New(ctx, syscfg, &b.buses); err != nil {
		return nil, err
	}

	// Input's actions drive the player, audio, power, service and bluetooth
	// backends, so it must be created after them.
	actions := action.New(b.MPRIS, b.Pulse, b.Login1, b.Systemd, b.Bluetooth)
	if b.Input, err = input.New(ctx, inputcfg, actions); err != nil {
		return nil, err
	}

	// Upgrade delegates unit triggers to the systemd backend, so it must be
	// created after it.
	if b.Upgrade, err = upgrade.New(ctx, upgcfg, b.Systemd); err != nil {
		return nil, err
	}

	if b.Zeroconf, err = zeroconf.New(ctx, zerocfg); err != nil {
		return nil, err
	}

	b.broadcaster = newBroadcasterFromBackend(ctx, &b)

	// Upgrade consumes the bus to track its run unit's lifecycle (a service.updated
	// event); wired here, once the broadcaster exists.
	if b.Upgrade != nil {
		b.Upgrade.UseEventStream(b.broadcaster)
	}

	return &b, nil
}

// Broadcaster returns the backend's event broadcaster. SSE clients subscribe
// to it to receive live state changes.
func (b *Backend) Broadcaster() *Broadcaster {
	return b.broadcaster
}

func (b *Backend) Start() error {
	if b.Bluetooth != nil {
		if err := b.Bluetooth.Start(); err != nil {
			return err
		}
	}

	if b.Login1 != nil {
		if err := b.Login1.Start(); err != nil {
			return err
		}
	}

	if b.MPRIS != nil {
		if err := b.MPRIS.Start(); err != nil {
			return err
		}
	}

	if b.Pulse != nil {
		if err := b.Pulse.Start(); err != nil {
			return err
		}
	}

	if b.Systemd != nil {
		if err := b.Systemd.Start(); err != nil {
			return err
		}
	}

	// A key can reach the other backends as soon as Input reads devices, so it
	// starts once they are all up.
	if b.Input != nil {
		if err := b.Input.Start(); err != nil {
			return err
		}
	}

	if b.Upgrade != nil {
		if err := b.Upgrade.Start(); err != nil {
			return err
		}
	}

	if b.Zeroconf != nil {
		if err := b.Zeroconf.Start(); err != nil {
			return err
		}
	}

	return nil
}

func (b *Backend) Close() {
	if b.Bluetooth != nil {
		b.Bluetooth.Close()
	}
	if b.Input != nil {
		b.Input.Close()
	}
	if b.Login1 != nil {
		b.Login1.Close()
	}
	if b.MPRIS != nil {
		b.MPRIS.Close()
	}
	if b.Pulse != nil {
		b.Pulse.Close()
	}
	if b.Systemd != nil {
		b.Systemd.Close()
	}
	if b.Upgrade != nil {
		b.Upgrade.Close()
	}
	if b.Zeroconf != nil {
		b.Zeroconf.Close()
	}
	if err := b.buses.Close(); err != nil {
		logger.Warn("[backend] failed to close D-Bus connections: %v", err)
	}
}
