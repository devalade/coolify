package golden_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"app/tests/golden"
)

type handwrittenCase struct {
	Operation    string            `json:"operation"`
	HostNames    map[string]string `json:"host_names"`
	GeneratedIDs []string          `json:"generated_ids"`
	Processes    []struct {
		Command string            `json:"command"`
		Input   *string           `json:"input"`
		Uploads map[string]string `json:"uploads"`
	} `json:"processes"`
	HTTP []struct {
		Method string `json:"method"`
		URL    string `json:"url"`
		Body   string `json:"body"`
	} `json:"http"`
	Error *string `json:"error"`
}

// TestHandWrittenTranscriptMatchesThePhpFormat runs a hand-written transcript through Decode,
// Normalize and Dump and compares it with testdata/handwritten/expected.yaml. That file is the PHP
// app's own output for the same case.json (see testdata/generate.php), so this test proves the Go
// harness writes the shared format without needing PHP, a database or a server.
func TestHandWrittenTranscriptMatchesThePhpFormat(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "handwritten", "case.json"))
	if err != nil {
		t.Fatal(err)
	}
	var testCase handwrittenCase
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&testCase); err != nil {
		t.Fatal(err)
	}

	processes := make([]golden.RecordedProcess, 0, len(testCase.Processes))
	for _, process := range testCase.Processes {
		processes = append(processes, golden.RecordedProcess{
			Command: process.Command,
			Input:   process.Input,
			Uploads: process.Uploads,
		})
	}

	transcript, err := golden.Decode(processes, testCase.HostNames)
	if err != nil {
		t.Fatal(err)
	}
	transcript = golden.Normalize(transcript, testCase.GeneratedIDs)

	requests := make([]golden.HTTPCall, 0, len(testCase.HTTP))
	for _, request := range testCase.HTTP {
		requests = append(requests, golden.HTTPCall{Method: request.Method, URL: request.URL, Body: request.Body})
	}

	document := golden.Document{
		Operation: testCase.Operation,
		Calls:     transcript.Calls,
		Files:     transcript.Files,
		HTTP:      requests,
		Error:     testCase.Error,
	}
	actual, err := golden.Dump(document.Value())
	if err != nil {
		t.Fatal(err)
	}

	expected, err := os.ReadFile(filepath.Join("testdata", "handwritten", "expected.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if actual != string(expected) {
		t.Fatalf("the transcript differs from the PHP output\n%s", firstDifference(string(expected), actual))
	}
}
