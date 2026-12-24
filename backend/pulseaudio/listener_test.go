package pulseaudio

import (
	"errors"
	"reflect"
	"testing"

	"github.com/jfreymuth/pulse/proto"

	"github.com/b0bbywan/go-odio-api/events"
)

func TestModuleEvent_NotifiesProcessingChanges(t *testing.T) {
	srv := newFakeServer(hwSink)
	pa := &PulseAudioBackend{events: make(chan events.Event, 2)}
	pa.processing = newTestProcessing(t, srv, false, true)
	reconcile(t, pa.processing, ServerPulse)
	srv.mods = nil // unloaded by someone else
	l := &Listener{backend: pa}
	ev := proto.SubscribeEvent{Event: proto.EventModule | proto.EventRemove, Index: 101}

	l.handle(ev)
	l.handle(ev)

	want := events.Event{
		Type: events.TypeAudioProcessing,
		Data: []ProcessingFeature{{Name: featureNetworkSink, State: stateDisabled}},
	}
	select {
	case got := <-pa.events:
		if !reflect.DeepEqual(got, want) {
			t.Errorf("event = %+v, want %+v", got, want)
		}
	default:
		t.Fatal("no event")
	}
	select {
	case e := <-pa.events:
		t.Errorf("unexpected second event %+v", e)
	default:
	}
}

// A sink appearing re-runs reconcile against the output cache, so a loopback
// to the returned output loads again without waiting for a module event.
func TestSinkEvent_ReconcilesProcessing(t *testing.T) {
	srv := newFakeServer(hwSink)
	srv.sinks = append(srv.sinks, analogSinkName)
	// the outputs are away: their optional loopbacks failed to load
	srv.failLoad = map[string]error{loopModule: errors.New("no such entity")}
	pa := &PulseAudioBackend{events: make(chan events.Event, 4), kind: ServerPulse}
	pa.outputCache.Store([]AudioOutput{{Name: analogSinkName}, {Name: hwSink, Default: true}})
	pa.processing = newMultiProcessing(t, srv)
	reconcile(t, pa.processing, ServerPulse)
	assertStatus(t, pa.processing, featureMultiOutput, active)
	srv.failLoad = nil
	srv.calls = nil
	l := &Listener{backend: pa}
	ev := proto.SubscribeEvent{Event: proto.EventSink | proto.EventNew, Index: 7}

	l.handle(ev)

	assertCalls(t, srv,
		"load "+loopModule+" "+multiLoopArgs("snapin", "1"),
		"load "+loopModule+" "+multiLoopArgs(analogSinkName, "150"),
		"load "+loopModule+" "+multiLoopArgs(btSinkName, "100"),
	)
	assertStatus(t, pa.processing, featureMultiOutput, active)
}

// The same event with nothing to do emits nothing.
func TestSinkEvent_NoChangeNoEvent(t *testing.T) {
	srv := newFakeServer(hwSink)
	pa := &PulseAudioBackend{events: make(chan events.Event, 1), kind: ServerPulse}
	pa.outputCache.Store([]AudioOutput{{Name: multiSink, Default: true}})
	pa.processing = newMultiProcessing(t, srv)
	reconcile(t, pa.processing, ServerPulse)
	srv.calls = nil
	l := &Listener{backend: pa}

	l.handle(proto.SubscribeEvent{Event: proto.EventSink | proto.EventNew, Index: 7})

	assertCalls(t, srv)
	select {
	case e := <-pa.events:
		t.Errorf("unexpected event %+v", e)
	default:
	}
}
