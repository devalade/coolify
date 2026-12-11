package profile

import (
	"errors"
	"fmt"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/avatar"
	"app/internal/uploadlimit"
	"app/models"
)

// u19ImageCacheControl is what both avatar controllers send: a picture's URL
// carries its update time, so it never changes under the same address.
const u19ImageCacheControl = "private, max-age=31536000, immutable"

// U19AvatarRequest is the upload form. The type check reads the bytes, not the
// name or the type the browser claims, and SVG is refused.
type U19AvatarRequest struct {
	Avatar *web.Upload `json:"avatar"`
}

func (f *U19AvatarRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Avatar, rule.Required, rule.Image, rule.Mimes("jpg", "jpeg", "png", "webp"), rule.Max(avatar.MaxKilobytes)),
	)
}

// U19UploadAvatar answers POST /profile/avatar: the picture is cropped to a
// square, shrunk to 256 pixels, and stored on the disk the instance picks.
func U19UploadAvatar(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}
	form, err := r.Validate[U19AvatarRequest]()
	if err != nil {
		return web.Fail(err)
	}

	// LimitLivewireUploads: the hourly budget of the user and the free disk space.
	release, err := uploadlimit.ReserveUpload(r.Context(), user.ID, form.Avatar.Size)
	if err != nil {
		var refusal *uploadlimit.Error
		if errors.As(err, &refusal) {
			u19Toast(r, u19ToastError, "The profile picture could not be saved: "+refusal.Message)

			return web.Back()
		}

		return web.Fail(err)
	}
	stored := false
	defer func() { release(stored) }()

	file, err := form.Avatar.Open()
	if err != nil {
		return web.Fail(fmt.Errorf("open the uploaded picture: %w", err))
	}
	defer func() { _ = file.Close() }()
	raw, err := avatar.ReadAll(file, avatar.MaxKilobytes*1024)
	if err != nil {
		return u19AvatarProblem(err)
	}
	picture, err := avatar.Compress(raw)
	if err != nil {
		return u19AvatarProblem(err)
	}

	if err := avatar.Store(r, avatar.ForUser(user), picture); err != nil {
		u19Toast(r, u19ToastError, "The profile picture could not be saved: "+err.Error())

		return web.Back()
	}
	stored = true
	u19Toast(r, u19ToastSuccess, "Profile picture updated.")

	return web.Back()
}

// u19AvatarProblem answers a picture that cannot be used with the message of
// the avatar field.
func u19AvatarProblem(err error) *web.Response {
	switch {
	case errors.Is(err, avatar.ErrTooLarge):
		return web.Invalid("avatar", "The avatar must not be greater than 6000 pixels wide or tall.")
	case errors.Is(err, avatar.ErrUnreadable):
		return web.Invalid("avatar", "The avatar could not be read. Upload a JPG or PNG picture.")
	}

	return web.Fail(err)
}

// U19RemoveAvatar answers DELETE /profile/avatar.
func U19RemoveAvatar(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}

	if err := avatar.Delete(r, avatar.ForUser(user)); err != nil {
		u19Toast(r, u19ToastError, "The profile picture could not be removed: "+err.Error())

		return web.Back()
	}
	u19Toast(r, u19ToastSuccess, "Profile picture removed.")

	return web.Back()
}

// U19Avatar answers GET /profile/avatar with the picture of the signed-in user.
func U19Avatar(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}

	return u19Image(r, avatar.ForUser(user))
}

// U19MemberAvatar answers GET /team/members/{user_id}/avatar: the picture of a
// user who shares a team with the signed-in user.
func U19MemberAvatar(r *web.Request) *web.Response {
	viewer, denied := u19User(r)
	if denied != nil {
		return denied
	}
	id, err := r.PathInt("user_id")
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	if id == viewer.ID {
		return u19Image(r, avatar.ForUser(viewer))
	}

	shared, err := u19ShareTeam(r, viewer.ID, id)
	if err != nil {
		return web.Fail(err)
	}
	if !shared {
		return web.Abort(http.StatusNotFound)
	}
	member, err := model.Query[models.User]().WhereEq("id", id).First(r)
	if db.IsNotFound(err) {
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load user %d: %w", id, err))
	}

	return u19Image(r, avatar.ForUser(&member))
}

// U19TeamAvatar answers GET /team/{team_id}/avatar for a team of the signed-in
// user.
func U19TeamAvatar(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}
	id, err := r.PathInt("team_id")
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}

	member, err := db.Table("team_user").WhereEq("user_id", user.ID).WhereEq("team_id", id).Exists(r)
	if err != nil {
		return web.Fail(fmt.Errorf("check the membership of user %d in team %d: %w", user.ID, id, err))
	}
	if !member {
		return web.Abort(http.StatusNotFound)
	}
	team, err := model.Find[models.Team](r, id)
	if db.IsNotFound(err) {
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load team %d: %w", id, err))
	}

	return u19Image(r, avatar.ForTeam(&team))
}

// u19ShareTeam reports whether two users belong to a common team.
func u19ShareTeam(r *web.Request, viewerID, otherID int64) (bool, error) {
	teamIDs, err := db.Table("team_user").WhereEq("user_id", viewerID).Pluck[int64](r, "team_id")
	if err != nil {
		return false, fmt.Errorf("list the teams of user %d: %w", viewerID, err)
	}
	shared, err := db.Table("team_user").WhereEq("user_id", otherID).WhereIn("team_id", teamIDs).Exists(r)
	if err != nil {
		return false, fmt.Errorf("compare the teams of users %d and %d: %w", viewerID, otherID, err)
	}

	return shared, nil
}

func u19Image(r *web.Request, target avatar.Target) *web.Response {
	contents, found := avatar.Contents(r, target)
	if !found {
		return web.Abort(http.StatusNotFound)
	}

	return web.Text(string(contents)).
		WithHeader("Content-Type", avatar.ContentType).
		WithHeader("Cache-Control", u19ImageCacheControl).
		WithHeader("X-Content-Type-Options", "nosniff")
}
