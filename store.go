package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// storeFile is the list of the nodes added in the UI, in the plugin's data
// directory. It holds the encryption keys and passwords of the nodes, so it
// is written with mode 0600 and never shown or logged.
const storeFile = "devices.json"

// maxDevices bounds the list.
const maxDevices = 200

// storedDevice is one record of devices.json.
type storedDevice struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	MAC      string `json:"mac,omitempty"`
	Key      string `json:"key,omitempty"`      // base64 api encryption key
	Password string `json:"password,omitempty"` // legacy API password (before ESPHome 2026.1)
}

type storedList struct {
	Devices []storedDevice `json:"devices"`
}

// store persists the nodes. A zero dir means no storage.
type store struct{ dir string }

func (s store) path() string { return filepath.Join(s.dir, storeFile) }

// load reads the list sorted by name. A missing file is an empty list.
// Records without ID or host, and repeated IDs, are skipped and reported in
// skipped ("#<n>: reason", no values).
func (s store) load() (list []storedDevice, skipped []string, err error) {
	if s.dir == "" {
		return nil, nil, nil
	}
	raw, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var l storedList
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, nil, fmt.Errorf("%s is not valid JSON: %w", storeFile, err)
	}
	seen := map[string]bool{}
	for i, d := range l.Devices {
		switch {
		case d.ID == "" || strings.TrimSpace(d.Host) == "":
			skipped = append(skipped, fmt.Sprintf("#%d: id or host missing", i+1))
			continue
		case seen[d.ID]:
			skipped = append(skipped, fmt.Sprintf("#%d: id repeated", i+1))
			continue
		}
		if d.Port <= 0 || d.Port > 65535 {
			d.Port = defaultPort
		}
		seen[d.ID] = true
		list = append(list, d)
	}
	sortDevices(list)
	return list, skipped, nil
}

func sortDevices(l []storedDevice) {
	sort.SliceStable(l, func(i, j int) bool {
		a, b := strings.ToLower(l[i].Name), strings.ToLower(l[j].Name)
		if a != b {
			return a < b
		}
		return l[i].ID < l[j].ID
	})
}

// save writes the list atomically (temporary file in the same directory,
// synced, then renamed) with mode 0600.
func (s store) save(list []storedDevice) error {
	if s.dir == "" {
		return errors.New("no data directory")
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	if list == nil {
		list = []storedDevice{}
	}
	raw, err := json.MarshalIndent(storedList{Devices: list}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, storeFile+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path())
}
