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

type Status struct {
	Kind       AudioServerKind     `json:"kind"`
	Clients    []AudioClient       `json:"clients"`
	Outputs    []AudioOutput       `json:"outputs"`
	Processing []ProcessingFeature `json:"processing,omitzero"`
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
