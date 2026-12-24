package config

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"

	"github.com/b0bbywan/go-odio-api/logger"
)

// parseLogLevel converts a string to a logger.Level
func parseLogLevel(levelStr string) logger.Level {
	switch strings.ToUpper(levelStr) {
	case "DEBUG":
		return logger.DEBUG
	case "INFO":
		return logger.INFO
	case "WARN":
		return logger.WARN
	case "ERROR":
		return logger.ERROR
	case "FATAL":
		return logger.FATAL
	default:
		return logger.WARN // default
	}
}

func getDuration(key string, fallback time.Duration) time.Duration {
	if d := viper.GetDuration(key); d >= 0 {
		return d
	}
	return fallback
}

// parseSystemdServices accepts viper's raw value for a service list and
// supports two YAML shapes interchangeably within the same list:
//   - bare string  →  SystemdService{Name: s}
//   - object       →  SystemdService{Name: name, URL: url, Open: open, Proxy: proxy}
//
// A mapstructure DecodeHook routes both shapes to SystemdService in one pass;
// the post-decode loop enforces what the hook can't: a non-empty Name, and a
// known Open mode, and only where there is a URL to open.
func parseSystemdServices(raw any) ([]SystemdService, error) {
	if raw == nil {
		return nil, nil
	}

	var services []SystemdService
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result:     &services,
		DecodeHook: stringToSystemdServiceHook,
	})
	if err != nil {
		return nil, err
	}
	if err := decoder.Decode(raw); err != nil {
		return nil, err
	}
	for i, s := range services {
		if s.Name == "" {
			return nil, fmt.Errorf("entry %d: missing or empty 'name' field", i)
		}
		if s.URL == "" {
			if s.Open != "" {
				logger.Warn("[config] %s: 'open' without 'url', ignored", s.Name)
				services[i].Open = ""
			}
			continue
		}
		switch s.Open {
		case OpenPanel, OpenSelf:
		case "", OpenTab:
			services[i].Open = OpenTab
		default:
			logger.Warn("[config] %s: unknown 'open' %q, opening in a new tab", s.Name, s.Open)
			services[i].Open = OpenTab
		}
	}
	return services, nil
}

func systemdServices(scope string) ([]SystemdService, error) {
	services, err := parseSystemdServices(viper.Get("systemd." + scope))
	if err != nil {
		return nil, fmt.Errorf("invalid systemd.%s: %w", scope, err)
	}
	custom, err := parseSystemdServices(viper.Get("systemd.customServices." + scope))
	if err != nil {
		return nil, fmt.Errorf("invalid systemd.customServices.%s: %w", scope, err)
	}
	return withCustomServices(services, custom), nil
}

// withCustomServices replaces the services custom redefines and appends the others.
func withCustomServices(services, custom []SystemdService) []SystemdService {
	for _, c := range custom {
		i := slices.IndexFunc(services, func(s SystemdService) bool { return s.Name == c.Name })
		if i < 0 {
			services = append(services, c)
		} else {
			services[i] = c
		}
	}
	return services
}

// The leading character keeps out "." and "..", which the mux would clean.
var appURL = regexp.MustCompile(`^/apps/[A-Za-z0-9_-][A-Za-z0-9._-]*/$`)

// isProxyTarget accepts loopback only: odio-api must not relay to other hosts.
func isProxyTarget(target string) bool {
	if filepath.IsAbs(target) {
		return true
	}
	hostport, ok := strings.CutPrefix(target, "http://")
	if !ok {
		return false
	}
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return false
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return false
	}
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

// dropInvalidProxies clears the proxies that can't be served at their URL.
// It takes every list at once: a URL is served by a single service.
func dropInvalidProxies(lists ...[]SystemdService) {
	owners := make(map[string]string)
	for _, services := range lists {
		for i, s := range services {
			if s.Proxy == "" {
				continue
			}
			if !isProxyTarget(s.Proxy) {
				logger.Warn("[config] %s: 'proxy' must be a Unix socket path or like http://localhost:8080, not %q, ignored", s.Name, s.Proxy)
				services[i].Proxy = ""
				continue
			}
			if !appURL.MatchString(s.URL) {
				logger.Warn("[config] %s: 'proxy' needs a 'url' like /apps/<name>/, not %q, ignored", s.Name, s.URL)
				services[i].Proxy = ""
				continue
			}
			if owner, taken := owners[s.URL]; taken {
				logger.Warn("[config] %s: %s already serves %s, 'proxy' ignored", s.Name, owner, s.URL)
				services[i].Proxy = ""
				continue
			}
			owners[s.URL] = s.Name
		}
	}
}

var systemdServiceType = reflect.TypeOf(SystemdService{})

// stringToSystemdServiceHook lets a YAML scalar stand in for a {name, url}
// object inside a []SystemdService. mapstructure handles the map → struct case
// natively; this hook only patches the string → struct edge.
func stringToSystemdServiceHook(from, to reflect.Type, data any) (any, error) {
	if to != systemdServiceType || from.Kind() != reflect.String {
		return data, nil
	}
	return SystemdService{Name: data.(string)}, nil
}

const (
	defaultVolumeStep = 0.05
	// The audio backend reports volumes rounded to two decimals, so a smaller
	// step would never move it.
	minVolumeStep = 0.01
)

func pulseVolumeStep() float32 {
	step := viper.GetFloat64("pulseaudio.volumestep")
	if step < minVolumeStep || step > 1 {
		logger.Warn("[config] pulseaudio.volumeStep %v out of range [%v, 1], using %v",
			step, minVolumeStep, defaultVolumeStep)
		return defaultVolumeStep
	}
	return float32(step)
}

func parseInputBindings(raw any) ([]InputBinding, error) {
	if raw == nil {
		return nil, nil
	}

	var bindings []InputBinding
	if err := mapstructure.Decode(raw, &bindings); err != nil {
		return nil, err
	}
	for i, b := range bindings {
		if b.Key == "" {
			return nil, fmt.Errorf("entry %d: missing or empty 'key' field", i)
		}
		if b.Action == "" {
			return nil, fmt.Errorf("entry %d: missing or empty 'action' field", i)
		}
	}
	return bindings, nil
}

func validateACL(acl []string) error {
	for _, entry := range acl {
		if net.ParseIP(entry) == nil {
			if _, _, err := net.ParseCIDR(entry); err != nil {
				return fmt.Errorf("%q is neither an IP nor a CIDR", entry)
			}
		}
	}
	return nil
}

// resolveIfaceToIP returns the IPv4 address of a single named interface.
func resolveIfaceToIP(bind string) (string, error) {
	iface, err := net.InterfaceByName(bind)
	if err != nil {
		return "", fmt.Errorf("interface %q not found", bind)
	}

	addrs, err := iface.Addrs()
	if err != nil {
		return "", err
	}

	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok {
			if ip4 := ipnet.IP.To4(); ip4 != nil {
				return ip4.String(), nil
			}
		}
	}

	return "", fmt.Errorf("no IPv4 on interface %s", bind)
}

// resolveBindsToListens converts a list of bind names to host:port listen addresses.
// "all" expands to 0.0.0.0. No implicit addresses are added.
func resolveBindsToListens(binds []string, port string) ([]string, error) {
	for _, b := range binds {
		if b == "all" {
			return []string{net.JoinHostPort("0.0.0.0", port)}, nil
		}
	}

	seen := map[string]bool{}
	var addrs []string

	for _, bind := range binds {
		ip, err := resolveIfaceToIP(bind)
		if err != nil {
			return nil, err
		}
		addr := net.JoinHostPort(ip, port)
		if !seen[addr] {
			seen[addr] = true
			addrs = append(addrs, addr)
		}
	}

	return addrs, nil
}

// hasLoopback returns true if listens contains 127.0.0.1:port or 0.0.0.0:port.
func hasLoopback(listens []string, port string) bool {
	loopback := net.JoinHostPort("127.0.0.1", port)
	wildcard := net.JoinHostPort("0.0.0.0", port)
	for _, l := range listens {
		if l == loopback || l == wildcard {
			return true
		}
	}
	return false
}

// getZeroconfInterfaces returns the network interfaces on which mDNS should be announced.
func getZeroconfInterfaces(binds []string) []net.Interface {
	for _, b := range binds {
		if b == "all" {
			return getAllActiveNonLoopback()
		}
	}

	var result []net.Interface
	for _, bind := range binds {
		if bind == "lo" {
			continue
		}
		iface, err := net.InterfaceByName(bind)
		if err != nil {
			logger.Warn("[config] interface %q not found: %v", bind, err)
			continue
		}
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		result = append(result, *iface)
	}
	return result
}

// getAllActiveNonLoopback returns every UP interface except loopback
func getAllActiveNonLoopback() []net.Interface {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}

	var result []net.Interface
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp != 0 && iface.Flags&net.FlagLoopback == 0 {
			result = append(result, iface)
		}
	}
	return result
}

func systemdHasUTMP() bool {
	_, err := os.Stat("/run/utmp")
	return err == nil
}

// isUnixSocket reports whether path names an existing Unix socket.
func isUnixSocket(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode()&os.ModeSocket != 0
}
