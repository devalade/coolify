package serviceops

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// e13RecordingTransport counts the batches of a run for the unit tests.
type e13RecordingTransport struct {
	batches int
}

func (t *e13RecordingTransport) Run(_ context.Context, lines []string) (string, error) {
	if len(lines) > 0 {
		t.batches++
	}

	return "", nil
}

func (t *e13RecordingTransport) WriteFile(_ context.Context, _ string, _ string) error {
	return nil
}

// TestEnvironmentFileKeepsAUuidAndSkipsAComposeReference covers the two branches
// that the fixtures do not: a stored resource uuid replaces the generated one,
// and a stored null value that the Compose file reads is left out.
func TestEnvironmentFileKeepsAUuidAndSkipsAComposeReference(t *testing.T) {
	stored := "stored-uuid"
	empty := ""
	service := &Service{
		UUID:       "goldenservice0000000001",
		ComposeRaw: "services:\n  web:\n    image: nginx:1.27-alpine\n    environment:\n      EMPTY: ${EMPTY}\n      OTHER: $OTHER\n",
	}
	variables := []Variable{
		{Key: "EMPTY", Value: nil},
		{Key: "COOLIFY_RESOURCE_UUID", Value: &stored},
		{Key: "OTHER", Value: &empty},
		{Key: "UNREFERENCED", Value: nil},
	}

	got := e13EnvironmentFile(service, variables)
	want := strings.Join([]string{
		"SERVICE_NAME_WEB=web",
		"COOLIFY_RESOURCE_UUID=\"stored-uuid\"",
		"OTHER=\"\"",
		"UNREFERENCED=",
	}, "\n")

	if got != want {
		t.Fatalf("environment file:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

// TestStopRefusesAnUnreachableServer keeps the message that the user sees.
func TestStopRefusesAnUnreachableServer(t *testing.T) {
	service := &Service{UUID: "goldenservice0000000001"}
	transport := &e13RecordingTransport{}

	err := Stop(context.Background(), transport, service, StopOptions{})
	if !errors.Is(err, ErrServerNotFunctional) {
		t.Fatalf("want ErrServerNotFunctional, got %v", err)
	}
	if transport.batches != 0 {
		t.Fatalf("an unreachable server must get no command, got %d", transport.batches)
	}
}
