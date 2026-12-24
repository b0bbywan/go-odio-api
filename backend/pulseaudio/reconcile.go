package pulseaudio

import (
	"maps"
	"slices"
)

type actionKind int

const (
	actionLoad actionKind = iota
	actionUnload
	actionSetDefault
)

// moduleAction is one step on the server: load module with args, unload the
// module at index, or make sink the default. restore is the default sink a
// takesDefault load replaces, handed back when it unloads.
type moduleAction struct {
	kind     actionKind
	module   string
	args     string
	index    uint32
	sink     string
	optional bool // a failure only warns
	restore  string
}

// plan returns what to unload then load so that, among the modules odio
// owns, f's are the ones loaded as specified when wanted, and none otherwise.
// defaultSink is the server's current one.
func (f feature) plan(owned []record, want bool, defaultSink string) []moduleAction {
	var actions []moduleAction

	// Each spec claims the first owned instance of its module without drift,
	// so a feature may load the same module name more than once. Every other
	// instance, drifted, a duplicate, or of a spec gone from the config, is
	// stale and gets unloaded.
	kept := make([]bool, len(f.modules))
	for _, r := range owned {
		if want {
			keep := false
			for i, s := range f.modules {
				if !kept[i] && r.Name == s.name && !s.drifted(r.Args) {
					kept[i] = true
					keep = true
					break
				}
			}
			if keep {
				continue
			}
		}
		var unload []moduleAction
		unload, defaultSink = unloadActions(r, defaultSink)
		actions = append(actions, unload...)
	}
	if !want {
		return actions
	}

	// A sink taking the default takes it after load; one playing into the
	// default is loaded with it as its master.
	for i, s := range f.modules {
		if kept[i] {
			continue
		}
		args := s.args
		master := s.intoDefault && defaultSink != ""
		if master {
			args = maps.Clone(args)
			args["master"] = defaultSink
		}
		// Without a master to hand the default back to, the load remembers
		// which sink it replaced.
		var restore string
		if s.takesDefault && defaultSink != "" && !master {
			restore = defaultSink
		}
		actions = append(actions, moduleAction{
			kind:     actionLoad,
			module:   s.name,
			args:     formatModuleArgs(args),
			optional: s.optional,
			restore:  restore,
		})
		if s.takesDefault {
			actions = append(actions, moduleAction{kind: actionSetDefault, sink: s.args["sink_name"]})
		}
	}
	return actions
}

// orphanActions unloads the modules of features no longer in the config.
func orphanActions(owned []record, defaultSink string) []moduleAction {
	var actions []moduleAction
	for _, r := range owned {
		var unload []moduleAction
		unload, defaultSink = unloadActions(r, defaultSink)
		actions = append(actions, unload...)
	}
	return actions
}

// unloadActions unloads r. A sink still the default first hands it back to
// the master it was loaded on, or the default it replaced; the default sink
// after is returned.
func unloadActions(r record, defaultSink string) ([]moduleAction, string) {
	var actions []moduleAction
	args, _ := parseModuleArgs(r.Args)
	if defaultSink == args["sink_name"] {
		handback := args["master"]
		if handback == "" {
			handback = r.Restore
		}
		if handback != "" && handback != args["sink_name"] {
			actions = append(actions, moduleAction{kind: actionSetDefault, sink: handback, optional: true})
			defaultSink = handback
		}
	}
	actions = append(actions, moduleAction{kind: actionUnload, module: r.Name, index: r.Index})
	return actions, defaultSink
}

// drifted reports whether loaded args differ from the specified ones;
// unparsable ones always do.
func (s moduleSpec) drifted(loaded string) bool {
	args, err := parseModuleArgs(loaded)
	return err != nil || !maps.Equal(s.withoutIgnored(args), s.withoutIgnored(s.args))
}

func (s moduleSpec) withoutIgnored(args map[string]string) map[string]string {
	n := maps.Clone(args)
	for _, k := range s.ignore {
		delete(n, k)
	}
	return n
}

// present reports whether every required module of f is owned.
func (f feature) present(owned []record) bool {
	for _, s := range f.modules {
		if !s.optional && !slices.ContainsFunc(owned, func(r record) bool { return r.Name == s.name }) {
			return false
		}
	}
	return true
}
