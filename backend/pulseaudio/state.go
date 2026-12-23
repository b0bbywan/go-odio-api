package pulseaudio

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/b0bbywan/go-odio-api/logger"
)

// openMultiState reads the group's membership from path: the outputs the user
// checked in, which outlive the session that created them. A missing file is
// an empty group — a fresh install, or a state dir that was never written.
func openMultiState(path string) []MultiOutputMember {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		var members []MultiOutputMember
		if err = json.Unmarshal(data, &members); err == nil {
			if err = validateMultiOutput(members); err == nil {
				return members
			}
		}
	}
	// Corrupt state is not worth failing over: start empty rather than refuse
	// to manage the group at all.
	logger.Warn("[pulseaudio] multi output: reading %s, starting empty: %v", path, err)
	return nil
}

// saveMultiState writes members through a rename, so a crash leaves the
// previous one. An empty path means no persistence was configured.
func saveMultiState(path string, members []MultiOutputMember) {
	if path == "" {
		return
	}
	data, err := json.Marshal(members)
	if err != nil {
		logger.Warn("[pulseaudio] multi output: encoding %s: %v", path, err)
		return
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		logger.Warn("[pulseaudio] multi output: writing %s: %v", path, err)
		return
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, data, 0o600); err != nil {
		logger.Warn("[pulseaudio] multi output: writing %s: %v", path, err)
		return
	}
	if err = os.Rename(tmp, path); err != nil {
		logger.Warn("[pulseaudio] multi output: writing %s: %v", path, err)
	}
}
