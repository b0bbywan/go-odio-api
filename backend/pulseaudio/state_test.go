package pulseaudio

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func statePath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "odio-api", "multi-output.json")
}

func TestMultiState_MissingFileIsEmpty(t *testing.T) {
	if got := openMultiState(statePath(t)); got != nil {
		t.Errorf("openMultiState = %+v, want nil", got)
	}
	if got := openMultiState(""); got != nil {
		t.Errorf("openMultiState(\"\") = %+v, want nil", got)
	}
}

func TestMultiState_CorruptFileIsEmpty(t *testing.T) {
	path := statePath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := openMultiState(path); got != nil {
		t.Errorf("openMultiState = %+v, want nil", got)
	}
}

// A file the validator rejects (a duplicate) is not applied either: a corrupt
// membership must not break the group's loading at all.
func TestMultiState_InvalidFileIsEmpty(t *testing.T) {
	path := statePath(t)
	saveMultiState(path, nil)
	data := `[{"sink":"a","delay_ms":10},{"sink":"a","delay_ms":20}]`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := openMultiState(path); got != nil {
		t.Errorf("openMultiState = %+v, want nil", got)
	}
}

func TestMultiState_RoundTrip(t *testing.T) {
	path := statePath(t)
	want := multiMembers()

	saveMultiState(path, want)

	if got := openMultiState(path); !reflect.DeepEqual(got, want) {
		t.Errorf("openMultiState = %+v, want %+v", got, want)
	}
}

// The membership the user checked in survives a restart: only the state file
// carries over, exactly as after a reboot wiped the runtime dir.
func TestMultiOutput_MembershipSurvivesRestart(t *testing.T) {
	srv := newFakeServer(hwSink)
	cfg := processingCfg()
	cfg.Mono.Enabled = false
	cfg.NetworkSink.Enabled = false
	cfg.LedgerFile = ledgerPath(t)
	cfg.MultiStateFile = statePath(t)
	p := newProcessing(cfg, srv)

	if _, err := p.setMultiOutput(multiMembers(), ServerPulse, srv.def, hostAddrs(t, "192.168.1.42/24")); err != nil {
		t.Fatalf("setMultiOutput error: %v", err)
	}

	// restart: fresh ledger, state file the only survivor
	reopened := newProcessing(cfg, srv)
	if got := reopened.multiMembers(); !reflect.DeepEqual(got, multiMembers()) {
		t.Errorf("members after restart = %+v, want %+v", got, multiMembers())
	}
}
