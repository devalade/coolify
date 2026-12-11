package avatar

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// U27MaxIconPixels is the most pixels (width times height) that a project icon
// may decode to. A 16 megapixel picture takes 64 MB as RGBA; the 6000 pixel
// side limit alone would allow 36 megapixels.
const U27MaxIconPixels = 16_000_000

// U27CompressIcon turns an upload into the project icon to store. Unlike
// Compress it re-encodes every picture, also a small JPEG, so that extra
// segments (APP, COM) and bytes after the image never reach the stored file.
func U27CompressIcon(raw []byte) ([]byte, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") {
		return nil, ErrUnreadable
	}
	if config.Width > MaxDimension || config.Height > MaxDimension || int64(config.Width)*int64(config.Height) > U27MaxIconPixels {
		return nil, ErrTooLarge
	}

	source, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, ErrUnreadable
	}

	return encodeSquare(source)
}

// U27ErrInvalidProjectUUID means the uuid of a project could leave the
// project-icons directory.
var U27ErrInvalidProjectUUID = errors.New("the project UUID is not valid")

var u27ProjectUUIDPattern = regexp.MustCompile(`\A[a-zA-Z0-9_-]+\z`)

// U27ProjectIconPath is where the icon of a project is stored on its disk.
func U27ProjectIconPath(projectUUID string) (string, error) {
	if !u27ProjectUUIDPattern.MatchString(projectUUID) {
		return "", U27ErrInvalidProjectUUID
	}

	return "project-icons/" + projectUUID + "/icon.jpg", nil
}

func u27ProjectIconTarget(project *models.Project) Target {
	return Target{
		ID:          project.ID,
		Path:        project.IconPath,
		StorageType: project.IconStorageType,
		S3StorageID: project.IconS3StorageID,
	}
}

// U27StoreProjectIcon saves contents, an already compressed JPEG, as the icon of
// the project on the disk the instance settings pick, points the project at it,
// and removes the old file when the icon moved to another disk, as
// ProjectIconStorageService::storeProjectContents() does.
func U27StoreProjectIcon(ctx context.Context, project *models.Project, contents []byte) error {
	storedPath, err := U27ProjectIconPath(project.UUID)
	if err != nil {
		return fmt.Errorf("store the project icon: %w", err)
	}
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return fmt.Errorf("load the instance settings: %w", err)
	}

	storageType := "local"
	var s3ID *int64
	if settings.AvatarStorageType == "s3" && settings.AvatarS3StorageID != nil && *settings.AvatarS3StorageID != 0 {
		storageType = "s3"
		s3ID = settings.AvatarS3StorageID
	}
	disk, err := diskFor(ctx, storageType, s3ID)
	if err != nil {
		return err
	}
	if err := disk.put(ctx, storedPath, contents); err != nil {
		return fmt.Errorf("store the project icon: %w", err)
	}

	target := u27ProjectIconTarget(project)
	oldType := valueOr(target.StorageType, "local")
	moved := oldType != storageType || !sameID(target.S3StorageID, s3ID)

	if err := models.F14Update(ctx, project, db.Values{
		"icon_path":          storedPath,
		"icon_storage_type":  storageType,
		"icon_s3_storage_id": s3ID,
		"updated_at":         date.Now(ctx),
	}); err != nil {
		return fmt.Errorf("point project %q at its icon: %w", project.UUID, err)
	}

	if target.Path != nil && *target.Path != "" && moved {
		if old, err := diskFor(ctx, oldType, target.S3StorageID); err == nil {
			// The old copy is already unreachable; a failed delete only leaves a stray file.
			_ = old.delete(ctx, *target.Path)
		}
	}

	return nil
}

// U27StoreImportedProjectIcon stores the icon of a project that a server
// transfer imported, on the disk of the instance settings like an uploaded icon,
// and returns the path and the storage type that the project row keeps. The
// project already exists; the icon is a compressed JPEG.
func U27StoreImportedProjectIcon(ctx context.Context, projectUUID string, contents []byte) (string, string, error) {
	if _, err := U27ProjectIconPath(projectUUID); err != nil {
		return "", "", err
	}
	project, err := model.Query[models.Project]().WhereEq("uuid", projectUUID).First(ctx)
	if err != nil {
		return "", "", fmt.Errorf("find project %q for its icon: %w", projectUUID, err)
	}
	if err := U27StoreProjectIcon(ctx, &project, contents); err != nil {
		return "", "", err
	}
	stored, err := model.Query[models.Project]().WhereEq("uuid", projectUUID).First(ctx)
	if err != nil {
		return "", "", fmt.Errorf("reload project %q after its icon: %w", projectUUID, err)
	}
	if stored.IconPath == nil || stored.IconStorageType == nil {
		return "", "", fmt.Errorf("project %q has no icon after it was stored", projectUUID)
	}

	return *stored.IconPath, *stored.IconStorageType, nil
}

// U27ProjectIconContents returns the stored icon, or false when the project has
// none, its disk is unavailable, or the file is gone.
func U27ProjectIconContents(ctx context.Context, project *models.Project) ([]byte, bool) {
	return Contents(ctx, u27ProjectIconTarget(project))
}

// U27DeleteProjectIcon removes the icon file and clears the columns. A disk that
// is gone does not stop the columns from being cleared.
func U27DeleteProjectIcon(ctx context.Context, project *models.Project) error {
	if project.IconPath != nil && *project.IconPath != "" {
		disk, err := diskFor(ctx, valueOr(project.IconStorageType, "local"), project.IconS3StorageID)
		switch {
		case errors.Is(err, ErrStorageUnavailable):
		case err != nil:
			return err
		default:
			if err := disk.delete(ctx, *project.IconPath); err != nil {
				return fmt.Errorf("delete the project icon: %w", err)
			}
		}
	}

	return models.F14Update(ctx, project, db.Values{
		"icon_path":          nil,
		"icon_storage_type":  nil,
		"icon_s3_storage_id": nil,
		"updated_at":         date.Now(ctx),
	})
}

// U27ProjectIconURLs is project_icon_url() for a list of projects, keyed by the
// uuid of the project: where a browser loads the icon, with the update time in
// the address so that a new icon is fetched again. A project without an icon
// has no entry. It reads the instance settings once and the usable S3 storages
// of all icons in one query, however many icons sit on S3.
func U27ProjectIconURLs(ctx context.Context, projects []models.Project) map[string]string {
	urls := make(map[string]string, len(projects))

	s3IDs := []int64{}
	for _, project := range projects {
		if u27IconOnS3(&project) && !slices.Contains(s3IDs, *project.IconS3StorageID) {
			s3IDs = append(s3IDs, *project.IconS3StorageID)
		}
	}
	cdn := ""
	usable := map[int64]bool{}
	if len(s3IDs) > 0 {
		if settings, err := models.InstanceSettingsFor(ctx); err == nil && settings.ImageCdnURL != nil {
			cdn = strings.TrimRight(strings.TrimSpace(*settings.ImageCdnURL), "/")
		}
		if cdn != "" {
			ids, err := model.Query[models.S3Storage]().
				WhereIn("id", s3IDs).
				WhereEq("team_id", 0).
				WhereEq("is_usable", true).
				Pluck[int64](ctx, "id")
			if err == nil {
				for _, id := range ids {
					usable[id] = true
				}
			}
		}
	}

	for _, project := range projects {
		if project.IconPath == nil || *project.IconPath == "" {
			continue
		}
		version := int64(0)
		if project.UpdatedAt != nil {
			version = project.UpdatedAt.Unix()
		}
		if cdn != "" && u27IconOnS3(&project) && usable[*project.IconS3StorageID] {
			urls[project.UUID] = cdn + "/" + strings.TrimLeft(*project.IconPath, "/") + "?v=" + strconv.FormatInt(version, 10)

			continue
		}
		urls[project.UUID] = "/project/" + project.UUID + "/icon?v=" + strconv.FormatInt(version, 10)
	}

	return urls
}

func u27IconOnS3(project *models.Project) bool {
	return project.IconPath != nil && *project.IconPath != "" &&
		project.IconStorageType != nil && *project.IconStorageType == "s3" &&
		project.IconS3StorageID != nil && *project.IconS3StorageID != 0
}
