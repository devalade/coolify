package status_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"app/internal/status"
)

func TestP14RefreshSkipsUnusableServer(t *testing.T) {
	servers := []status.ServerState{
		{},
		{Functional: true, Swarm: true},
	}

	for _, server := range servers {
		inspections := 0
		refresher := status.Refresher{
			Inspect: func(context.Context, string) ([]status.Container, error) {
				inspections++

				return nil, nil
			},
		}
		err := refresher.Refresh(context.Background(), server, "command", func([]status.Container) error {
			t.Fatal("stored a status for an unusable server")

			return nil
		})
		if err != nil {
			t.Fatalf("refresh on %+v: %v", server, err)
		}
		if inspections != 0 {
			t.Errorf("refresh on %+v inspected %d times, want 0", server, inspections)
		}
	}
}

type p14InspectStep struct {
	containers []status.Container
	err        error
}

func p14RunningWithHealth(health string) []status.Container {
	return []status.Container{{
		Name:  "/app",
		State: status.ContainerState{Status: "running", Health: &status.ContainerHealth{Status: health}},
	}}
}

func TestP14RefreshFollowsHealthStarting(t *testing.T) {
	alwaysStarting := make([]p14InspectStep, status.HealthWaitAttempts)
	for index := range alwaysStarting {
		alwaysStarting[index] = p14InspectStep{containers: p14RunningWithHealth("starting")}
	}

	cases := []struct {
		name            string
		steps           []p14InspectStep
		wantInspections int
		wantStores      int
		wantSleeps      int
	}{
		{"healthy", []p14InspectStep{{containers: p14RunningWithHealth("healthy")}}, 1, 1, 0},
		{"starting then healthy", []p14InspectStep{
			{containers: p14RunningWithHealth("starting")},
			{containers: p14RunningWithHealth("starting")},
			{containers: p14RunningWithHealth("healthy")},
		}, 3, 3, 2},
		{"always starting", alwaysStarting, status.HealthWaitAttempts, status.HealthWaitAttempts, status.HealthWaitAttempts - 1},
		{"no containers", []p14InspectStep{{}}, 1, 0, 0},
		{"inspection error", []p14InspectStep{{err: errors.New("ssh: connection refused")}}, 1, 0, 0},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			inspections, stores := 0, 0
			var sleeps []time.Duration
			step := 0

			refresher := status.Refresher{
				Inspect: func(context.Context, string) ([]status.Container, error) {
					inspections++
					current := test.steps[step]
					if step < len(test.steps)-1 {
						step++
					}

					return current.containers, current.err
				},
				Sleep: func(_ context.Context, duration time.Duration) error {
					sleeps = append(sleeps, duration)

					return nil
				},
			}

			err := refresher.Refresh(context.Background(), status.ServerState{Functional: true}, "command", func([]status.Container) error {
				stores++

				return nil
			})
			if err != nil {
				t.Fatalf("refresh: %v", err)
			}

			if inspections != test.wantInspections {
				t.Errorf("inspected %d times, want %d", inspections, test.wantInspections)
			}
			if stores != test.wantStores {
				t.Errorf("stored %d times, want %d", stores, test.wantStores)
			}
			if len(sleeps) != test.wantSleeps {
				t.Fatalf("slept %d times, want %d", len(sleeps), test.wantSleeps)
			}
			for _, duration := range sleeps {
				if duration != status.HealthWaitInterval {
					t.Errorf("slept %s, want %s", duration, status.HealthWaitInterval)
				}
			}
		})
	}
}

func TestP14RefreshReturnsStoreError(t *testing.T) {
	wantErr := errors.New("database is down")
	refresher := status.Refresher{
		Inspect: func(context.Context, string) ([]status.Container, error) {
			return p14RunningWithHealth("healthy"), nil
		},
	}

	err := refresher.Refresh(context.Background(), status.ServerState{Functional: true}, "command", func([]status.Container) error {
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("refresh error = %v, want %v", err, wantErr)
	}
}

func TestP14RefreshWithoutInspect(t *testing.T) {
	refresher := status.Refresher{}

	err := refresher.Refresh(context.Background(), status.ServerState{Functional: true}, "command", func([]status.Container) error {
		return nil
	})
	if err == nil {
		t.Fatal("refresh without an inspect function returned no error")
	}
}

func TestP14RefreshDatabase(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var command string

	refresher := status.Refresher{
		Now: func() time.Time { return now },
		Inspect: func(_ context.Context, inspected string) ([]status.Container, error) {
			command = inspected

			return []status.Container{
				{Name: "/other", State: status.ContainerState{Status: "exited"}},
				{Name: "/db-uuid", State: status.ContainerState{Status: "running", Health: &status.ContainerHealth{Status: "healthy"}}},
			}, nil
		},
	}

	writer := &p14Writer{status: "exited"}
	if err := refresher.RefreshDatabase(context.Background(), status.ServerState{Functional: true}, "db-uuid", writer); err != nil {
		t.Fatalf("refresh database: %v", err)
	}

	if want := "docker container inspect 'db-uuid' --format '{{json .}}'"; command != want {
		t.Errorf("command = %q, want %q", command, want)
	}
	if len(writer.stored) != 1 || writer.stored[0] != "running:healthy" {
		t.Errorf("stored %v, want [running:healthy]", writer.stored)
	}
}

func TestP14StoreStatus(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	changed := &p14Writer{status: "exited"}
	if err := status.StoreStatus(changed, "running:healthy", now); err != nil {
		t.Fatalf("store changed status: %v", err)
	}
	if len(changed.stored) != 1 || changed.stored[0] != "running:healthy" || len(changed.online) != 0 {
		t.Errorf("changed status stored %v, online %v", changed.stored, changed.online)
	}

	unchanged := &p14Writer{status: "running:healthy"}
	if err := status.StoreStatus(unchanged, "running:healthy", now); err != nil {
		t.Fatalf("store unchanged status: %v", err)
	}
	if len(unchanged.stored) != 0 || len(unchanged.online) != 1 || !unchanged.online[0].Equal(now) {
		t.Errorf("unchanged status stored %v, online %v", unchanged.stored, unchanged.online)
	}
}

func TestP14InspectCommands(t *testing.T) {
	service := `sh -c 'container_ids=$({ docker ps -a --filter '\''label=coolify.serviceUuid=svc-uuid'\'' --format '\''{{.ID}}'\''; docker ps -a --filter '\''label=coolify.serviceId'\'' --filter '\''label=com.docker.compose.project=svc-uuid'\'' --format '\''{{.ID}}'\''; } | sort -u); [ -z "$container_ids" ] || docker container inspect $container_ids --format '\''{{json .}}'\'''`

	if got := status.ServiceInspectCommand("svc-uuid"); got != service {
		t.Errorf("service command = %q, want %q", got, service)
	}
}

func TestP14ParseInspectOutput(t *testing.T) {
	raw := `{"Id":"first","Name":"/first","State":{"Status":"running","Health":{"Status":"healthy"}},"Config":{"Labels":{"coolify.serviceUuid":"svc"}}}
{"Id":"second","Name":"/second","State":{"Status":"exited"},"Config":{"Labels":null}}
`
	containers := status.ParseInspectOutput(raw)
	if len(containers) != 2 {
		t.Fatalf("parsed %d containers, want 2", len(containers))
	}
	if containers[0].Name != "/first" || status.ContainerStatus(containers[0]) != "running:healthy" {
		t.Errorf("first container = %+v", containers[0])
	}
	if containers[1].Name != "/second" || status.ContainerStatus(containers[1]) != "exited" {
		t.Errorf("second container = %+v", containers[1])
	}

	if got := status.ParseInspectOutput("{\"Name\":\"/ok\"}\nnot json\n"); got != nil {
		t.Errorf("invalid output parsed to %+v, want nil", got)
	}
}

func TestP14RefreshServiceGroupsParts(t *testing.T) {
	service := status.Service{
		UUID: "svc-uuid",
		Applications: []status.ServicePart{
			{ID: 1, UUID: "app-uuid", Name: "web"},
		},
	}

	refresher := status.Refresher{
		Inspect: func(context.Context, string) ([]status.Container, error) {
			return []status.Container{{
				Config: status.ContainerConfig{Labels: map[string]string{
					"coolify.serviceUuid":        "svc-uuid",
					"coolify.service.subUuid":    "app-uuid",
					"com.docker.compose.service": "web",
				}},
				State: status.ContainerState{Status: "running", Health: &status.ContainerHealth{Status: "healthy"}},
			}}, nil
		},
	}

	var stored []status.PartStatus
	err := refresher.RefreshService(context.Background(), status.ServerState{Functional: true}, service, func(part status.ServicePart, aggregated string) error {
		stored = append(stored, status.PartStatus{Part: part, Status: aggregated})

		return nil
	})
	if err != nil {
		t.Fatalf("refresh service: %v", err)
	}
	if len(stored) != 1 || stored[0].Part.UUID != "app-uuid" || stored[0].Status != "running:healthy" {
		t.Fatalf("stored %+v", stored)
	}
}

type p14Writer struct {
	status string
	stored []string
	online []time.Time
}

func (w *p14Writer) Status() string {
	return w.status
}

func (w *p14Writer) StoreStatus(status string) error {
	w.status = status
	w.stored = append(w.stored, status)

	return nil
}

func (w *p14Writer) TouchOnlineAt(at time.Time) error {
	w.online = append(w.online, at)

	return nil
}
