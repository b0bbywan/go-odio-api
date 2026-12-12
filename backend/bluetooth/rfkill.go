package bluetooth

import (
	"encoding/binary"
	"errors"
	"syscall"

	"github.com/b0bbywan/go-odio-api/logger"
)

// rfkill events, from linux/rfkill.h: idx u32, then type, op, soft and hard bytes.
const (
	rfkillDevice        = "/dev/rfkill"
	rfkillEventSize     = 8
	rfkillTypeBluetooth = 2
	rfkillOpChange      = 2
)

// unblockIfSoftBlocked unblocks any soft-blocked Bluetooth rfkill device.
func unblockIfSoftBlocked() {
	fd, err := syscall.Open(rfkillDevice, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		logger.Warn("[bluetooth] rfkill: failed to iterate devices: %v", err)
		return
	}
	defer closeRfkill(fd)

	// Opening the device queues one event per switch; EAGAIN ends the list.
	ev := make([]byte, rfkillEventSize)
	for {
		n, err := syscall.Read(fd, ev)
		if errors.Is(err, syscall.EAGAIN) {
			return
		}
		if err != nil || n < rfkillEventSize {
			logger.Warn("[bluetooth] rfkill: failed to iterate devices: %v", err)
			return
		}
		idx := binary.NativeEndian.Uint32(ev)
		if ev[4] != rfkillTypeBluetooth || ev[6] == 0 {
			continue
		}
		if err := rfkillUnblock(idx); err != nil {
			logger.Warn("[bluetooth] rfkill: failed to unblock device %d: %v", idx, err)
			continue
		}
		logger.Info("[bluetooth] rfkill: unblocked soft-blocked device %d", idx)
	}
}

// rfkillUnblock clears the soft block of device idx.
func rfkillUnblock(idx uint32) error {
	fd, err := syscall.Open(rfkillDevice, syscall.O_WRONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer closeRfkill(fd)

	ev := make([]byte, rfkillEventSize)
	binary.NativeEndian.PutUint32(ev, idx)
	ev[5] = rfkillOpChange // type 0 matches any, soft 0 unblocks
	_, err = syscall.Write(fd, ev)
	return err
}

func closeRfkill(fd int) {
	if err := syscall.Close(fd); err != nil {
		logger.Warn("[bluetooth] rfkill: close: %v", err)
	}
}
