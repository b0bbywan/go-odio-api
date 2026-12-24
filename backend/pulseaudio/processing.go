package pulseaudio

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/b0bbywan/go-odio-api/config"
)

type featureName string

const (
	featureMono             featureName = "mono"
	featureNetworkSink      featureName = "network_sink"
	featureZeroconfDiscover featureName = "zeroconf_discover"
	featureMultiOutput      featureName = "multi_output"
)

// multiSink is the sink the group's sources play to; every output gets its
// own loopback from its monitor. multiStreamPrefix tags the group's own
// streams: their media.name is the prefix plus the sink they feed, which is
// how the client listing hides them and pinning finds their target.
const (
	multiSink         = "odio_multi"
	multiStreamPrefix = "Multi-out:"
)

// maxMultiDelayMs bounds a group delay: the slowest Bluetooth link is around
// 200 ms, and anything beyond is a misconfigured output rather than a delay.
const maxMultiDelayMs = 1000

var (
	errACLUnsupported = errors.New("auth-ip-acl is not supported by PipeWire, set acl: false")
	errNoLANSubnet    = errors.New("no private LAN subnet to allow")
)

// moduleSpec is one server module of a feature.
type moduleSpec struct {
	name     string
	args     map[string]string
	ignore   []string // loaded keys left out of the drift check
	optional bool     // a load failure only warns
	// A sink loaded on top of the default one, which it replaces.
	takesDefault bool
	// A sink playing into the default one, loaded with it as its master.
	intoDefault bool
}

// feature is a toggle and the modules it loads. err is set when the config
// cannot be applied on this server: odio then leaves its modules as they are.
// alwaysOn features are wanted regardless of any recorded toggle: they are
// infrastructure (the Multi Output group), reloaded when lost rather than
// reported as turned off.
type feature struct {
	name     featureName
	onBoot   bool
	alwaysOn bool
	modules  []moduleSpec
	err      error
}

// buildFeatures resolves the enabled features of the processing config
// against the server kind and the bind interface addresses, plus the always
// on Multi Output group with its members.
func buildFeatures(cfg *config.ProcessingConfig, kind AudioServerKind, addrs []net.Addr, multi []MultiOutputMember) []feature {
	if cfg == nil {
		return nil
	}
	var features []feature
	if cfg.Mono.Enabled {
		features = append(features, monoFeature(cfg.Mono))
	}
	if cfg.NetworkSink.Enabled {
		features = append(features, networkSinkFeature(cfg.NetworkSink, kind, addrs))
	}
	if cfg.ZeroconfDiscover.Enabled {
		features = append(features, zeroconfDiscoverFeature(cfg.ZeroconfDiscover))
	}
	return append(features, multiOutputFeature(multi))
}

func monoFeature(cfg *config.MonoConfig) feature {
	return feature{
		name:   featureMono,
		onBoot: cfg.OnBoot,
		modules: []moduleSpec{{
			name: "module-remap-sink",
			args: map[string]string{
				"sink_name":       "mono",
				"channels":        "1",
				"channel_map":     "mono",
				"sink_properties": "device.description=Mono",
			},
			ignore:       []string{"master"},
			takesDefault: true,
			intoDefault:  true,
		}},
	}
}

func networkSinkFeature(cfg *config.NetworkSinkConfig, kind AudioServerKind, addrs []net.Addr) feature {
	f := feature{name: featureNetworkSink, onBoot: cfg.OnBoot}

	tcp := moduleSpec{
		name: "module-native-protocol-tcp",
		args: map[string]string{"port": strconv.Itoa(cfg.Port)},
	}
	switch {
	case !cfg.ACL:
		tcp.args["auth-anonymous"] = "1"
	case kind == ServerPipeWire:
		f.err = errACLUnsupported
	default:
		acl := deriveACL(addrs, cfg.ExtraACL)
		if len(acl) == 1 {
			f.err = errNoLANSubnet
		}
		tcp.args["auth-ip-acl"] = strings.Join(acl, ";")
	}

	f.modules = []moduleSpec{
		tcp,
		{name: "module-zeroconf-publish", args: map[string]string{}, optional: true},
	}
	return f
}

func zeroconfDiscoverFeature(cfg *config.ZeroconfDiscoverConfig) feature {
	return feature{
		name:    featureZeroconfDiscover,
		onBoot:  cfg.OnBoot,
		modules: []moduleSpec{{name: "module-zeroconf-discover", args: map[string]string{}}},
	}
}

// multiOutputFeature plays the group's sources on every checked output at
// once: a null sink collects them, and each output gets its own loopback from
// its monitor, held back by its delay so the faster outputs wait for the
// slower ones. The loopbacks are optional: an output that is away, a
// Bluetooth sink that disconnected, is simply missing until it comes back.
// The group itself is always on; membership comes from runtime state.
func multiOutputFeature(members []MultiOutputMember) feature {
	f := feature{name: featureMultiOutput, alwaysOn: true}
	f.modules = []moduleSpec{{
		name: "module-null-sink",
		args: map[string]string{
			"sink_name": multiSink,
			// No space in the description: proplist cannot take one from
			// formatModuleArgs' quoting, which PulseAudio rejects with
			// "Invalid properties" (verified on PA 17.0). The UI shows the
			// display name "Multi Output" instead.
			"sink_properties": "device.description=Multi-output",
		},
		takesDefault: true,
	}}
	for _, out := range members {
		// PulseAudio rejects latency_msec=0 outright; 1 clamps to its
		// minimum (~a quantum), the closest to no added delay.
		delay := max(out.DelayMs, 1)
		f.modules = append(f.modules, moduleSpec{
			name: "module-loopback",
			args: map[string]string{
				"source":                multiSink + ".monitor",
				"sink":                  out.Sink,
				"latency_msec":          strconv.Itoa(delay),
				"sink_input_properties": loopbackProps(out.Sink),
			},
			optional: true,
		})
	}
	return f
}

// validateMultiOutput rejects a member list the server could not apply: an
// unnamed or duplicate sink, or a delay outside the range.
func validateMultiOutput(members []MultiOutputMember) error {
	seen := make(map[string]bool, len(members))
	for i, m := range members {
		if m.Sink == "" {
			return &ValidationError{Message: fmt.Sprintf("output %d: missing sink", i)}
		}
		if m.Sink == multiSink {
			return &ValidationError{Message: fmt.Sprintf("output %d: %s cannot play into itself", i, m.Sink)}
		}
		if seen[m.Sink] {
			return &ValidationError{Message: fmt.Sprintf("output %q listed twice", m.Sink)}
		}
		seen[m.Sink] = true
		if m.DelayMs < 0 || m.DelayMs > maxMultiDelayMs {
			return &ValidationError{Message: fmt.Sprintf("output %q: delay %d out of range [0, %d]", m.Sink, m.DelayMs, maxMultiDelayMs)}
		}
	}
	return nil
}

// loopbackProps labels a loopback's stream after its output, and gives it a
// restore id of its own: one id shared by the group's loopbacks would make
// every output follow the same stream-restore entry, volumes included.
func loopbackProps(sink string) string {
	return "media.name=" + multiStreamPrefix + sanitizeProperty(sink) +
		" media.role=music" +
		" module-stream-restore.id=sink-input-by-application-name:odio-multi-" + sanitizeProperty(sink)
}

// sanitizeProperty keeps a derived value inside one proplist entry: a
// proplist separates its entries by whitespace, quoted by backslashes.
func sanitizeProperty(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\v', '\f', '\r', '"', '\'', '\\':
			return '-'
		}
		return r
	}, s)
}
