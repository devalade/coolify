package status_test

import (
	"encoding/json"
	"os"
	"testing"

	"app/internal/status"
)

// p14Fixtures is testdata/fixtures.json, recorded from the PHP services by
// testdata/gen_fixtures.php.
type p14Fixtures struct {
	ContainerStatus []struct {
		Container status.Container `json:"container"`
		Want      string           `json:"want"`
	} `json:"container_status"`

	AggregateFromStrings []struct {
		Statuses           []string `json:"statuses"`
		MaxRestartCount    int      `json:"max_restart_count"`
		PreserveRestarting bool     `json:"preserve_restarting"`
		Want               string   `json:"want"`
	} `json:"aggregate_from_strings"`

	AggregateFromContainers []struct {
		Containers         []status.Container `json:"containers"`
		MaxRestartCount    int                `json:"max_restart_count"`
		PreserveRestarting bool               `json:"preserve_restarting"`
		Want               string             `json:"want"`
	} `json:"aggregate_from_containers"`

	AggregateForCompose []struct {
		Statuses         map[string]string `json:"statuses"`
		DockerComposeRaw *string           `json:"docker_compose_raw"`
		MaxRestartCount  int               `json:"max_restart_count"`
		Want             string            `json:"want"`
	} `json:"aggregate_for_compose"`

	ExcludedContainers []struct {
		DockerComposeRaw *string  `json:"docker_compose_raw"`
		Want             []string `json:"want"`
	} `json:"excluded_containers"`

	ExcludedStatusFromStrings []struct {
		Statuses []string `json:"statuses"`
		Want     string   `json:"want"`
	} `json:"excluded_status_from_strings"`

	RestartEvaluate []struct {
		Previous               int                      `json:"previous"`
		Observed               int                      `json:"observed"`
		Max                    int                      `json:"max"`
		NewGenerationConfirmed bool                     `json:"new_generation_confirmed"`
		Want                   p14RestartEvaluationWant `json:"want"`
	} `json:"restart_evaluate"`

	ServicePartResolution []struct {
		Service p14ServiceFixture `json:"service"`
		Labels  map[string]string `json:"labels"`
		Want    *p14PartFixture   `json:"want"`
	} `json:"service_part_resolution"`

	ServicePartAggregation []struct {
		Service    p14ServiceFixture      `json:"service"`
		Containers []status.Container     `json:"containers"`
		Want       []p14PartStatusFixture `json:"want"`
	} `json:"service_part_aggregation"`
}

type p14ServiceFixture struct {
	UUID          string           `json:"uuid"`
	DockerCompose *string          `json:"docker_compose_raw"`
	Applications  []p14PartFixture `json:"applications"`
	Databases     []p14PartFixture `json:"databases"`
}

type p14PartFixture struct {
	ID       int64  `json:"id"`
	UUID     string `json:"uuid"`
	Name     string `json:"name"`
	Database bool   `json:"database"`
}

type p14PartStatusFixture struct {
	ID       int64  `json:"id"`
	UUID     string `json:"uuid"`
	Name     string `json:"name"`
	Database bool   `json:"database"`
	Status   string `json:"status"`
}

type p14RestartEvaluationWant struct {
	RestartCount        int  `json:"restart_count"`
	RestartCountChanged bool `json:"restart_count_changed"`
	RestartLimitReached bool `json:"restart_limit_reached"`
	NewGeneration       bool `json:"new_generation"`
}

func p14LoadFixtures(t *testing.T) p14Fixtures {
	t.Helper()

	raw, err := os.ReadFile("testdata/fixtures.json")
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}

	var fixtures p14Fixtures
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatalf("decode fixtures: %v", err)
	}

	return fixtures
}

func TestP14ContainerStatus(t *testing.T) {
	for index, fixture := range p14LoadFixtures(t).ContainerStatus {
		if got := status.ContainerStatus(fixture.Container); got != fixture.Want {
			t.Errorf("case %d: container status = %q, want %q", index, got, fixture.Want)
		}
	}
}

func TestP14AggregateFromStrings(t *testing.T) {
	for index, fixture := range p14LoadFixtures(t).AggregateFromStrings {
		got := status.AggregateFromStrings(fixture.Statuses, fixture.MaxRestartCount, fixture.PreserveRestarting)
		if got != fixture.Want {
			t.Errorf("case %d %v: aggregate = %q, want %q", index, fixture.Statuses, got, fixture.Want)
		}
	}
}

func TestP14AggregateFromContainers(t *testing.T) {
	for index, fixture := range p14LoadFixtures(t).AggregateFromContainers {
		got := status.AggregateFromContainers(fixture.Containers, fixture.MaxRestartCount, fixture.PreserveRestarting)
		if got != fixture.Want {
			t.Errorf("case %d: aggregate = %q, want %q", index, got, fixture.Want)
		}
	}
}

func TestP14AggregateForCompose(t *testing.T) {
	for index, fixture := range p14LoadFixtures(t).AggregateForCompose {
		got := status.AggregateForCompose(fixture.Statuses, fixture.DockerComposeRaw, fixture.MaxRestartCount)
		if got != fixture.Want {
			t.Errorf("case %d %v: aggregate = %q, want %q", index, fixture.Statuses, got, fixture.Want)
		}
	}
}

func TestP14ExcludedContainers(t *testing.T) {
	for index, fixture := range p14LoadFixtures(t).ExcludedContainers {
		got := status.ExcludedContainersFromDockerCompose(fixture.DockerComposeRaw)
		if !p14SameStrings(got, fixture.Want) {
			t.Errorf("case %d: excluded = %v, want %v", index, got, fixture.Want)
		}
	}
}

func TestP14ExcludedStatusFromStrings(t *testing.T) {
	for index, fixture := range p14LoadFixtures(t).ExcludedStatusFromStrings {
		if got := status.CalculateExcludedStatusFromStrings(fixture.Statuses); got != fixture.Want {
			t.Errorf("case %d %v: excluded status = %q, want %q", index, fixture.Statuses, got, fixture.Want)
		}
	}
}

func TestP14EvaluateRestartCount(t *testing.T) {
	for index, fixture := range p14LoadFixtures(t).RestartEvaluate {
		got := status.EvaluateRestartCount(fixture.Previous, fixture.Observed, fixture.Max, fixture.NewGenerationConfirmed)
		want := fixture.Want
		if got.RestartCount != want.RestartCount ||
			got.RestartCountChanged != want.RestartCountChanged ||
			got.RestartLimitReached != want.RestartLimitReached ||
			got.NewGeneration != want.NewGeneration {
			t.Errorf("case %d: evaluation = %+v, want %+v", index, got, want)
		}
	}
}

func TestP14ResolveServicePart(t *testing.T) {
	for index, fixture := range p14LoadFixtures(t).ServicePartResolution {
		got, ok := status.ResolveServicePart(fixture.Service.service(), fixture.Labels)
		if fixture.Want == nil {
			if ok {
				t.Errorf("case %d %v: resolved %+v, want no part", index, fixture.Labels, got)
			}
			continue
		}

		if !ok {
			t.Errorf("case %d %v: no part, want %+v", index, fixture.Labels, *fixture.Want)
			continue
		}
		if got.ID != fixture.Want.ID || got.UUID != fixture.Want.UUID ||
			got.Name != fixture.Want.Name || got.Database != fixture.Want.Database {
			t.Errorf("case %d %v: part = %+v, want %+v", index, fixture.Labels, got, *fixture.Want)
		}
	}
}

func TestP14AggregateServiceParts(t *testing.T) {
	for index, fixture := range p14LoadFixtures(t).ServicePartAggregation {
		got := status.AggregateServiceParts(fixture.Containers, fixture.Service.service())
		if len(got) != len(fixture.Want) {
			t.Fatalf("case %d: %d parts, want %d (%+v)", index, len(got), len(fixture.Want), got)
		}
		for partIndex, part := range got {
			want := fixture.Want[partIndex]
			if part.Part.ID != want.ID || part.Part.UUID != want.UUID ||
				part.Part.Name != want.Name || part.Part.Database != want.Database ||
				part.Status != want.Status {
				t.Errorf("case %d part %d: %+v, want %+v", index, partIndex, part, want)
			}
		}
	}
}

func (f p14ServiceFixture) service() status.Service {
	return status.Service{
		UUID:          f.UUID,
		DockerCompose: f.DockerCompose,
		Applications:  p14Parts(f.Applications, false),
		Databases:     p14Parts(f.Databases, true),
	}
}

func p14Parts(fixtures []p14PartFixture, database bool) []status.ServicePart {
	parts := make([]status.ServicePart, 0, len(fixtures))
	for _, fixture := range fixtures {
		parts = append(parts, status.ServicePart{
			ID:       fixture.ID,
			UUID:     fixture.UUID,
			Name:     fixture.Name,
			Database: database,
		})
	}

	return parts
}

func p14SameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}

	return true
}
