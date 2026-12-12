package bluetooth

import (
	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/logger"
)

const defaultPinCode = "0000"
const defaultPassKey uint32 = 0

type bluezAgent struct {
	backend *BluetoothBackend
}

func (a *bluezAgent) Path() dbusx.ObjectPath {
	return dbusx.ObjectPath(AGENT_PATH)
}

func (a *bluezAgent) Interface() string {
	return AGENT_IFACE
}

func (a *bluezAgent) Release() *dbusx.Error {
	logger.Debug("[bluetooth] Agent.Release called")
	return nil
}

func (a *bluezAgent) RequestPinCode(device dbusx.ObjectPath) (string, *dbusx.Error) {
	logger.Debug("[bluetooth] Agent.RequestPinCode for %s", device)
	a.backend.trustDevice(device)
	return defaultPinCode, nil
}

func (a *bluezAgent) DisplayPinCode(device dbusx.ObjectPath, pincode string) *dbusx.Error {
	logger.Debug("[bluetooth] Agent.DisplayPinCode for %s: %s", device, pincode)
	return nil
}

func (a *bluezAgent) RequestPasskey(device dbusx.ObjectPath) (uint32, *dbusx.Error) {
	logger.Debug("[bluetooth] Agent.RequestPasskey for %s", device)
	a.backend.trustDevice(device)
	return defaultPassKey, nil
}

func (a *bluezAgent) DisplayPasskey(device dbusx.ObjectPath, passkey uint32, entered uint16) *dbusx.Error {
	logger.Debug("[bluetooth] Agent.DisplayPasskey for %s: %06d (entered: %d)", device, passkey, entered)
	return nil
}

func (a *bluezAgent) RequestConfirmation(device dbusx.ObjectPath, passkey uint32) *dbusx.Error {
	logger.Debug("[bluetooth] Agent.RequestConfirmation for %s (passkey: %06d) — auto-accepting", device, passkey)
	a.backend.trustDevice(device)
	return nil
}

func (a *bluezAgent) RequestAuthorization(device dbusx.ObjectPath) *dbusx.Error {
	logger.Debug("[bluetooth] Agent.RequestAuthorization for %s — auto-accepting", device)
	return nil
}

func (a *bluezAgent) AuthorizeService(device dbusx.ObjectPath, uuid string) *dbusx.Error {
	logger.Debug("[bluetooth] Agent.AuthorizeService for %s (uuid: %s) — auto-accepting", device, uuid)
	return nil
}

func (a *bluezAgent) Cancel() *dbusx.Error {
	logger.Debug("[bluetooth] Agent.Cancel called")
	return nil
}
