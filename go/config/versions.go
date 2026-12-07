package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// versions are the release versions that config/constants.php reads from
// release.json and upstream.json.
type versions struct {
	Coolify string
	Helper  string
}

type releaseFile struct {
	Stable struct {
		Coolify string `json:"coolify"`
	} `json:"stable"`
}

type upstreamFile struct {
	Helper map[string]helperEntry `json:"helper"`
}

type helperEntry struct {
	Version string `json:"version"`
}

func loadVersions(root string) (versions, error) {
	var release releaseFile
	if err := readJSON(filepath.Join(root, "release.json"), &release); err != nil {
		return versions{}, err
	}
	if release.Stable.Coolify == "" {
		return versions{}, fmt.Errorf("release.json: stable.coolify is empty")
	}

	var upstream upstreamFile
	if err := readJSON(filepath.Join(root, "upstream.json"), &upstream); err != nil {
		return versions{}, err
	}
	helper, err := helperVersion(upstream.Helper)
	if err != nil {
		return versions{}, err
	}

	return versions{Coolify: release.Stable.Coolify, Helper: helper}, nil
}

// helperVersion picks the helper version the way `current($upstream['helper'])`
// does for today's single-entry file, but without depending on map order.
func helperVersion(helper map[string]helperEntry) (string, error) {
	if entry, ok := helper["v1"]; ok && entry.Version != "" {
		return entry.Version, nil
	}
	if len(helper) == 1 {
		for _, entry := range helper {
			if entry.Version == "" {
				break
			}

			return entry.Version, nil
		}
	}

	keys := make([]string, 0, len(helper))
	for key := range helper {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return "", fmt.Errorf("upstream.json: helper has no single version (keys: %v)", keys)
}

func readJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}

	return nil
}
