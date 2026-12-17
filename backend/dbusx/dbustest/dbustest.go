// Package dbustest runs a package's tests on a private D-Bus session bus.
package dbustest

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Unreachable address: without a private bus, bus tests skip instead of hitting the user's.
const noBus = "unix:path=/nonexistent/odio-dbustest"

const config = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:tmpdir=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`

// Main runs m on a private dbus-daemon, so test peers never reach a live odio-api.
func Main(m *testing.M) {
	stop, err := start()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dbustest: %v, bus tests will skip\n", err)
		_ = os.Setenv("DBUS_SESSION_BUS_ADDRESS", noBus)
		os.Exit(m.Run())
	}
	code := m.Run()
	stop()
	os.Exit(code)
}

func start() (func(), error) {
	dir, err := os.MkdirTemp("", "odio-dbustest-")
	if err != nil {
		return nil, err
	}
	cfg := filepath.Join(dir, "session.conf")
	if err := os.WriteFile(cfg, []byte(fmt.Sprintf(config, dir)), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}

	cmd := exec.Command("dbus-daemon", "--config-file="+cfg, "--nofork", "--print-address=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	stop := func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = os.RemoveAll(dir)
	}

	addr := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(out).ReadString('\n')
		addr <- strings.TrimSpace(line)
	}()
	select {
	case a := <-addr:
		if a == "" {
			stop()
			return nil, errors.New("dbus-daemon printed no address")
		}
		_ = os.Setenv("DBUS_SESSION_BUS_ADDRESS", a)
	case <-time.After(5 * time.Second):
		stop()
		return nil, errors.New("dbus-daemon did not start")
	}
	return stop, nil
}
