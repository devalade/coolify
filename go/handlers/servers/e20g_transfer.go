package servers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/netpolicy"
	"app/internal/servertransfer"
	"app/jobs"
	"app/models"
	"app/notifications"
)

// e20gProjectUUIDPattern is the rule of ProjectIconStorageService: the UUID is
// a path segment, so it must not leave the project-icons directory.
var e20gProjectUUIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// e20gServerClaimer is the part of the E-20e claimer that an import uses. The
// claimer also marks a server as transferred away, which an import does not
// need.
type e20gServerClaimer interface {
	Claim(ctx context.Context, server *models.Server) (map[string]any, error)
}

// e20gImportOptions are the import choices of the API request, with the
// claim and the icon storage that PHP resolves from the container. Without a
// claim the source instance fails the transfer, and without the icon storage a
// project icon of the bundle is lost.
func e20gImportOptions(ctx context.Context, teamID int64, input map[string]any, instanceURL, instanceVersion string) servertransfer.ImportOptions {
	policy := netpolicy.Load(ctx)
	trusted, addresses := e20gSplitAllowlist(policy.Allowlist)

	return servertransfer.ImportOptions{
		// The PHP bundle rule is built without allowPrivateNetworks: a private backup endpoint needs the allowlist.
		AllowLocalhost:   policy.AllowLocalhost,
		TrustedHosts:     trusted,
		AllowedAddresses: addresses,
		TeamID:           teamID,
		DryRun:           a04TruthyInput(input, "dry_run"),
		PreserveUUIDs:    a06BooleanValue(input, "preserve_uuids", true),
		AdoptMode:        a06BooleanValue(input, "adopt_mode", true),
		InstanceURL:      instanceURL,
		InstanceVersion:  instanceVersion,
		StoreProjectIcon: e20gStoreProjectIcon,
		Claim:            e20gClaimForTeam(teamID),
	}
}

// e20gSplitAllowlist separates the host names of the instance allowlist from its addresses and CIDR ranges.
func e20gSplitAllowlist(allowlist []string) (hosts, addresses []string) {
	for _, entry := range allowlist {
		if strings.Contains(entry, "/") || net.ParseIP(entry) != nil {
			addresses = append(addresses, entry)

			continue
		}
		hosts = append(hosts, entry)
	}

	return hosts, addresses
}

// e20gClaimForTeam takes management of the imported server of a team, as the
// PHP importer does after the import transaction commits.
func e20gClaimForTeam(teamID int64) func(ctx context.Context, serverUUID string) (map[string]any, error) {
	return func(ctx context.Context, serverUUID string) (map[string]any, error) {
		claimer, ok := servertransfer.DefaultTransferMarker.(e20gServerClaimer)
		if !ok {
			return nil, errors.New("the transfer claimer is not configured on this instance")
		}
		server, err := model.Query[models.Server]().
			WhereEq("uuid", serverUUID).
			WhereEq("team_id", teamID).
			First(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the imported server %s: %w", serverUUID, err)
		}

		claim, err := claimer.Claim(ctx, &server)
		if err != nil {
			return nil, err
		}
		if err := e20fAfterClaim(ctx, &server); err != nil {
			return nil, err
		}

		return claim, nil
	}
}

// e20fQueueValidation and e20fFinishChecklist are replaced by a test, which has no queue and no database.
var (
	e20fQueueValidation = func(ctx context.Context, server *models.Server) error {
		_, err := queue.Dispatch(ctx, jobs.ValidateAndInstallServer{Server: *server})

		return err
	}
	e20fFinishChecklist = e20fStartFinishChecklist
)

// e20fAfterClaim is what the PHP importer does once it manages the server: the same check as the Validate button, which
// fills the facts of the host, then the finish checklist. A running proxy and Docker are kept as they are.
func e20fAfterClaim(ctx context.Context, server *models.Server) error {
	if err := e20fQueueValidation(ctx, server); err != nil {
		return fmt.Errorf("queue the validation of server %s: %w", server.UUID, err)
	}
	e20fFinishChecklist(ctx, server.ID)

	return nil
}

// e20fStartFinishChecklist starts the steps that finish the transfer on this instance, and sends the team one
// notification that points to them. A failure here never fails the import: the server is imported and claimed already.
func e20fStartFinishChecklist(ctx context.Context, serverID int64) {
	server, err := model.Find[models.Server](ctx, serverID)
	if err != nil {
		slog.WarnContext(ctx, "could not start the transfer finish checklist", "server_id", serverID, "error", err)

		return
	}
	items, err := servertransfer.E20eChecklistFactory(ctx).Start(ctx, &server)
	if err != nil {
		slog.WarnContext(ctx, "could not start the transfer finish checklist", "server_uuid", server.UUID, "error", err)

		return
	}
	team, err := model.Find[models.Team](ctx, server.TeamID)
	if err != nil {
		slog.WarnContext(ctx, "could not tell the team about the transfer finish checklist", "server_uuid", server.UUID, "error", err)

		return
	}
	message := fmt.Sprintf("Server '%s' was transferred to this instance. Open the server to finish the transfer: %d steps to check.", server.Name, len(items))
	if err := notifications.Send(ctx, &team, notifications.GeneralNotification{Message: message, Success: false, AppURL: laravelconfig.From(ctx).App.URL}); err != nil {
		slog.WarnContext(ctx, "could not tell the team about the transfer finish checklist", "server_uuid", server.UUID, "error", err)
	}
}

// e20gStoreProjectIcon stores an imported icon in the icon storage of this
// instance, as ProjectIconStorageService::storeProjectContents does. The icon
// is already a compressed JPEG.
func e20gStoreProjectIcon(ctx context.Context, projectUUID string, contents []byte) (string, string, error) {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return "", "", fmt.Errorf("load the instance settings: %w", err)
	}
	if settings != nil && settings.AvatarStorageType == "s3" && settings.AvatarS3StorageID != nil {
		return "", "", errors.New("this instance stores project icons on S3, which an import does not copy")
	}

	return e20gWriteProjectIcon(laravelconfig.From(ctx).App.StoragePath("app", "images"), projectUUID, contents)
}

// e20gWriteProjectIcon writes the icon below a storage root and returns the
// path of the project column and its storage type.
func e20gWriteProjectIcon(root, projectUUID string, contents []byte) (string, string, error) {
	if !e20gProjectUUIDPattern.MatchString(projectUUID) {
		return "", "", errors.New("the project UUID is not valid")
	}
	path := filepath.Join("project-icons", projectUUID, "icon.jpg")
	fullPath := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return "", "", fmt.Errorf("create the icon directory of project %s: %w", projectUUID, err)
	}
	if err := os.WriteFile(fullPath, contents, 0o644); err != nil {
		return "", "", fmt.Errorf("write the icon of project %s: %w", projectUUID, err)
	}

	return filepath.ToSlash(path), "local", nil
}
