package pulseaudio

import (
	"context"
	"net"
	"sync"
	"sync/atomic"

	"github.com/jfreymuth/pulse/proto"

	"github.com/b0bbywan/go-odio-api/cache"
	"github.com/b0bbywan/go-odio-api/events"
)

type AudioServerKind string

const (
	ServerPulse    AudioServerKind = "pulseaudio"
	ServerPipeWire AudioServerKind = "pipewire"
)

type PulseAudioBackend struct {
	ctx context.Context
	mu  sync.Mutex

	address     string
	serveCookie bool
	volumeStep  float32
	client      *proto.Client
	conn        net.Conn
	connected   atomic.Bool
	server      *proto.GetServerInfoReply
	kind        AudioServerKind

	cache       cache.Value[[]AudioClient]
	outputCache cache.Value[[]AudioOutput]
	listener    *Listener
	events      chan events.Event
	processing  *processing // nil when disabled
}

type ServerInfo struct {
	Kind        AudioServerKind `json:"kind"`
	DefaultSink string          `json:"default_sink"`
	Volume      float32         `json:"volume"`
	Muted       bool            `json:"muted"`
}

type AudioOutput struct {
	Index       uint32            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Nick        string            `json:"nick,omitempty"`
	Muted       bool              `json:"muted"`
	Volume      float32           `json:"volume"`
	State       string            `json:"state"`
	Default     bool              `json:"default"`
	Driver      string            `json:"driver,omitempty"`
	ActivePort  string            `json:"active_port,omitempty"`
	IsNetwork   bool              `json:"is_network,omitempty"`
	Props       map[string]string `json:"props"`
}

type AudioClient struct {
	ID      uint32            `json:"id"`
	Name    string            `json:"name"` // media.name
	App     string            `json:"app"`  // application.name
	Muted   bool              `json:"muted"`
	Volume  float32           `json:"volume"`
	Corked  bool              `json:"corked"`
	Backend AudioServerKind   `json:"backend"` // pulse | pipewire
	Binary  string            `json:"binary,omitempty"`
	User    string            `json:"user,omitempty"`
	Host    string            `json:"host,omitempty"`
	Props   map[string]string `json:"props,omitempty"`
}

// MultiOutputMember is one output of the Multi Output group: the sink to
// reach, how long the signal is held back for it (the delay compensates the
// output's own latency, so the fastest output needs the most), and the label
// captured when it joined — kept so an output that is away keeps showing its
// name instead of a bare sink id.
type MultiOutputMember struct {
	Sink        string `json:"sink"`
	DelayMs     int    `json:"delay_ms"`
	Description string `json:"description,omitempty"`
}

// MultiOutputInfo is the group as the API serves it: the virtual sink the
// sources play to, and the outputs checked into it. Membership is remembered
// across restarts; an output that disconnects stays a member until unchecked.
type MultiOutputInfo struct {
	Sink    string              `json:"sink"`
	Outputs []MultiOutputMember `json:"outputs"`
}
