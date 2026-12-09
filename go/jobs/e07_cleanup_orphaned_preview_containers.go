package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/resourceops"
	"app/models"
	"app/services"
)

// E-07: the safety net for preview containers whose pull request no longer has
// a preview row.

// CleanupOrphanedPreviewContainers is App\Jobs\CleanupOrphanedPreviewContainersJob:
// it scans the functional servers for containers with a pull request label and
// removes the ones whose preview row no longer exists.
type CleanupOrphanedPreviewContainers struct {
	// Exec returns the transport of a server. Nil uses SSH.
	Exec func(ctx context.Context, server *models.Server) (resourceops.Transport, error) `json:"-"`
}

// JobOptions matches the PHP job's ten minute limit.
func (CleanupOrphanedPreviewContainers) JobOptions() queue.Options {
	return queue.Options{Queue: "go-maintenance", Tries: 1, Timeout: 10 * time.Minute}
}

// Handle visits every server whose settings make it usable.
func (j CleanupOrphanedPreviewContainers) Handle(ctx context.Context) error {
	servers, err := model.Query[models.Server]().With("settings").Get(ctx)
	if err != nil {
		return fmt.Errorf("load the servers for the orphaned preview cleanup: %w", err)
	}
	cloud := services.From(ctx).Billing.IsCloud()
	for index := range servers {
		server := &servers[index]
		if !server.IsFunctional() {
			continue
		}
		if cloud && !e07TeamPays(ctx, server.TeamID) {
			continue
		}
		if err := j.cleanupServer(ctx, server); err != nil {
			slog.WarnContext(ctx, "orphaned preview cleanup failed on a server", "server", server.Name, "error", err)
		}
	}

	return nil
}

func (j CleanupOrphanedPreviewContainers) transport(ctx context.Context, server *models.Server) (resourceops.Transport, error) {
	if j.Exec != nil {
		return j.Exec(ctx, server)
	}

	return e26SSHTransportFor(server)
}

// cleanupServer removes the orphaned preview containers of one server.
func (j CleanupOrphanedPreviewContainers) cleanupServer(ctx context.Context, server *models.Server) error {
	transport, err := j.transport(ctx, server)
	if err != nil {
		return err
	}
	if transport == nil {
		return nil
	}
	output, err := transport.Run(ctx, []string{"docker ps -a --filter 'label=coolify.pullRequestId' --format '{{json .}}'"})
	if err != nil {
		return fmt.Errorf("list the preview containers of %s: %w", server.Name, err)
	}
	for _, container := range e07DecodeContainers(output) {
		pullRequestID, ok := e07LabelPullRequestID(container.Labels)
		if !ok || pullRequestID == 0 {
			continue
		}
		applicationID, ok := e07ContainerApplicationID(ctx, server.ID, container.Labels)
		if !ok {
			continue
		}
		exists, err := e07PreviewExists(ctx, applicationID, pullRequestID)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		name := strings.TrimPrefix(container.Names, "/")
		if name == "" {
			continue
		}
		slog.InfoContext(ctx, "removing an orphaned preview container", "server", server.Name, "container", name, "application_id", applicationID, "pull_request_id", pullRequestID)
		if _, err := transport.Run(ctx, []string{"docker rm -f " + e07EscapeShellArg(name)}); err != nil {
			slog.WarnContext(ctx, "could not remove an orphaned preview container", "server", server.Name, "container", name, "error", err)
		}
	}

	return nil
}

// e07Container is the part of one `docker ps --format '{{json .}}'` line that
// the cleanup reads.
type e07Container struct {
	Labels string `json:"Labels"`
	Names  string `json:"Names"`
}

func e07DecodeContainers(output string) []e07Container {
	containers := []e07Container{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var container e07Container
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			continue
		}
		containers = append(containers, container)
	}

	return containers
}

var e07PullRequestLabel = regexp.MustCompile(`coolify\.pullRequestId=(\d+)`)

func e07LabelPullRequestID(labels string) (int32, bool) {
	match := e07PullRequestLabel.FindStringSubmatch(labels)
	if match == nil {
		return 0, false
	}
	value := 0
	for _, char := range match[1] {
		if char < '0' || char > '9' {
			return 0, false
		}
		value = value*10 + int(char-'0')
	}

	return int32(value), true
}

// e07ContainerApplicationID is resolveContainerApplicationId(): the owner UUID
// label, or the Compose project of an older container with only the numeric
// label.
func e07ContainerApplicationID(ctx context.Context, serverID int64, labels string) (int64, bool) {
	uuid := e07LabelValue(labels, "coolify.applicationUuid")
	if uuid == "" && strings.Contains(labels, "coolify.applicationId") {
		uuid = e07LabelValue(labels, "com.docker.compose.project")
		if uuid == "" {
			uuid = e07LabelValue(labels, "com.docker.stack.namespace")
		}
	}
	if uuid == "" {
		return 0, false
	}
	rows, err := db.Select[int64](ctx,
		`select a.id from applications a where a.uuid = ? and (
			(a.destination_type = ? and exists (select 1 from standalone_dockers d where d.id = a.destination_id and d.server_id = ?))
			or (a.destination_type = ? and exists (select 1 from swarm_dockers d where d.id = a.destination_id and d.server_id = ?))
			or a.id in (select application_id from additional_destinations where server_id = ?)
		)`,
		uuid, models.StandaloneDockerMorphName, serverID, models.SwarmDockerMorphName, serverID, serverID)
	if err != nil || len(rows) == 0 {
		return 0, false
	}

	return rows[0], true
}

// e07PreviewExists is ApplicationPreview::withTrashed(): a soft deleted preview
// still owns its containers until DeleteResourceJob removes them.
func e07PreviewExists(ctx context.Context, applicationID int64, pullRequestID int32) (bool, error) {
	rows, err := db.Select[int](ctx, "select count(*) from application_previews where application_id = ? and pull_request_id = ?", applicationID, pullRequestID)
	if err != nil {
		return false, fmt.Errorf("count the previews of application %d: %w", applicationID, err)
	}

	return len(rows) > 0 && rows[0] > 0, nil
}

// e07TeamPays reports whether the team of a server has a paying subscription,
// which the cloud instance requires before it touches a server.
func e07TeamPays(ctx context.Context, teamID int64) bool {
	rows, err := db.Select[int](ctx, "select count(*) from subscriptions where team_id = ? and stripe_invoice_paid = true", teamID)

	return err == nil && len(rows) > 0 && rows[0] > 0
}

// e07LabelValue reads one label of the Docker label string, which is a comma
// separated key=value list.
func e07LabelValue(labels, key string) string {
	for _, part := range strings.Split(labels, ",") {
		name, value, found := strings.Cut(part, "=")
		if found && name == key {
			return value
		}
	}

	return ""
}

// e07EscapeShellArg is escapeshellarg().
func e07EscapeShellArg(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
