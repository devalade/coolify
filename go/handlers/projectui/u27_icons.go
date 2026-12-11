package projectui

// U-27: the project icon. The icon is a JPEG of at most 256 pixels on the
// "images" disk or on the S3 storage the instance picks. It is read through
// the team's session, written by users who may update the project, and always
// re-encoded, so no EXIF data and no vector or script content reaches the disk.

import (
	"errors"
	"fmt"
	"net/http"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/avatar"
	"app/internal/uploadlimit"
	"app/models"
)

const (
	// u27IconCacheControl is what ProjectIconController sends: the address
	// carries the update time of the project, so one address never changes.
	u27IconCacheControl = "private, max-age=31536000, immutable"

	// u27ConcurrentDecodes bounds the pictures decoded at once. A 16 megapixel
	// picture takes about 64 MB when decoded.
	u27ConcurrentDecodes = 2
)

var u27Decoding = make(chan struct{}, u27ConcurrentDecodes)

// U27IconRequest is the upload form. The type check reads the bytes, not the
// name or the type the browser claims, and SVG is refused.
type U27IconRequest struct {
	Icon *web.Upload `json:"icon"`
}

func (f *U27IconRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Icon, rule.Required, rule.Image, rule.Mimes("jpg", "jpeg", "png", "webp"), rule.Max(avatar.MaxKilobytes)),
	)
}

// U27IconShow answers GET /project/{project_uuid}/icon with the icon of a
// project of the session team.
func U27IconShow(r *web.Request) *web.Response {
	project, failure := u03ProjectFromRoute(r)
	if failure != nil {
		return failure
	}

	contents, found := avatar.U27ProjectIconContents(r, project)
	if !found || !u27IsJPEG(contents) {
		return web.Abort(http.StatusNotFound)
	}

	return web.Text(string(contents)).
		WithHeader("Content-Type", avatar.ContentType).
		WithHeader("Cache-Control", u27IconCacheControl).
		WithHeader("X-Content-Type-Options", "nosniff")
}

// u27IsJPEG reports whether the bytes start like a JPEG, so a file that was
// swapped for something else on the disk is never served under the icon address.
func u27IsJPEG(contents []byte) bool {
	return len(contents) > 3 && contents[0] == 0xFF && contents[1] == 0xD8 && contents[2] == 0xFF
}

// U27IconStore answers POST /project/{project_uuid}/icon: the picture is
// cropped to a square, shrunk to 256 pixels, and stored.
func U27IconStore(r *web.Request) *web.Response {
	project, failure := u03ProjectFromRoute(r)
	if failure != nil {
		return failure
	}
	if failure := u03AuthorizeProjectUpdate(r, project); failure != nil {
		return failure
	}
	form, err := r.Validate[U27IconRequest]()
	if err != nil {
		return web.Fail(err)
	}

	// LimitLivewireUploads: the hourly budget of the user and the free disk space.
	release, err := uploadlimit.ReserveUpload(r.Context(), u03User(r).ID, form.Icon.Size)
	if err != nil {
		var refusal *uploadlimit.Error
		if errors.As(err, &refusal) {
			u03FlashToast(r, "error", "The project icon could not be saved: "+refusal.Message)

			return web.Redirect(u03ProjectHref(project.UUID) + "/edit")
		}

		return web.Fail(err)
	}
	stored := false
	defer func() { release(stored) }()

	file, err := form.Icon.Open()
	if err != nil {
		return web.Fail(fmt.Errorf("open the uploaded icon: %w", err))
	}
	defer func() { _ = file.Close() }()
	raw, err := avatar.ReadAll(file, avatar.MaxKilobytes*1024)
	if err != nil {
		return u27IconProblem(err)
	}

	select {
	case u27Decoding <- struct{}{}:
	case <-r.Done():
		return web.Abort(http.StatusServiceUnavailable)
	}
	picture, err := avatar.U27CompressIcon(raw)
	<-u27Decoding
	if err != nil {
		return u27IconProblem(err)
	}

	if err := avatar.U27StoreProjectIcon(r, project, picture); err != nil {
		u03FlashToast(r, "error", "The project icon could not be saved: "+err.Error())

		return web.Redirect(u03ProjectHref(project.UUID) + "/edit")
	}
	stored = true
	u03FlashToast(r, "success", "Project icon updated.")

	return web.Redirect(u03ProjectHref(project.UUID) + "/edit")
}

// u27IconProblem answers a picture that cannot be used with the message of the
// icon field.
func u27IconProblem(err error) *web.Response {
	switch {
	case errors.Is(err, avatar.ErrTooLarge):
		return web.Invalid("icon", "The icon must not be greater than 6000 pixels wide or tall, or 16 megapixels.")
	case errors.Is(err, avatar.ErrUnreadable):
		return web.Invalid("icon", "The icon could not be read. Upload a JPG or PNG picture.")
	}

	return web.Fail(err)
}

// U27IconDestroy answers DELETE /project/{project_uuid}/icon.
func U27IconDestroy(r *web.Request) *web.Response {
	project, failure := u03ProjectFromRoute(r)
	if failure != nil {
		return failure
	}
	if failure := u03AuthorizeProjectUpdate(r, project); failure != nil {
		return failure
	}

	if err := avatar.U27DeleteProjectIcon(r, project); err != nil {
		u03FlashToast(r, "error", "The project icon could not be removed: "+err.Error())

		return web.Redirect(u03ProjectHref(project.UUID) + "/edit")
	}
	u03FlashToast(r, "success", "Project icon removed.")

	return web.Redirect(u03ProjectHref(project.UUID) + "/edit")
}

// u27IconURL is the address of the icon of a project for a page, or nil. icons
// comes from avatar.U27ProjectIconURLs.
func u27IconURL(icons map[string]string, project *models.Project) *string {
	address, ok := icons[project.UUID]
	if !ok {
		return nil
	}

	return &address
}
