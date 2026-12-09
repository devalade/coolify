package status

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/docker"
)

// How long the refresher keeps inspecting while a health check still reports
// "starting": eight inspections, two seconds apart.
const (
	HealthWaitAttempts = 8
	HealthWaitInterval = 2 * time.Second
)

// ServerState is what the refresher needs to know about the server of the
// resource: a server that is not functional, or is a Swarm server, keeps the
// status the full server check stored.
type ServerState struct {
	Functional bool
	Swarm      bool
}

// ServicePart is one application or database of a service, the owner of one
// Compose service.
type ServicePart struct {
	ID       int64
	UUID     string
	Name     string
	Database bool
}

// Service is the service whose containers the refresher inspects.
type Service struct {
	UUID          string
	DockerCompose *string
	Applications  []ServicePart
	Databases     []ServicePart
}

// PartStatus is the aggregated status of one service part.
type PartStatus struct {
	Part   ServicePart
	Status string
}

// StatusWriter persists the status of one resource, as Model::update() does for
// the PHP refresher.
type StatusWriter interface {
	Status() string
	StoreStatus(status string) error
	TouchOnlineAt(at time.Time) error
}

// Refresher stores the container status of one resource right after it started.
// The full server check runs on a shared queue and can wait behind other jobs,
// so the resource keeps showing "exited" until then; this one inspects only the
// containers of the resource that just started. It does not track restarts or
// touch other resources.
type Refresher struct {
	// Inspect runs one docker command and returns the containers it inspected.
	Inspect func(ctx context.Context, command string) ([]Container, error)
	// Sleep waits between inspections. It defaults to a timer bounded by ctx.
	Sleep func(ctx context.Context, duration time.Duration) error
	// Now is the clock for last_online_at. It defaults to time.Now.
	Now func() time.Time
}

// Refresh inspects the containers of one resource and stores their status.
// While a health check still reports "starting", it stores that status and
// inspects again, so the UI shows the transition, up to HealthWaitAttempts.
func (r Refresher) Refresh(ctx context.Context, server ServerState, command string, store func([]Container) error) error {
	if !server.Functional || server.Swarm {
		return nil
	}

	if r.Inspect == nil {
		return errors.New("status: refresher has no inspect function")
	}

	sleep := r.Sleep
	if sleep == nil {
		sleep = p14Sleep
	}

	for attempt := 1; ; attempt++ {
		containers, err := r.Inspect(ctx, command)
		if err != nil {
			// The PHP refresher calls the remote process without throwing, so a
			// failed inspection ends the refresh; the full server check reports it.
			return nil
		}

		if len(containers) == 0 {
			return nil
		}

		if err := store(containers); err != nil {
			return err
		}

		if !p14HealthStarting(containers) || attempt >= HealthWaitAttempts {
			return nil
		}

		if err := sleep(ctx, HealthWaitInterval); err != nil {
			return err
		}
	}
}

// RefreshDatabase stores the status of one standalone database.
func (r Refresher) RefreshDatabase(ctx context.Context, server ServerState, databaseUUID string, writer StatusWriter) error {
	return r.Refresh(ctx, server, DatabaseInspectCommand(databaseUUID), func(containers []Container) error {
		for _, container := range containers {
			if container.Name == "/"+databaseUUID {
				return StoreStatus(writer, ContainerStatus(container), r.now())
			}
		}

		return nil
	})
}

// RefreshService stores the status of every application and database of one
// service.
func (r Refresher) RefreshService(ctx context.Context, server ServerState, service Service, store func(ServicePart, string) error) error {
	return r.Refresh(ctx, server, ServiceInspectCommand(service.UUID), func(containers []Container) error {
		for _, part := range AggregateServiceParts(containers, service) {
			if err := store(part.Part, part.Status); err != nil {
				return err
			}
		}

		return nil
	})
}

// StoreStatus writes the inspected status of one resource: a different status
// replaces the stored one, the same status only marks the resource online.
func StoreStatus(writer StatusWriter, status string, at time.Time) error {
	if writer.Status() != status {
		return writer.StoreStatus(status)
	}

	return writer.TouchOnlineAt(at)
}

// ResolveServicePart returns the service application or database that owns the
// container with these labels.
//
// The part is matched by `coolify.service.subUuid`. Containers from before that
// label are matched by their Compose service name (the part name), then by the
// older numeric `coolify.service.subId`.
func ResolveServicePart(service Service, labels map[string]string) (ServicePart, bool) {
	owner := docker.ContainerOwnerUUID(labels, "service")
	if owner == nil || *owner != service.UUID {
		return ServicePart{}, false
	}

	parts, otherParts := service.Applications, service.Databases
	if labels["coolify.service.subType"] == "database" {
		parts, otherParts = service.Databases, service.Applications
	}

	subUUID := labels["coolify.service.subUuid"]
	if p14Filled(subUUID) {
		for _, part := range parts {
			if part.UUID == subUUID {
				return part, true
			}
		}
	}

	// No UUID label, or the part was converted (application <-> database) after
	// the container started: the Compose service name stays the same, while the
	// UUID and type labels change only on a restart.
	composeServiceName := labels["com.docker.compose.service"]
	for _, part := range parts {
		if part.Name == composeServiceName {
			return part, true
		}
	}
	for _, part := range otherParts {
		if part.Name == composeServiceName {
			return part, true
		}
	}

	legacySubID := labels["coolify.service.subId"]
	if !p14Filled(subUUID) && p14Numeric(legacySubID) {
		wanted := p14PHPInt(legacySubID)
		for _, part := range parts {
			if part.ID == wanted {
				return part, true
			}
		}
	}

	return ServicePart{}, false
}

// AggregateServiceParts groups the containers of one service per owner part and
// aggregates the statuses of each part with the Compose exclusions. Parts keep
// the order in which their first container appears.
func AggregateServiceParts(containers []Container, service Service) []PartStatus {
	order := make([]string, 0, len(containers))
	grouped := make(map[string]*p14PartGroup, len(containers))

	for _, container := range containers {
		labels := container.Config.Labels
		composeServiceName := labels["com.docker.compose.service"]
		if !p14Filled(composeServiceName) || p14FilterBool(labels["com.docker.compose.oneoff"]) {
			continue
		}

		part, ok := ResolveServicePart(service, labels)
		if !ok {
			continue
		}

		key := p14PartKey(part)
		group, ok := grouped[key]
		if !ok {
			group = &p14PartGroup{part: part, statuses: map[string]string{}}
			grouped[key] = group
			order = append(order, key)
		}

		group.statuses[composeServiceName] = ContainerStatus(container)
	}

	result := make([]PartStatus, 0, len(order))
	for _, key := range order {
		group := grouped[key]
		result = append(result, PartStatus{
			Part:   group.part,
			Status: AggregateForCompose(group.statuses, service.DockerCompose, 0),
		})
	}

	return result
}

// DatabaseInspectCommand inspects one standalone database container.
func DatabaseInspectCommand(databaseUUID string) string {
	return "docker container inspect " + docker.EscapeShellValue(databaseUUID) +
		" --format " + docker.EscapeShellValue("{{json .}}")
}

// ServiceInspectCommand inspects every container of a service, in one shell that
// skips the inspect when the service has no container.
func ServiceInspectCommand(serviceUUID string) string {
	script := docker.ContainerIDsByOwnerScript("service", serviceUUID, nil, true, nil) +
		"; [ -z \"$container_ids\" ] || docker container inspect $container_ids --format '{{json .}}'"

	return "sh -c " + docker.EscapeShellValue(script)
}

type p14PartGroup struct {
	part     ServicePart
	statuses map[string]string
}

func (r Refresher) now() time.Time {
	if r.Now == nil {
		return time.Now()
	}

	return r.Now()
}

func p14HealthStarting(containers []Container) bool {
	for _, container := range containers {
		if container.State.Health != nil && container.State.Health.Status == "starting" {
			return true
		}
	}

	return false
}

func p14PartKey(part ServicePart) string {
	return strconv.FormatBool(part.Database) + ":" + strconv.FormatInt(part.ID, 10)
}

func p14Sleep(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// p14FilterBool is filter_var($value, FILTER_VALIDATE_BOOLEAN): "1", "true",
// "on", and "yes" are true in any case, everything else is false.
func p14FilterBool(value string) bool {
	switch strings.ToLower(value) {
	case "1", "true", "on", "yes":
		return true
	}

	return false
}

func p14Filled(value string) bool {
	return strings.TrimSpace(value) != ""
}

var p14NumericPattern = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?$`)

// p14Numeric is is_numeric() for a label value.
func p14Numeric(value string) bool {
	return p14NumericPattern.MatchString(strings.TrimSpace(value))
}

// p14PHPInt is (int) for a value that p14Numeric accepted.
func p14PHPInt(value string) int64 {
	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return 0
	}

	return int64(parsed)
}
