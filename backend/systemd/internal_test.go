package systemd

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/b0bbywan/go-odio-api/config"
)

func TestAddInternalUserUnits(t *testing.T) {
	backend := &SystemdBackend{
		config: &config.SystemdConfig{
			UserServices: []config.SystemdService{{Name: "existing.service"}},
		},
	}

	// Empty names are skipped; duplicates (against config and within the call)
	// are not re-added; an already-configured unit keeps its original flags.
	backend.AddInternalUserUnits("upgrade.service", "", "existing.service", "upgrade.service")

	got := backend.config.UserServices
	if len(got) != 2 {
		t.Fatalf("UserServices = %+v, want 2 entries", got)
	}
	byName := map[string]config.SystemdService{}
	for _, svc := range got {
		byName[svc.Name] = svc
	}
	if svc, ok := byName["upgrade.service"]; !ok || !svc.Internal {
		t.Errorf("upgrade.service = %+v, want present and internal", svc)
	}
	if svc := byName["existing.service"]; svc.Internal {
		t.Errorf("existing.service marked internal, want left untouched")
	}
}

// The backend has no manager: an action that got past the refusal would panic.
func TestServiceActionsRefuse(t *testing.T) {
	backend := &SystemdBackend{
		config: &config.SystemdConfig{
			SystemServices: []config.SystemdService{{Name: "sys.service", Internal: true}, {Name: "public-sys.service"}},
			UserServices:   []config.SystemdService{{Name: "user.service", Internal: true}},
		},
	}

	actions := []struct {
		name string
		act  func(string, UnitScope) error
	}{
		{"enable", backend.EnableService},
		{"disable", backend.DisableService},
		{"start", backend.StartService},
		{"stop", backend.StopService},
		{"restart", backend.RestartService},
	}
	cases := []struct {
		name  string
		unit  string
		scope UnitScope
		want  error
	}{
		{"internal user unit", "user.service", ScopeUser, &UnknownUnitError{Unit: "user.service"}},
		{"internal system unit", "sys.service", ScopeSystem, &UnknownUnitError{Unit: "sys.service"}},
		{"public system unit", "public-sys.service", ScopeSystem, &PermissionSystemError{Unit: "public-sys.service"}},
		{"internal user unit in the wrong scope", "user.service", ScopeSystem, &PermissionSystemError{Unit: "user.service"}},
		{"unconfigured unit", "nope.service", ScopeUser, &PermissionUserError{Unit: "nope.service"}},
	}
	for _, a := range actions {
		for _, tc := range cases {
			t.Run(a.name+"/"+tc.name, func(t *testing.T) {
				if got := a.act(tc.unit, tc.scope); !reflect.DeepEqual(got, tc.want) {
					t.Errorf("error = %#v, want %#v", got, tc.want)
				}
			})
		}
	}
}

func TestUserUnitActionsRefuseUnconfigured(t *testing.T) {
	backend := &SystemdBackend{
		config: &config.SystemdConfig{SystemServices: []config.SystemdService{{Name: "sys.service"}}},
	}

	for name, act := range map[string]func(string) error{
		"start":   backend.StartUserUnit,
		"stop":    backend.StopUserUnit,
		"restart": backend.RestartUserUnit,
	} {
		t.Run(name, func(t *testing.T) {
			want := &PermissionUserError{Unit: "sys.service"}
			if got := act("sys.service"); !reflect.DeepEqual(got, want) {
				t.Errorf("error = %#v, want %#v", got, want)
			}
		})
	}
}

func TestUnknownUnitError(t *testing.T) {
	err := &UnknownUnitError{Unit: "upgrade.service"}
	if got := err.Error(); got != "unknown unit" {
		t.Errorf("Error() = %q, want %q", got, "unknown unit")
	}
}

func TestPublicServicesFiltersInternal(t *testing.T) {
	backend := &SystemdBackend{}
	backend.cache.Store([]Service{
		{Name: "public.service", Scope: ScopeUser},
		{Name: "upgrade.service", Scope: ScopeUser, Internal: true},
		{Name: "mpd.service", Scope: ScopeUser},
	})

	public, err := backend.PublicServices()
	if err != nil {
		t.Fatalf("PublicServices: %v", err)
	}
	if len(public) != 2 {
		t.Fatalf("PublicServices returned %d services, want 2: %+v", len(public), public)
	}
	for _, svc := range public {
		if svc.Internal {
			t.Errorf("PublicServices leaked internal unit %q", svc.Name)
		}
	}
}

func TestConfigured(t *testing.T) {
	backend := &SystemdBackend{
		config: &config.SystemdConfig{
			SystemServices: []config.SystemdService{{Name: "sys.service", URL: ":9000"}},
			UserServices: []config.SystemdService{
				{Name: "snapclient.service", URL: ":1780", Open: config.OpenPanel},
				{Name: "mympd.service", URL: ":8080"},
			},
		},
	}

	cases := []struct {
		name  string
		unit  string
		scope UnitScope
		want  config.SystemdService
	}{
		{"panel service", "snapclient.service", ScopeUser, config.SystemdService{Name: "snapclient.service", URL: ":1780", Open: config.OpenPanel}},
		{"link service", "mympd.service", ScopeUser, config.SystemdService{Name: "mympd.service", URL: ":8080"}},
		{"system scope", "sys.service", ScopeSystem, config.SystemdService{Name: "sys.service", URL: ":9000"}},
		{"wrong scope", "snapclient.service", ScopeSystem, config.SystemdService{}},
		{"unknown unit", "nope.service", ScopeUser, config.SystemdService{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := backend.configured(tc.unit, tc.scope); got != tc.want {
				t.Errorf("configured(%q, %q) = %+v, want %+v", tc.unit, tc.scope, got, tc.want)
			}
		})
	}
}

func TestServiceJSONOpen(t *testing.T) {
	cases := []struct {
		svc  Service
		want string
	}{
		{Service{Name: "snapclient.service", URL: ":1780", Open: config.OpenPanel}, `"open":"panel"`},
		{Service{Name: "mympd.service", URL: ":8080"}, ""},
	}
	for _, tc := range cases {
		b, err := json.Marshal(tc.svc)
		if err != nil {
			t.Fatal(err)
		}
		if tc.want != "" && !strings.Contains(string(b), tc.want) {
			t.Errorf("%s: %s lacks %s", tc.svc.Name, b, tc.want)
		}
		if tc.want == "" && strings.Contains(string(b), "open") {
			t.Errorf("%s: %s should omit open", tc.svc.Name, b)
		}
	}
}
