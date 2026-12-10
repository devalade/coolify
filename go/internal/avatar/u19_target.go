package avatar

import (
	"context"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// ForUser is the picture of a user. A row with id 0, the root user, is written
// through models.F14Update.
func ForUser(user *models.User) Target {
	return Target{
		Kind:        KindUser,
		ID:          user.ID,
		Path:        user.AvatarPath,
		StorageType: user.AvatarStorageType,
		S3StorageID: user.AvatarS3StorageID,
		Update: func(ctx context.Context, values db.Values) error {
			return models.F14Update(ctx, user, values)
		},
	}
}

// ForTeam is the picture of a team, written the same way.
func ForTeam(team *models.Team) Target {
	return Target{
		Kind:        KindTeam,
		ID:          team.ID,
		Path:        team.AvatarPath,
		StorageType: team.AvatarStorageType,
		S3StorageID: team.AvatarS3StorageID,
		Update: func(ctx context.Context, values db.Values) error {
			return models.F14Update(ctx, team, values)
		},
	}
}

// CDNURL is s3_image_url(): the public address of a picture on an S3 storage
// when the instance has an image CDN, or an empty string. Without a CDN the
// caller serves the picture through its own route.
func CDNURL(ctx context.Context, storageType *string, s3ID *int64, path *string, version int64) string {
	if storageType == nil || *storageType != "s3" || s3ID == nil || *s3ID == 0 || path == nil || *path == "" {
		return ""
	}
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil || settings.ImageCdnURL == nil || strings.TrimSpace(*settings.ImageCdnURL) == "" {
		return ""
	}
	usable, err := model.Query[models.S3Storage]().
		WhereEq("id", *s3ID).
		WhereEq("team_id", 0).
		WhereEq("is_usable", true).
		Exists(ctx)
	if err != nil || !usable {
		return ""
	}

	return strings.TrimRight(*settings.ImageCdnURL, "/") + "/" + strings.TrimLeft(*path, "/") + "?v=" + strconv.FormatInt(version, 10)
}

// UserURL is profile_avatar_url(): where a browser loads the picture of user,
// or an empty string when the user has none. viewerID is the signed-in user, so
// the picture of another member goes through the team member route.
func UserURL(ctx context.Context, user *models.User, viewerID int64) string {
	if user.AvatarPath == nil || *user.AvatarPath == "" {
		return ""
	}
	version := int64(0)
	if user.UpdatedAt != nil {
		version = user.UpdatedAt.Unix()
	}
	if direct := CDNURL(ctx, user.AvatarStorageType, user.AvatarS3StorageID, user.AvatarPath, version); direct != "" {
		return direct
	}
	if user.ID != viewerID {
		return "/team/members/" + strconv.FormatInt(user.ID, 10) + "/avatar?v=" + strconv.FormatInt(version, 10)
	}

	return "/profile/avatar?v=" + strconv.FormatInt(version, 10)
}
