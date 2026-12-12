package dbusx

import (
	"testing"
	"time"
)

func TestBusesShareOneConnection(t *testing.T) {
	var buses Buses
	first, err := buses.Session()
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}
	second, err := buses.Session()
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	if first != second {
		t.Error("Session opened a second connection")
	}

	if err := buses.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := first.Client(time.Second).ListNames(); err == nil {
		t.Error("connection still usable after Close")
	}
}

func TestBusesCloseUnopened(t *testing.T) {
	var buses Buses
	if err := buses.Close(); err != nil {
		t.Errorf("Close on unopened buses: %v", err)
	}
}
