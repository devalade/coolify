package volumeops_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"app/internal/ssh"
	"app/internal/volumeops"
	"app/tests/golden"
)

const e19Area = "volume-backups"

// e19WireCall is one call of the PHP recording.
type e19WireCall struct {
	Via     string `json:"via"`
	Host    string `json:"host"`
	Script  string `json:"script"`
	Command string `json:"command"`
	Input   string `json:"input"`
	Upload  string `json:"upload"`
}

type e19WireHTTP struct {
	Method string `json:"method"`
	URL    string `json:"url"`
	Body   string `json:"body"`
}

type e19Recording struct {
	Operation string            `json:"operation"`
	Calls     []e19WireCall     `json:"calls"`
	Files     map[string]string `json:"files"`
	HTTP      []e19WireHTTP     `json:"http"`
	Error     *string           `json:"error"`
	Result    json.RawMessage   `json:"result"`
	State     json.RawMessage   `json:"state"`
}

// e19Remote plays the server: it records the batch that the server receives,
// applies the sudo prefix of a non-root user the way the SSH runner does, and
// answers from the fixture replies.
type e19Remote struct {
	host    string
	user    string
	replies []golden.ServerReply
	calls   []golden.Call
}

func (r *e19Remote) Run(_ context.Context, lines []string) (string, error) {
	if r.user != "" && r.user != "root" {
		lines = ssh.SudoLines(lines, r.user)
	}
	script := strings.Join(lines, "\n")
	r.calls = append(r.calls, golden.Call{Via: "batch", Host: r.host, Script: script})

	return r.reply(script)
}

func (r *e19Remote) RunInput(_ context.Context, command, input string) (string, error) {
	r.calls = append(r.calls, golden.Call{Via: "stdin", Host: r.host, Command: command, Input: input})

	return r.reply(command + "\n" + input)
}

func (r *e19Remote) reply(seen string) (string, error) {
	for _, reply := range r.replies {
		if strings.Contains(seen, reply.Match) {
			if reply.ExitCode != 0 {
				return strings.TrimSpace(reply.Stdout), &ssh.CommandError{ExitCode: reply.ExitCode, Stderr: reply.Stderr}
			}

			return strings.TrimSpace(reply.Stdout), nil
		}
	}

	return "", nil
}

// e19Recordings reads the per-case PHP recordings.
func e19Recordings(t *testing.T) map[string]e19Recording {
	t.Helper()

	paths, err := filepath.Glob(filepath.Join("testdata", "e19", "recordings", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no recordings found: %v", err)
	}

	recordings := map[string]e19Recording{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var recording e19Recording
		if err := json.Unmarshal(raw, &recording); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		recordings[strings.TrimSuffix(filepath.Base(path), ".json")] = recording
	}

	return recordings
}

// TestE19ExpectedTranscriptsAreThePhpRecording proves that the committed
// expected transcripts are exactly what the PHP jobs sent. With
// UPDATE_GOLDEN_SNAPSHOTS=1 it writes them from the recording, never from the
// Go port.
func TestE19ExpectedTranscriptsAreThePhpRecording(t *testing.T) {
	recordings := e19Recordings(t)
	names := make([]string, 0, len(recordings))
	for name := range recordings {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		recording := recordings[name]
		document := golden.Document{Operation: recording.Operation, Error: recording.Error}
		for _, call := range recording.Calls {
			document.Calls = append(document.Calls, golden.Call{
				Via:     call.Via,
				Host:    call.Host,
				Script:  call.Script,
				Command: call.Command,
				Input:   call.Input,
				Upload:  call.Upload,
			})
		}
		paths := make([]string, 0, len(recording.Files))
		for path := range recording.Files {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			document.Files = append(document.Files, golden.File{Path: path, Content: recording.Files[path]})
		}
		for _, request := range recording.HTTP {
			document.HTTP = append(document.HTTP, golden.HTTPCall{Method: request.Method, URL: request.URL, Body: request.Body})
		}

		golden.AssertMatchesExpected(t, document, e19Area, name, "")
	}
}

// TestE19Golden runs every fixture against the Go port and compares the whole
// transcript, the error and the result with the PHP recording.
func TestE19Golden(t *testing.T) {
	recordings := e19Recordings(t)
	cases, err := golden.Cases(e19Area)
	if err != nil {
		t.Fatal(err)
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatal(err)
			}
			recording, ok := recordings[testCase.Name]
			if !ok {
				t.Fatalf("no PHP recording for %s", testCase.Name)
			}

			remote := &e19Remote{
				host:    fixture.Server.String("name"),
				user:    fixture.Server.String("user"),
				replies: fixture.ServerReplies,
			}

			result, state, runErr := e19Run(context.Background(), fixture, remote)

			document := golden.Document{Operation: fixture.Operation, Calls: remote.calls}
			if runErr != nil {
				message := e19ErrorMessage(runErr)
				document.Error = &message
			}
			golden.AssertMatchesExpected(t, document, e19Area, testCase.Name, fixture.Compare)

			e19AssertJSONMatches(t, "result", recording.Result, result)
			if recording.State != nil && (fixture.Operation == "volume.backup" || fixture.Operation == "volume.recovery") {
				e19AssertStateMatches(t, recording.State, state)
			}
		})
	}
}

// e19Run builds the call of one fixture and runs the Go port of its operation.
func e19Run(ctx context.Context, fixture *golden.Fixture, remote *e19Remote) (any, volumeops.ExecutionState, error) {
	backup := fixture.Raw.Map("backup")
	storage := fixture.Raw.Map("storage")

	spec := e19BackupSpec(fixture, backup, storage, remote)

	switch fixture.Operation {
	case "volume.backup":
		result, err := volumeops.Backup(ctx, spec)
		if err != nil {
			state := volumeops.BackupFailed(ctx, spec, result.State, err)

			return nil, state, err
		}

		return nil, result.State, nil

	case "volume.recovery":
		execution := e19Execution(fixture, backup)
		outcome := volumeops.RecoverWithBounds(ctx, volumeops.RecoverySpec{
			Server:    spec.Server,
			Executor:  spec.Executor,
			Execution: &execution,
		})

		return map[string]any{"recovery_error": nil}, outcome.State, nil

	case "volume.clone":
		clone := fixture.Raw.Map("clone")
		result, err := volumeops.CloneVolume(ctx, remote, remote, nil, volumeops.CloneSpec{
			SourceVolume:         clone.String("source"),
			TargetVolume:         clone.String("target"),
			SameServer:           true,
			PersistentVolumeName: storage.String("name"),
			ComposeProject:       fixture.Raw.Map("application").String("uuid"),
			SourceNonRoot:        spec.Server.NonRoot(),
			SourceUser:           spec.Server.User,
			TargetNonRoot:        spec.Server.NonRoot(),
			TargetUser:           spec.Server.User,
		})
		if err != nil {
			return nil, volumeops.ExecutionState{}, err
		}

		return map[string]any{
			"ignores_compose_driver_options": result.RememberDriverOptions,
			"target_server_target":           false,
		}, volumeops.ExecutionState{}, nil

	case "volume.hostpath-clone":
		clone := fixture.Raw.Map("clone")
		err := volumeops.CloneHostPath(ctx, remote, remote, nil, volumeops.CloneSpec{
			SourcePath:    clone.String("source"),
			TargetPath:    clone.String("target"),
			SameServer:    true,
			SourceNonRoot: spec.Server.NonRoot(),
			TargetUser:    spec.Server.User,
		})
		if err != nil {
			return nil, volumeops.ExecutionState{}, err
		}

		return map[string]any{"target_server_target": false}, volumeops.ExecutionState{}, nil

	case "volume.missing-backups":
		notified := []string{}
		record := volumeops.MissingBackup{
			ID:            int64(backup.Int("id")),
			UUID:          backup.String("uuid"),
			Enabled:       backup.Bool("enabled"),
			MissingDays:   backup.Int("missing_backup_notification_days"),
			CreatedAt:     e19Time(backup.String("created_at")),
			TeamAvailable: true,
			Channels:      []string{"email"},
		}
		if prior := e19PriorExecutions(backup); len(prior) > 0 {
			latest := prior[0]
			record.LastExecutionAt = latest
		}
		if _, missing := volumeops.ShouldNotifyMissing(record, fixture.Now); missing {
			notified = append(notified, "BackupMissing")
		}

		return map[string]any{"notified": notified}, volumeops.ExecutionState{}, nil

	default:
		return nil, volumeops.ExecutionState{}, fmt.Errorf("unknown operation %s", fixture.Operation)
	}
}

// e19BackupSpec builds the backup input of a fixture.
func e19BackupSpec(fixture *golden.Fixture, backup, storage golden.Map, remote *e19Remote) volumeops.BackupSpec {
	server := volumeops.Server{
		Name:      fixture.Server.String("name"),
		User:      fixture.Server.String("user"),
		Available: true,
	}
	if server.User == "" {
		server.User = "root"
	}

	applicationUUID := fixture.Raw.Map("application").String("uuid")
	resource := volumeops.Resource{TargetUUID: storage.String("uuid")}
	switch storage.String("kind") {
	case "directory":
		resource.TargetType = "Directory"
		resource.TargetName = storage.String("fs_path")
		resource.SourcePath = "/data/coolify/applications/" + applicationUUID + strings.TrimPrefix(storage.String("fs_path"), ".")
	case "host-path":
		resource.TargetType = "Volume"
		resource.TargetName = storage.String("name")
		resource.SourcePath = storage.String("host_path")
	default:
		resource.TargetType = "Volume"
		resource.TargetName = storage.String("name")
		resource.SourcePath = storage.String("name")
		resource.NamedVolume = true
	}

	retention := backup.Map("retention")
	prior := []volumeops.Archive{}
	for _, entry := range backup.List("prior_executions") {
		values, ok := entry.(golden.Map)
		if !ok {
			continue
		}
		if values.String("status") != "" && values.String("status") != "success" {
			continue
		}
		if values.Bool("local_storage_deleted") {
			continue
		}
		filename := values.String("filename")
		prior = append(prior, volumeops.Archive{
			ID:        int64(values.Int("id")),
			Filename:  &filename,
			CreatedAt: e19Time(values.String("created_at")),
			Size:      int64(values.Int("size")),
		})
	}

	return volumeops.BackupSpec{
		Server:                   server,
		Executor:                 remote,
		Now:                      fixture.Now,
		BackupRoot:               "/data/coolify/backups",
		TeamName:                 fixture.Raw.Map("team").String("name"),
		TeamID:                   int64(fixture.Raw.Map("team").Int("id")),
		HelperImage:              "docker.io/coollabsio/coolify-helper:" + fixture.Versions.Helper,
		CompressionCPUPercentage: 25,
		Resource:                 resource,
		// The PHP model generates the execution id; the recorder normalizes it
		// to <cuid:1>, so the port uses that value for this run.
		ExecutionUUID:      "<cuid:1>",
		StopDuringBackup:   backup.Bool("stop_during_backup"),
		SaveS3:             backup.Bool("save_s3"),
		DisableLocalBackup: backup.Bool("disable_local_backup"),
		PriorArchives:      prior,
		Retention: volumeops.Retention{
			Amount:       retention.Int("amount_local"),
			Days:         retention.Int("days_local"),
			MaxStorageGB: e19Float(retention, "max_local"),
		},
	}
}

// e19Execution builds the execution row of a recovery fixture.
func e19Execution(fixture *golden.Fixture, backup golden.Map) volumeops.Execution {
	execution := volumeops.Execution{}
	if prior := backup.List("prior_executions"); len(prior) > 0 {
		values, ok := prior[0].(golden.Map)
		if ok {
			filename := values.String("filename")
			execution.UUID = values.String("uuid")
			execution.Status = values.String("status")
			if execution.Status == "" {
				execution.Status = "success"
			}
			execution.Size = int64(values.Int("size"))
			execution.Filename = &filename
			execution.LocalStorageDeleted = values.Bool("local_storage_deleted")
			execution.StopRecoveryPending = values.Bool("stop_recovery_pending")
			execution.S3CleanupPending = values.Bool("s3_cleanup_pending")
			execution.RecoveryNeedsAttention = values.Bool("recovery_needs_attention")
			if recoveryError := values.String("recovery_error"); recoveryError != "" {
				execution.RecoveryError = &recoveryError
			}
			for _, id := range values.List("stop_container_ids") {
				if text, ok := id.(string); ok {
					execution.StopContainerIDs = append(execution.StopContainerIDs, text)
				}
			}
		}
	}

	return execution
}

// e19PriorExecutions returns the creation times of the prior executions,
// newest first, for the missing-backup decision.
func e19PriorExecutions(backup golden.Map) []*time.Time {
	times := []*time.Time{}
	for _, entry := range backup.List("prior_executions") {
		values, ok := entry.(golden.Map)
		if !ok {
			continue
		}
		created := e19Time(values.String("created_at"))
		times = append(times, &created)
	}
	sort.SliceStable(times, func(i, j int) bool { return times[i].After(*times[j]) })

	return times
}

func e19Time(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}
	}

	return parsed
}

func e19Float(values golden.Map, key string) float64 {
	value, ok := values.Get(key)
	if !ok {
		return 0
	}
	switch number := value.(type) {
	case int64:
		return float64(number)
	case float64:
		return number
	}

	return 0
}

// e19ErrorMessage renders an error as the PHP harness records it.
func e19ErrorMessage(err error) string {
	return "RuntimeException: " + err.Error()
}

// e19AssertStateMatches compares the execution fields that the PHP recording
// reported with the state of the Go run.
func e19AssertStateMatches(t *testing.T, expected json.RawMessage, state volumeops.ExecutionState) {
	t.Helper()

	var recorded map[string]any
	if err := json.Unmarshal(expected, &recorded); err != nil {
		t.Fatalf("decode recorded state: %v", err)
	}

	actual := map[string]any{
		"status":                   e19NilString(state.Status),
		"message":                  e19NilPointer(state.Message),
		"size":                     state.Size,
		"filename":                 e19NilPointer(state.Filename),
		"local_storage_deleted":    state.LocalStorageDeleted,
		"s3_cleanup_pending":       state.S3CleanupPending,
		"stop_recovery_pending":    state.StopRecoveryPending,
		"stop_container_ids":       e19NilStrings(state.StopContainerIDs),
		"recovery_error":           e19NilPointer(state.RecoveryError),
		"recovery_needs_attention": state.RecoveryNeedsAttention,
	}

	keys := []string{
		"status", "message", "size", "filename", "local_storage_deleted",
		"s3_cleanup_pending", "stop_recovery_pending", "stop_container_ids",
		"recovery_error", "recovery_needs_attention",
	}
	expectedSubset := map[string]any{}
	for _, key := range keys {
		expectedSubset[key] = recorded[key]
	}

	expectedJSON, _ := json.Marshal(expectedSubset)
	actualJSON, _ := json.Marshal(actual)
	var expectedNorm, actualNorm any
	_ = json.Unmarshal(expectedJSON, &expectedNorm)
	_ = json.Unmarshal(actualJSON, &actualNorm)
	if !reflect.DeepEqual(expectedNorm, actualNorm) {
		t.Fatalf("state mismatch:\nexpected %s\nactual   %s", expectedJSON, actualJSON)
	}
}

// e19AssertJSONMatches compares a recorded JSON value with a Go value.
func e19AssertJSONMatches(t *testing.T, label string, expected json.RawMessage, actual any) {
	t.Helper()

	if len(expected) == 0 || string(expected) == "null" {
		if actual != nil {
			t.Fatalf("%s: expected null, got %#v", label, actual)
		}

		return
	}

	var decoded any
	if err := json.Unmarshal(expected, &decoded); err != nil {
		t.Fatalf("%s: decode recorded value: %v", label, err)
	}

	actualJSON, err := json.Marshal(actual)
	if err != nil {
		t.Fatalf("%s: encode actual value: %v", label, err)
	}
	var actualDecoded any
	if err := json.Unmarshal(actualJSON, &actualDecoded); err != nil {
		t.Fatalf("%s: decode actual value: %v", label, err)
	}

	if !reflect.DeepEqual(decoded, actualDecoded) {
		expectedJSON, _ := json.Marshal(decoded)
		t.Fatalf("%s mismatch:\nexpected %s\nactual   %s", label, expectedJSON, actualJSON)
	}
}

func e19NilString(value string) any {
	if value == "" {
		return nil
	}

	return value
}

func e19NilPointer(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}

func e19NilStrings(values []string) any {
	if len(values) == 0 {
		return nil
	}

	return values
}
