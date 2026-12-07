package golden

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// The defaults the PHP harness applies when a fixture leaves them out.
const (
	DefaultCoolifyVersion = "4.0.0-golden"
	DefaultHelperVersion  = "1.0.0-golden"
)

// Case is one fixture file, or one variant of it.
type Case struct {
	// Name is the case name: <file> or <file>-<variant>. It is also the expected file name.
	Name string
	// Path is the fixture file.
	Path string
	// Variant is the variant to merge in, empty for the base case.
	Variant string
}

// Versions are the Coolify and helper versions of the run.
type Versions struct {
	Coolify string
	Helper  string
}

// ServerReply is a scripted answer to a remote command: the first reply whose Match is a substring of
// the command or its stdin answers.
type ServerReply struct {
	Match    string
	Stdout   string
	Stderr   string
	ExitCode int
}

// HTTPReply is a scripted answer to an outbound request: Match is a substring of "<METHOD> <url>".
type HTTPReply struct {
	Match  string
	Status int
	Body   string
}

// Fixture is one loaded fixture, with its variant merged in. The free-form sections keep the field
// names of the API and the database, so an operation reads them with Map.
type Fixture struct {
	Raw           Map
	Operation     string
	Now           time.Time
	Versions      Versions
	Team          Map
	Server        Map
	Destination   Map
	Project       Map
	Database      Map
	Application   Map
	Deployment    Map
	Preview       Map
	ServerReplies []ServerReply
	HTTPReplies   []HTTPReply
	Compare       string
}

// RepoRoot returns the repository root that holds tests/Fixtures/golden. GOLDEN_ROOT overrides it.
func RepoRoot() (string, error) {
	if root := os.Getenv("GOLDEN_ROOT"); root != "" {
		return root, nil
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		candidate := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
		if isRepoRoot(candidate) {
			return candidate, nil
		}
	}
	if workingDirectory, err := os.Getwd(); err == nil {
		for candidate := workingDirectory; ; candidate = filepath.Dir(candidate) {
			if isRepoRoot(candidate) {
				return candidate, nil
			}
			if candidate == filepath.Dir(candidate) {
				break
			}
		}
	}

	return "", errors.New("golden: cannot find the repository root (set GOLDEN_ROOT)")
}

func isRepoRoot(path string) bool {
	info, err := os.Stat(filepath.Join(path, "tests", "Fixtures", "golden"))

	return err == nil && info.IsDir()
}

// FixtureDir returns tests/Fixtures/golden/<area>.
func FixtureDir(area string) (string, error) {
	root, err := RepoRoot()
	if err != nil {
		return "", err
	}

	return filepath.Join(root, "tests", "Fixtures", "golden", area), nil
}

// Areas lists the fixture areas, for example applications and databases.
func Areas() ([]string, error) {
	root, err := RepoRoot()
	if err != nil {
		return nil, err
	}
	fixtures := filepath.Join(root, "tests", "Fixtures", "golden")
	entries, err := os.ReadDir(fixtures)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", fixtures, err)
	}

	areas := []string{}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "expected" {
			continue
		}
		paths, err := filepath.Glob(filepath.Join(fixtures, entry.Name(), "*.yaml"))
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", entry.Name(), err)
		}
		if len(paths) > 0 {
			areas = append(areas, entry.Name())
		}
	}
	sort.Strings(areas)

	return areas, nil
}

// Cases lists the cases of one area: one per fixture file, plus one per entry under `variants:`.
func Cases(area string) ([]Case, error) {
	directory, err := FixtureDir(area)
	if err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(directory, "*.yaml"))
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", directory, err)
	}
	sort.Strings(paths)

	cases := []Case{}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".yaml")
		fixture, err := ParseFile(path)
		if err != nil {
			return nil, err
		}
		mapping, ok := fixture.(Map)
		if !ok {
			return nil, fmt.Errorf("%s: fixture must be a mapping", path)
		}
		cases = append(cases, Case{Name: name, Path: path})
		for _, pair := range mapping.Map("variants") {
			cases = append(cases, Case{Name: name + "-" + pair.Key, Path: path, Variant: pair.Key})
		}
	}

	return cases, nil
}

// Load reads a fixture and merges the variant in: maps merge by key, other values replace.
func Load(path, variant string) (*Fixture, error) {
	parsed, err := ParseFile(path)
	if err != nil {
		return nil, err
	}
	fixture, ok := parsed.(Map)
	if !ok {
		return nil, fmt.Errorf("%s: fixture must be a mapping", path)
	}

	variants := fixture.Map("variants")
	fixture.delete("variants")

	if variant != "" {
		overrides, ok := variants.Get(variant)
		if !ok {
			return nil, fmt.Errorf("%s: unknown variant %q", path, variant)
		}
		merged, ok := mergeValues(fixture, overrides).(Map)
		if !ok {
			return nil, fmt.Errorf("%s: variant %q must be a mapping", path, variant)
		}
		fixture = merged
	}

	return newFixture(fixture, path)
}

func mergeValues(base, overrides any) any {
	overrideMap, ok := overrides.(Map)
	if !ok {
		return overrides
	}
	baseMap, ok := base.(Map)
	if !ok {
		return overrides
	}

	merged := make(Map, len(baseMap))
	merged = append(merged, baseMap...)
	for _, pair := range overrideMap {
		replaced := false
		for i := range merged {
			if merged[i].Key == pair.Key {
				merged[i].Value = mergeValues(merged[i].Value, pair.Value)
				replaced = true

				break
			}
		}
		if !replaced {
			merged = append(merged, pair)
		}
	}

	return merged
}

func newFixture(raw Map, path string) (*Fixture, error) {
	fixture := &Fixture{
		Raw:         raw,
		Operation:   raw.String("operation"),
		Team:        raw.Map("team"),
		Server:      raw.Map("server"),
		Destination: raw.Map("destination"),
		Project:     raw.Map("project"),
		Database:    raw.Map("database"),
		Application: raw.Map("application"),
		Deployment:  raw.Map("deployment"),
		Preview:     raw.Map("preview"),
		Compare:     raw.String("compare"),
		Versions: Versions{
			Coolify: DefaultCoolifyVersion,
			Helper:  DefaultHelperVersion,
		},
	}
	if fixture.Operation == "" {
		return nil, fmt.Errorf("%s: operation is required", path)
	}

	if now := raw.String("now"); now != "" {
		parsed, err := parseFixtureTime(now)
		if err != nil {
			return nil, fmt.Errorf("%s: now: %w", path, err)
		}
		fixture.Now = parsed
	} else {
		return nil, fmt.Errorf("%s: now is required", path)
	}

	versions := raw.Map("versions")
	if coolify := versions.String("coolify"); coolify != "" {
		fixture.Versions.Coolify = coolify
	}
	if helper := versions.String("helper"); helper != "" {
		fixture.Versions.Helper = helper
	}

	replies, err := fixtureServerReplies(raw.List("server_replies"))
	if err != nil {
		return nil, fmt.Errorf("%s: server_replies: %w", path, err)
	}
	fixture.ServerReplies = replies

	requests, err := fixtureHTTPReplies(raw.List("http_replies"))
	if err != nil {
		return nil, fmt.Errorf("%s: http_replies: %w", path, err)
	}
	fixture.HTTPReplies = requests

	return fixture, nil
}

func parseFixtureTime(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}

	return time.Time{}, fmt.Errorf("cannot parse %q as a time", value)
}

func fixtureServerReplies(items []any) ([]ServerReply, error) {
	replies := make([]ServerReply, 0, len(items))
	for _, item := range items {
		mapping, ok := item.(Map)
		if !ok {
			return nil, fmt.Errorf("reply %d must be a mapping", len(replies)+1)
		}
		replies = append(replies, ServerReply{
			Match:    mapping.String("match"),
			Stdout:   mapping.String("stdout"),
			Stderr:   mapping.String("stderr"),
			ExitCode: mapping.Int("exit_code"),
		})
	}

	return replies, nil
}

func fixtureHTTPReplies(items []any) ([]HTTPReply, error) {
	replies := make([]HTTPReply, 0, len(items))
	for _, item := range items {
		mapping, ok := item.(Map)
		if !ok {
			return nil, fmt.Errorf("reply %d must be a mapping", len(replies)+1)
		}
		status := mapping.Int("status")
		if status == 0 {
			status = 200
		}
		replies = append(replies, HTTPReply{
			Match:  mapping.String("match"),
			Status: status,
			Body:   mapping.String("body"),
		})
	}

	return replies, nil
}
