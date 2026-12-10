package servers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/model"

	"app/internal/servertransfer"
	"app/models"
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
	return servertransfer.ImportOptions{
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

		return claimer.Claim(ctx, &server)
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
