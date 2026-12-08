package imagescan_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/numeric"

	"app/internal/imagescan"
	"app/models"
)

// TestE21ReplaysThePHPScannerEngine is the gate for E-21. The PHP engine
// recorded its command lists, parsers, and rules in testdata/e21/fixture.json
// through record.php; the Go port must produce the same values.
func TestE21ReplaysThePHPScannerEngine(t *testing.T) {
	fixture := e21LoadFixture(t)

	t.Run("commands", func(t *testing.T) {
		for _, testCase := range fixture.Commands {
			testCase := testCase
			t.Run(testCase.Name, func(t *testing.T) {
				server := e21BuildServer(t, testCase.Server)
				commands, err := imagescan.NewScannerCommands(server, e21RunID(testCase))
				if testCase.Method == "new" {
					if testCase.Error != "" {
						if err == nil || err.Error() != testCase.Error {
							t.Fatalf("NewScannerCommands error = %v, want %q", err, testCase.Error)
						}
					} else if err != nil {
						t.Fatalf("NewScannerCommands() error = %v", err)
					}

					return
				}
				if err != nil {
					t.Fatalf("NewScannerCommands() error = %v", err)
				}

				got, err := e21Call(t, commands, testCase)
				if testCase.Error != "" {
					if err == nil || err.Error() != testCase.Error {
						t.Fatalf("%s error = %v, want %q", testCase.Method, err, testCase.Error)
					}

					return
				}
				if err != nil {
					t.Fatalf("%s() error = %v", testCase.Method, err)
				}
				if !reflect.DeepEqual(got, testCase.OK) {
					e21Diff(t, testCase.Method, testCase.OK, got)
				}
			})
		}
	})

	t.Run("image refs", func(t *testing.T) {
		for _, testCase := range fixture.ImageRefs {
			if testCase.Ref == nil {
				if got, want := imagescan.IsValidImageTag(*testCase.Tag), *testCase.IsValidTag; got != want {
					t.Errorf("IsValidImageTag(%q) = %v, want %v", *testCase.Tag, got, want)
				}
				base, baseErr := imagescan.ParseImageRef("nginx:1")
				ref, err := base.WithTag(*testCase.Tag)
				if baseErr != nil {
					t.Fatalf("parse base image: %v", baseErr)
				}
				if testCase.WithTag != nil && testCase.WithTag.Error != "" {
					if err == nil || err.Error() != testCase.WithTag.Error {
						t.Errorf("WithTag(%q) error = %v, want %q", *testCase.Tag, err, testCase.WithTag.Error)
					}
				} else if err != nil {
					t.Errorf("WithTag(%q) error = %v", *testCase.Tag, err)
				} else if testCase.WithTag != nil && testCase.WithTag.OK != nil && ref.String() != *testCase.WithTag.OK {
					t.Errorf("WithTag(%q) = %q, want %q", *testCase.Tag, ref.String(), *testCase.WithTag.OK)
				}
				continue
			}

			ref, err := imagescan.ParseImageRef(*testCase.Ref)
			if testCase.Error != "" {
				if err == nil || err.Error() != testCase.Error {
					t.Errorf("%q error = %v, want %q", *testCase.Ref, err, testCase.Error)
				}
				continue
			}
			if err != nil {
				t.Errorf("%q error = %v", *testCase.Ref, err)
				continue
			}
			upstream := any(nil)
			if value, ok := ref.DockerHubUpstream(); ok {
				upstream = value.String()
			}
			got := map[string]any{
				"registry":   ref.Registry,
				"repository": ref.Repository,
				"tag":        e21Pointer(ref.Tag),
				"digest":     e21Pointer(ref.Digest),
				"qualified":  ref.QualifiedName(),
				"string":     ref.String(),
				"official":   ref.IsDockerOfficial(),
				"upstream":   upstream,
			}
			e21AssertJSON(t, *testCase.Ref, testCase.OK, got)
		}
	})

	t.Run("output parser", func(t *testing.T) {
		for index, testCase := range fixture.Outputs {
			got := imagescan.ParseScannerOutput(testCase.Input)
			e21AssertJSON(t, "output "+strconv.Itoa(index), testCase.Want, got)
		}
	})

	t.Run("scanner text", func(t *testing.T) {
		for _, testCase := range fixture.Texts.Clean {
			if got := imagescan.Clean(testCase.Value, testCase.Max); got != testCase.Want {
				t.Errorf("Clean(%v, %d) = %q, want %q", testCase.Value, testCase.Max, got, testCase.Want)
			}
		}
		for _, testCase := range fixture.Texts.Title {
			if got := imagescan.Title(testCase.Description, testCase.Related, testCase.Package, testCase.Version, testCase.Severity); got != testCase.Want {
				t.Errorf("Title(%q) = %q, want %q", *testCase.Description, got, testCase.Want)
			}
		}
		for _, testCase := range fixture.Texts.Tidy {
			if got := imagescan.TidyTitle(testCase.Text); got != testCase.Want {
				t.Errorf("TidyTitle(%q) = %q, want %q", testCase.Text, got, testCase.Want)
			}
		}
		for _, testCase := range fixture.Texts.Stored {
			if got := imagescan.StoredTitle(testCase.Text, testCase.Package, testCase.Version, testCase.Severity); got != testCase.Want {
				t.Errorf("StoredTitle(%q) = %q, want %q", testCase.Text, got, testCase.Want)
			}
		}
		for _, testCase := range fixture.Texts.Fallback {
			if got := imagescan.FallbackTitle(testCase.Package, testCase.Version, testCase.Severity); got != testCase.Want {
				t.Errorf("FallbackTitle(%q) = %q, want %q", testCase.Package, got, testCase.Want)
			}
		}
	})

	t.Run("syft parser", func(t *testing.T) {
		for index, testCase := range fixture.Syft {
			report := imagescan.ParseSyft(testCase.NDJSON, testCase.Limit)
			got := map[string]any{"packages": report.Packages, "truncated": report.Truncated}
			e21AssertJSON(t, "syft "+strconv.Itoa(index), testCase.Want, got)
		}
	})

	t.Run("grype parser", func(t *testing.T) {
		for index, testCase := range fixture.Grype {
			report := imagescan.ParseGrype(testCase.NDJSON, testCase.Limit)
			got := map[string]any{"findings": report.Findings, "truncated": report.Truncated, "eol": report.EOL}
			e21AssertJSON(t, "grype "+strconv.Itoa(index), testCase.Want, got)
		}
	})

	t.Run("tag selector", func(t *testing.T) {
		selector := imagescan.TagSelector{}
		for _, testCase := range fixture.TagSelector {
			got := selector.Select(testCase.Current, testCase.Tags)
			e21AssertJSON(t, "tags "+testCase.Current, testCase.Want, got)
			if version := selector.IsVersion(testCase.Current); version != testCase.IsVersion {
				t.Errorf("IsVersion(%q) = %v, want %v", testCase.Current, version, testCase.IsVersion)
			}
		}
	})

	t.Run("security rules", func(t *testing.T) {
		findings := e21Findings()
		for _, testCase := range fixture.Security {
			rules := imagescan.RelevanceRules{Ignores: imagescan.NewIgnoreMatcher(nil, time.Time{}), CountMedium: testCase.CountMedium}
			signals := make([]any, 0, len(findings))
			relevant := make([]bool, 0, len(findings))
			cpeOnly := make([]bool, 0, len(findings))
			for _, finding := range findings {
				signals = append(signals, e21Pointer(imagescan.ExploitSignal(finding)))
				relevant = append(relevant, imagescan.IsRelevant(finding, rules))
				cpeOnly = append(cpeOnly, imagescan.IsCPEOnlyOSMatch(finding))
			}
			e21AssertJSON(t, "signals medium="+strconv.FormatBool(testCase.CountMedium), testCase.Signals, signals)
			e21AssertJSON(t, "relevant medium="+strconv.FormatBool(testCase.CountMedium), testCase.Relevant, relevant)
			e21AssertJSON(t, "cpe medium="+strconv.FormatBool(testCase.CountMedium), testCase.CPEOOnly, cpeOnly)
			e21AssertJSON(t, "ids medium="+strconv.FormatBool(testCase.CountMedium), testCase.IDs, imagescan.RelevantIDs(findings, rules))
		}
	})

	t.Run("ignore matcher", func(t *testing.T) {
		ignores := make([]imagescan.Ignore, 0, len(fixture.IgnoreSetup))
		for _, row := range fixture.IgnoreSetup {
			ignore := imagescan.Ignore{VulnerabilityID: row.VulnerabilityID, Package: row.Package}
			if row.ExpiresAt != nil {
				expiresAt, err := time.Parse(time.RFC3339, *row.ExpiresAt)
				if err != nil {
					t.Fatalf("parse expires_at: %v", err)
				}
				ignore.ExpiresAt = &expiresAt
			}
			if row.CreatedAt != nil {
				createdAt, err := time.Parse(time.RFC3339, *row.CreatedAt)
				if err != nil {
					t.Fatalf("parse created_at: %v", err)
				}
				ignore.CreatedAt = &createdAt
			}
			ignores = append(ignores, ignore)
		}
		now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
		matcher := imagescan.NewIgnoreMatcher(ignores, now)
		for index, testCase := range fixture.Ignores {
			finding := e21Findings()[index]
			matched := matcher.Matches(finding)
			var id, pkg any
			if matched != nil {
				id = e21Pointer(matched.VulnerabilityID)
				pkg = e21Pointer(matched.Package)
			}
			got := map[string]any{"id": finding.ID, "matched": id, "matched_package": pkg}
			want := map[string]any{"id": testCase.ID, "matched": e21Pointer(testCase.Matched), "matched_package": e21Pointer(testCase.MatchedPackage)}
			e21AssertJSON(t, "ignore "+testCase.ID, want, got)
		}
	})

	t.Run("sbom export", func(t *testing.T) {
		scan := &models.ImageScan{ImageRef: fixture.SBOMSetup.ImageRef}
		sbom := &models.ImageSbom{Packages: db.NewJSON(fixture.SBOMSetup.Packages)}
		now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
		for _, testCase := range fixture.SBOM {
			var got map[string]any
			if testCase.Format == "cyclonedx" {
				got = imagescan.CycloneDX(scan, sbom, now, "<uuid>")
			} else {
				got = imagescan.SPDX(scan, sbom, now, "<uuid>")
			}
			e21AssertJSON(t, "sbom "+testCase.Format, testCase.Want, got)
		}
	})
}

type e21Fixture struct {
	Commands    []e21CommandCase  `json:"commands"`
	ImageRefs   []e21ImageRefCase `json:"image_refs"`
	Outputs     []e21OutputCase   `json:"outputs"`
	Texts       e21Texts          `json:"texts"`
	Syft        []e21SyftCase     `json:"syft"`
	Grype       []e21GrypeCase    `json:"grype"`
	TagSelector []e21TagCase      `json:"tag_selector"`
	Security    []e21SecurityCase `json:"security"`
	IgnoreSetup []e21IgnoreRow    `json:"ignore_setup"`
	Ignores     []e21IgnoreCase   `json:"ignores"`
	SBOMSetup   e21SBOMSetup      `json:"sbom_setup"`
	SBOM        []e21SBOMCase     `json:"sbom"`
}

type e21CommandCase struct {
	Name   string
	Server e21ServerFixture
	Method string
	Args   []any
	OK     []string
	Error  string
}

type e21ServerFixture struct {
	User     string       `json:"user"`
	Settings *e21Settings `json:"settings"`
	Metadata any          `json:"metadata"`
}

type e21Settings struct {
	MemoryMB int32   `json:"image_scan_memory_mb"`
	Syft     int32   `json:"image_scan_syft_timeout"`
	Grype    int32   `json:"image_scan_grype_timeout"`
	CPUs     float64 `json:"image_scan_cpus"`
}

type e21ImageRefCase struct {
	Ref        *string
	Tag        *string
	IsValidTag *bool
	WithTag    *e21CallResult
	OK         *e21ImageRef
	Error      string
}

type e21CallResult struct {
	OK    *string
	Error string
}

type e21ImageRef struct {
	Registry   string  `json:"registry"`
	Repository string  `json:"repository"`
	Tag        *string `json:"tag"`
	Digest     *string `json:"digest"`
	Qualified  string  `json:"qualified"`
	String     string  `json:"string"`
	Official   bool    `json:"official"`
	Upstream   *string `json:"upstream"`
}

type e21OutputCase struct {
	Input *string
	Want  e21OutputWant
}

type e21OutputWant struct {
	ExitCodes e21IntMap `json:"exit_codes"`
	Sizes     e21IntMap `json:"sizes"`
	OOM       []string  `json:"oom"`
	TLS       []string  `json:"tls"`
	Payload   string    `json:"payload"`
}

// e21IntMap reads a PHP map that encodes as [] when it is empty.
type e21IntMap map[string]int

func (m *e21IntMap) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "[]" || trimmed == "null" {
		*m = e21IntMap{}

		return nil
	}
	var value map[string]int
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*m = value

	return nil
}

type e21Texts struct {
	Clean    []e21CleanCase
	Title    []e21TitleCase
	Tidy     []e21TidyCase
	Stored   []e21StoredCase
	Fallback []e21FallbackCase
}

type e21CleanCase struct {
	Value any
	Max   int
	Want  string
}

type e21TitleCase struct {
	Description *string `json:"desc"`
	Related     *string `json:"related"`
	Package     string
	Version     string
	Severity    string
	Want        string
}

type e21TidyCase struct {
	Text string
	Want string
}

type e21StoredCase struct {
	Text     string
	Package  string
	Version  string
	Severity string
	Want     string
}

type e21FallbackCase struct {
	Package  string
	Version  string
	Severity string
	Want     string
}

type e21SyftCase struct {
	NDJSON string `json:"ndjson"`
	Limit  int
	Want   map[string]any
}

type e21GrypeCase struct {
	NDJSON string `json:"ndjson"`
	Limit  int
	Want   map[string]any
}

type e21TagCase struct {
	Current   string
	Tags      []string
	Want      imagescan.TagCandidates
	IsVersion bool `json:"isVersion"`
}

type e21SecurityCase struct {
	CountMedium bool      `json:"count_medium"`
	Signals     []*string `json:"signals"`
	Relevant    []bool
	IDs         []string `json:"ids"`
	CPEOOnly    []bool   `json:"cpe_only"`
}

type e21IgnoreRow struct {
	VulnerabilityID *string `json:"vulnerability_id"`
	Package         *string `json:"package"`
	CreatedAt       *string `json:"created_at"`
	ExpiresAt       *string `json:"expires_at"`
}

type e21IgnoreCase struct {
	ID             string  `json:"id"`
	Matched        *string `json:"matched"`
	MatchedPackage *string `json:"matched_package"`
}

type e21SBOMSetup struct {
	ImageRef string           `json:"image_ref"`
	Packages []map[string]any `json:"packages"`
}

type e21SBOMCase struct {
	Format string         `json:"format"`
	Want   map[string]any `json:"want"`
}

func e21LoadFixture(t *testing.T) e21Fixture {
	t.Helper()
	path := filepath.Join("testdata", "e21", "fixture.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var fixture e21Fixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}

	return fixture
}

func e21BuildServer(t *testing.T, fixture e21ServerFixture) *models.Server {
	t.Helper()
	server := &models.Server{User: fixture.User}
	if metadata, ok := fixture.Metadata.(map[string]any); ok {
		server.ServerMetadata = &db.JSON[map[string]any]{V: metadata}
	}
	if fixture.Settings != nil {
		cpus, err := numeric.Parse(strconv.FormatFloat(fixture.Settings.CPUs, 'f', -1, 64))
		if err != nil {
			t.Fatalf("parse cpus: %v", err)
		}
		server.Settings = &models.ServerSetting{
			ImageScanMemoryMb:     fixture.Settings.MemoryMB,
			ImageScanSyftTimeout:  fixture.Settings.Syft,
			ImageScanGrypeTimeout: fixture.Settings.Grype,
			ImageScanCPUs:         cpus,
		}
	}

	return server
}

func e21RunID(testCase e21CommandCase) string {
	if testCase.Method == "new" {
		if len(testCase.Args) > 0 {
			if value, ok := testCase.Args[0].(string); ok {
				return value
			}
		}

		return "scanrun01"
	}

	return "scanrun01"
}

func e21Call(t *testing.T, commands *imagescan.ScannerCommands, testCase e21CommandCase) ([]string, error) {
	t.Helper()
	switch testCase.Method {
	case "prepare":
		return commands.Prepare(), nil
	case "scannerImages":
		return commands.ScannerImages(), nil
	case "dbUpdate":
		return commands.DBUpdate(), nil
	case "dbStatus":
		return commands.DBStatus(), nil
	case "pull":
		return commands.Pull(e21ArgString(testCase.Args, 0))
	case "inspect":
		return commands.Inspect(e21ArgString(testCase.Args, 0))
	case "diskFree":
		return commands.DiskFree(), nil
	case "diskUsage":
		return commands.DiskUsage(), nil
	case "sbomFromLocal":
		return commands.SBOMFromLocal(e21ArgString(testCase.Args, 0), e21ArgString(testCase.Args, 1))
	case "hostPackagesSize":
		return commands.HostPackagesSize(), nil
	case "sbomFromHost":
		return commands.SBOMFromHost(), nil
	case "sbomFromRegistry":
		return commands.SBOMFromRegistry(e21ArgString(testCase.Args, 0), e21ArgString(testCase.Args, 1), e21ArgString(testCase.Args, 2), e21ArgOptional(testCase.Args, 3))
	case "grype":
		return commands.Grype(e21ArgString(testCase.Args, 0))
	case "packages":
		return commands.Packages(e21ArgString(testCase.Args, 0))
	case "tags":
		return commands.Tags(e21ArgString(testCase.Args, 0), e21ArgOptional(testCase.Args, 1))
	case "digest":
		return commands.Digest(e21ArgString(testCase.Args, 0), e21ArgOptional(testCase.Args, 1), e21ArgOptional(testCase.Args, 2))
	case "cleanup":
		return commands.Cleanup(), nil
	case "deleteScannerData":
		return commands.DeleteScannerData(), nil
	case "runningContainers":
		return commands.RunningContainers(), nil
	case "deleteSboms":
		if len(testCase.Args) == 0 {
			return commands.DeleteSBOMs(nil)
		}
		items, _ := testCase.Args[0].([]any)
		ids := make([]string, 0, len(items))
		for _, item := range items {
			value, _ := item.(string)
			ids = append(ids, value)
		}

		return commands.DeleteSBOMs(ids)
	default:
		t.Fatalf("unknown method %s", testCase.Method)

		return nil, nil
	}
}

func e21ArgString(args []any, index int) string {
	if index >= len(args) {
		return ""
	}
	value, _ := args[index].(string)

	return value
}

func e21ArgOptional(args []any, index int) *string {
	if index >= len(args) || args[index] == nil {
		return nil
	}
	value, ok := args[index].(string)
	if !ok {
		return nil
	}

	return &value
}

func e21Findings() []imagescan.Finding {
	return []imagescan.Finding{
		imagescan.FindingFromArray(map[string]any{"id": "CVE-2024-1", "severity": "high", "package": "openssl", "version": "3.0.1", "kev": true, "epss": 0.01, "cvssScore": 5.0, "type": "deb", "namespace": "nvd:cpe"}),
		imagescan.FindingFromArray(map[string]any{"id": "CVE-2024-2", "severity": "medium", "package": "libc", "version": "2.0", "kev": false, "epss": 0.2, "cvssScore": 7.5, "type": "apk", "namespace": "alpine:distro"}),
		imagescan.FindingFromArray(map[string]any{"id": "CVE-2024-3", "severity": "medium", "package": "express", "version": "4.0.0", "kev": false, "epss": 0.01, "cvssScore": nil, "type": "npm", "namespace": "github:language:javascript"}),
		imagescan.FindingFromArray(map[string]any{"id": "CVE-2024-4", "severity": "low", "package": "zlib", "version": "1.3", "kev": false, "epss": nil, "cvssScore": nil, "type": "deb", "namespace": "debian:distro"}),
	}
}

func e21Pointer[T any](value *T) any {
	if value == nil {
		return nil
	}

	return *value
}

func e21AssertJSON(t *testing.T, name string, want, got any) {
	t.Helper()
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: encode actual: %v", name, err)
	}
	var actual any
	if err := json.Unmarshal(encoded, &actual); err != nil {
		t.Fatalf("%s: decode actual: %v", name, err)
	}
	normalized := e21Normalize(want)
	if !reflect.DeepEqual(normalized, actual) {
		t.Fatalf("%s mismatch\nwant: %#v\ngot:  %#v", name, normalized, actual)
	}
}

func e21Normalize(value any) any {
	encoded, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return value
	}

	return decoded
}

func e21Diff(t *testing.T, name string, want, got []string) {
	t.Helper()
	t.Fatalf("%s mismatch\nwant: %#v\ngot:  %#v", name, want, got)
}
