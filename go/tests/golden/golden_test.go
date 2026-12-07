package golden_test

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"app/tests/golden"
)

// TestEveryFixtureAndVariantLoads proves that the harness reads every committed fixture, including
// each variant, and that each case has a readable expected transcript for the same operation.
func TestEveryFixtureAndVariantLoads(t *testing.T) {
	areas := fixtureAreas(t)
	if len(areas) == 0 {
		t.Fatal("no fixture areas found")
	}

	for _, area := range areas {
		area := area
		t.Run(area, func(t *testing.T) {
			directory, err := golden.FixtureDir(area)
			if err != nil {
				t.Fatal(err)
			}
			cases, err := golden.Cases(area)
			if err != nil {
				t.Fatal(err)
			}
			files, err := filepath.Glob(filepath.Join(directory, "*.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if len(cases) < len(files) {
				t.Fatalf("%d cases for %d fixture files", len(cases), len(files))
			}

			for _, testCase := range cases {
				testCase := testCase
				t.Run(testCase.Name, func(t *testing.T) {
					fixture, err := golden.Load(testCase.Path, testCase.Variant)
					if err != nil {
						t.Fatalf("load: %v", err)
					}
					if fixture.Operation == "" {
						t.Fatal("operation is empty")
					}
					if fixture.Now.IsZero() {
						t.Fatal("now is empty")
					}

					expectedPath := filepath.Join(directory, "expected", testCase.Name+".yaml")
					expected := readTranscript(t, expectedPath)
					if operation := expected.String("operation"); operation != fixture.Operation {
						t.Fatalf("%s: operation is %q, the fixture has %q", expectedPath, operation, fixture.Operation)
					}
					for _, section := range []string{"calls", "files", "http", "error"} {
						if _, ok := expected.Get(section); !ok {
							t.Fatalf("%s: %q is missing", expectedPath, section)
						}
					}
				})
			}
		})
	}
}

// TestExpectedTranscriptsRoundTripThroughTheDumper proves that Go writes the PHP format byte for
// byte: parsing a committed transcript and dumping it again must give the same file. Every operation
// ported by E-01, E-08, ... compares its transcript in exact mode with these files.
func TestExpectedTranscriptsRoundTripThroughTheDumper(t *testing.T) {
	for _, area := range fixtureAreas(t) {
		for _, path := range expectedTranscripts(t, area) {
			path := path
			name := strings.TrimSuffix(filepath.Base(path), ".yaml")
			t.Run(area+"/"+name, func(t *testing.T) {
				committed, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				value, err := golden.ParseFile(path)
				if err != nil {
					t.Fatal(err)
				}
				dumped, err := golden.Dump(value)
				if err != nil {
					t.Fatal(err)
				}
				if dumped != string(committed) {
					t.Fatalf("the dumper does not reproduce %s\n%s", path, firstDifference(string(committed), dumped))
				}
			})
		}
	}
}

// TestAssertMatchesExpectedAcceptsEveryCommittedTranscript runs the assertion that ported operations
// use against every committed transcript, rebuilt as a Document, so the file lookup, the exact
// compare and the decoding of a transcript are covered on real data.
func TestAssertMatchesExpectedAcceptsEveryCommittedTranscript(t *testing.T) {
	for _, area := range fixtureAreas(t) {
		for _, path := range expectedTranscripts(t, area) {
			path := path
			name := strings.TrimSuffix(filepath.Base(path), ".yaml")
			t.Run(area+"/"+name, func(t *testing.T) {
				golden.AssertMatchesExpected(t, documentFromTranscript(t, readTranscript(t, path)), area, name, "")
			})
		}
	}
}

func documentFromTranscript(t *testing.T, transcript golden.Map) golden.Document {
	t.Helper()

	document := golden.Document{Operation: transcript.String("operation")}

	for _, item := range transcript.List("calls") {
		call, ok := item.(golden.Map)
		if !ok {
			t.Fatalf("call %v is not a mapping", item)
		}
		document.Calls = append(document.Calls, golden.Call{
			Via:     call.String("via"),
			Host:    call.String("host"),
			Script:  call.String("script"),
			Command: call.String("command"),
			Input:   call.String("input"),
			Upload:  call.String("upload"),
		})
	}

	files, _ := transcript.Get("files")
	if fileMap, ok := files.(golden.Map); ok {
		for _, pair := range fileMap {
			content, ok := pair.Value.(string)
			if !ok {
				t.Fatalf("file %s is not a string", pair.Key)
			}
			document.Files = append(document.Files, golden.File{Path: pair.Key, Content: content})
		}
	}

	for _, item := range transcript.List("http") {
		request, ok := item.(golden.Map)
		if !ok {
			t.Fatalf("http request %v is not a mapping", item)
		}
		document.HTTP = append(document.HTTP, golden.HTTPCall{
			Method: request.String("method"),
			URL:    request.String("url"),
			Body:   request.String("body"),
		})
	}

	if failure, ok := transcript.Get("error"); ok && failure != nil {
		message, isText := failure.(string)
		if !isText {
			t.Fatalf("error is not a string: %v", failure)
		}
		document.Error = &message
	}

	return document
}

func fixtureAreas(t *testing.T) []string {
	t.Helper()

	areas, err := golden.Areas()
	if err != nil {
		t.Fatal(err)
	}

	return areas
}

func expectedTranscripts(t *testing.T, area string) []string {
	t.Helper()

	directory, err := golden.FixtureDir(area)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(directory, "expected", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatalf("%s: no expected transcripts", area)
	}
	sort.Strings(paths)

	return paths
}

func readTranscript(t *testing.T, path string) golden.Map {
	t.Helper()

	value, err := golden.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	transcript, ok := value.(golden.Map)
	if !ok {
		t.Fatalf("%s is not a mapping", path)
	}

	return transcript
}

// firstDifference shows the first line that differs, with three lines of context.
func firstDifference(want, got string) string {
	wantLines := strings.Split(want, "\n")
	gotLines := strings.Split(got, "\n")
	differing := 0
	for differing < len(wantLines) && differing < len(gotLines) && wantLines[differing] == gotLines[differing] {
		differing++
	}

	var out strings.Builder
	out.WriteString("first difference at line ")
	out.WriteString(strconv.Itoa(differing + 1))
	out.WriteString(": want ")
	out.WriteString(lineAt(wantLines, differing))
	out.WriteString(" / got ")
	out.WriteString(lineAt(gotLines, differing))
	out.WriteString("\n")
	for i := max(differing-3, 0); i < differing; i++ {
		out.WriteString("  " + wantLines[i] + "\n")
	}

	return out.String()
}

func lineAt(lines []string, index int) string {
	if index < len(lines) {
		return lines[index]
	}

	return "(end of file)"
}
