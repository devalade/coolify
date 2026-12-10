package serviceui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/services"
	"app/models"
	"app/policies"
)

// U08ResourceProps are the props of the settings page of one container.
type U08ResourceProps struct {
	Project     U08Project     `json:"project"`
	Environment U08Environment `json:"environment"`
	Service     U08Service     `json:"service"`
	Part        U08Part        `json:"part"`
	Domains     []string       `json:"domains"`
}

// U08Resource answers GET .../service/{service}/{stack_service_uuid}, the
// general settings of one compose application or database.
func U08Resource(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	applications, databases, err := u08Parts(r, page.Service)
	if err != nil {
		return web.Fail(err)
	}
	service, err := u08ServiceView(r, page, applications, databases)
	if err != nil {
		return web.Fail(err)
	}
	parts := u08PartViews(page.Project, page.Environment, page.Service, applications, databases)
	part := u08FindPartView(parts, r.PathValue("stack_service_uuid"))
	if part == nil {
		return web.Abort(404)
	}

	domains := []string{}
	application, database, err := u08FindPart(r, page.Service, part.UUID)
	if err != nil {
		return web.Fail(err)
	}
	if application != nil {
		domains = application.FQDNs()
	}
	_ = database

	return inertia.Render("Service/Resource", inertia.Props{
		"project":     u08ProjectView(page.Project),
		"environment": u08EnvironmentView(page.Environment),
		"service":     service,
		"part":        *part,
		"domains":     domains,
	})
}

// u08ApplicationRequest is the settings form of an application container.
type u08ApplicationRequest struct {
	HumanName          string `json:"human_name"`
	Description        string `json:"description"`
	Image              string `json:"image"`
	ExcludeFromStatus  string `json:"exclude_from_status"`
	GzipEnabled        string `json:"is_gzip_enabled"`
	StripprefixEnabled string `json:"is_stripprefix_enabled"`
	LogDrainEnabled    string `json:"is_log_drain_enabled"`
	MaxRestartCount    string `json:"max_restart_count"`
}

// U08ResourceUpdate answers POST .../service/{service}/{stack_service_uuid}:
// store the settings of the container and reparse the stack, as
// Index::submitApplication and Index::submitDatabase do.
func U08ResourceUpdate(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}
	application, database, err := u08FindPart(r, page.Service, r.PathValue("stack_service_uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if application == nil && database == nil {
		return web.Abort(404)
	}

	if application != nil {
		if err := u08UpdateApplication(r, page, application); err != nil {
			return err
		}
	} else if err := u08UpdateDatabase(r, page, database); err != nil {
		return err
	}
	u08FlashToast(r, "success", "Service saved.")

	return web.Redirect(u08PartHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, r.PathValue("stack_service_uuid")))
}

func u08UpdateApplication(r *web.Request, page *u08Page, application *models.ServiceApplication) *web.Response {
	if err := auth.Authorize(r.Context(), policies.UpdateServiceApplication(application)); err != nil {
		return web.Fail(err)
	}
	var form u08ApplicationRequest
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	image := strings.TrimSpace(form.Image)
	if image == "" && application.Image != nil && strings.TrimSpace(*application.Image) != "" {
		return u08Invalid("image", "The image field is required.")
	}
	maxRestart, err := u08ParseInt32(form.MaxRestartCount)
	if err != nil || maxRestart < 0 {
		return u08Invalid("max_restart_count", "The max restart count must be an integer of at least 0.")
	}

	values := db.Values{
		"human_name":             u08NilString(strings.TrimSpace(form.HumanName)),
		"description":            u08NilString(strings.TrimSpace(form.Description)),
		"exclude_from_status":    u08Bool(form.ExcludeFromStatus),
		"is_gzip_enabled":        u08Bool(form.GzipEnabled),
		"is_stripprefix_enabled": u08Bool(form.StripprefixEnabled),
		"is_log_drain_enabled":   u08Bool(form.LogDrainEnabled),
		"max_restart_count":      maxRestart,
	}
	if image != "" {
		values["image"] = image
	}
	if int32(maxRestart) != application.MaxRestartCount {
		values["restart_limit_reached"] = false
	}
	if err := model.Update(r.Context(), application, values); err != nil {
		return web.Fail(fmt.Errorf("save service application %s: %w", application.UUID, err))
	}
	var imageValue *string
	if image != "" {
		imageValue = &image
	}
	if err := services.U08SyncPartImage(r.Context(), page.Service, application.Name, imageValue); err != nil {
		return web.Fail(err)
	}

	return nil
}

func u08UpdateDatabase(r *web.Request, page *u08Page, database *models.ServiceDatabase) *web.Response {
	if err := auth.Authorize(r.Context(), policies.UpdateServiceDatabase(database)); err != nil {
		return web.Fail(err)
	}
	var form struct {
		HumanName         string `json:"human_name"`
		Description       string `json:"description"`
		Image             string `json:"image"`
		ExcludeFromStatus string `json:"exclude_from_status"`
		LogDrainEnabled   string `json:"is_log_drain_enabled"`
		PublicPort        string `json:"public_port"`
		PublicPortTimeout string `json:"public_port_timeout"`
		IsPublic          string `json:"is_public"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	image := strings.TrimSpace(form.Image)
	if image == "" && database.Image != nil && strings.TrimSpace(*database.Image) != "" {
		return u08Invalid("image", "The image field is required.")
	}
	isPublic := u08Bool(form.IsPublic)
	publicPort := int64(0)
	if strings.TrimSpace(form.PublicPort) != "" {
		parsed, err := strconv.ParseInt(strings.TrimSpace(form.PublicPort), 10, 32)
		if err != nil || parsed < 1 || parsed > 65535 {
			return u08Invalid("public_port", "The public port must be between 1 and 65535.")
		}
		publicPort = parsed
	}
	if isPublic && publicPort == 0 {
		return u08Invalid("public_port", "The public port is required.")
	}
	timeout := int64(0)
	if strings.TrimSpace(form.PublicPortTimeout) != "" {
		parsed, err := strconv.ParseInt(strings.TrimSpace(form.PublicPortTimeout), 10, 32)
		if err != nil || parsed < 1 {
			return u08Invalid("public_port_timeout", "The public port timeout must be at least 1.")
		}
		timeout = parsed
	}

	values := db.Values{
		"human_name":           u08NilString(strings.TrimSpace(form.HumanName)),
		"description":          u08NilString(strings.TrimSpace(form.Description)),
		"exclude_from_status":  u08Bool(form.ExcludeFromStatus),
		"is_log_drain_enabled": u08Bool(form.LogDrainEnabled),
		"is_public":            isPublic,
	}
	if image != "" {
		values["image"] = image
	}
	if publicPort > 0 {
		values["public_port"] = int32(publicPort)
	} else {
		values["public_port"] = nil
	}
	if timeout > 0 {
		values["public_port_timeout"] = int32(timeout)
	} else {
		values["public_port_timeout"] = nil
	}
	if err := model.Update(r.Context(), database, values); err != nil {
		return web.Fail(fmt.Errorf("save service database %s: %w", database.UUID, err))
	}
	var imageValue *string
	if image != "" {
		imageValue = &image
	}
	if err := services.U08SyncPartImage(r.Context(), page.Service, database.Name, imageValue); err != nil {
		return web.Fail(err)
	}

	return nil
}

// U08ResourceDelete answers POST .../service/{service}/{stack_service_uuid}/delete:
// remove the container row. The container itself is removed by Docker compose
// when the stack starts again, as the PHP delete does.
func U08ResourceDelete(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	application, database, err := u08FindPart(r, page.Service, r.PathValue("stack_service_uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if application == nil && database == nil {
		return web.Abort(404)
	}
	var form struct {
		ConfirmName string `json:"confirm_name"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	expected := ""
	if application != nil {
		expected = application.Name
	} else {
		expected = database.Name
	}
	if strings.TrimSpace(form.ConfirmName) != expected {
		u08FlashToast(r, "error", "The container name does not match.")

		return web.Back()
	}

	if application != nil {
		if err := auth.Authorize(r.Context(), policies.DeleteServiceApplication(application)); err != nil {
			return web.Fail(err)
		}
		if err := model.Delete(r.Context(), application); err != nil {
			return web.Fail(fmt.Errorf("delete service application %s: %w", application.UUID, err))
		}
		u08FlashToast(r, "success", "Application deleted.")
	} else {
		if err := auth.Authorize(r.Context(), policies.DeleteServiceDatabase(database)); err != nil {
			return web.Fail(err)
		}
		if err := model.Delete(r.Context(), database); err != nil {
			return web.Fail(fmt.Errorf("delete service database %s: %w", database.UUID, err))
		}
		u08FlashToast(r, "success", "Database deleted.")
	}

	return web.Redirect(u08ServiceHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID))
}

// U08ResourceConvert answers POST .../service/{service}/{stack_service_uuid}/convert:
// turn an application into a database or the other way around.
func U08ResourceConvert(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}
	application, database, err := u08FindPart(r, page.Service, r.PathValue("stack_service_uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if application == nil && database == nil {
		return web.Abort(404)
	}

	if application != nil {
		if err := auth.Authorize(r.Context(), policies.UpdateServiceApplication(application)); err != nil {
			return web.Fail(err)
		}
		exists, err := model.Query[models.ServiceDatabase]().
			WhereEq("service_id", page.Service.ID).
			WhereEq("name", application.Name).
			WhereNull("deleted_at").
			Exists(r)
		if err != nil {
			return web.Fail(fmt.Errorf("check the name of %s: %w", application.Name, err))
		}
		if exists {
			u08FlashToast(r, "error", "A database with this name already exists.")

			return web.Back()
		}
		converted := models.ServiceDatabase{
			Name:              application.Name,
			HumanName:         application.HumanName,
			Description:       application.Description,
			ExcludeFromStatus: application.ExcludeFromStatus,
			IsLogDrainEnabled: application.IsLogDrainEnabled,
			Image:             application.Image,
			ServiceID:         page.Service.ID,
			IsMigrated:        true,
		}
		err = db.Transaction(r, func(ctx context.Context) error {
			if err := model.Create(ctx, &converted); err != nil {
				return err
			}

			return model.Delete(ctx, application)
		})
		if err != nil {
			return web.Fail(fmt.Errorf("convert service application %s: %w", application.UUID, err))
		}
		u08FlashToast(r, "success", "Converted to a database.")
	} else {
		if err := auth.Authorize(r.Context(), policies.UpdateServiceDatabase(database)); err != nil {
			return web.Fail(err)
		}
		exists, err := model.Query[models.ServiceApplication]().
			WhereEq("service_id", page.Service.ID).
			WhereEq("name", database.Name).
			WhereNull("deleted_at").
			Exists(r)
		if err != nil {
			return web.Fail(fmt.Errorf("check the name of %s: %w", database.Name, err))
		}
		if exists {
			u08FlashToast(r, "error", "An application with this name already exists.")

			return web.Back()
		}
		converted := models.ServiceApplication{
			Name:              database.Name,
			HumanName:         database.HumanName,
			Description:       database.Description,
			ExcludeFromStatus: database.ExcludeFromStatus,
			IsLogDrainEnabled: database.IsLogDrainEnabled,
			Image:             database.Image,
			ServiceID:         page.Service.ID,
			IsMigrated:        true,
		}
		err = db.Transaction(r, func(ctx context.Context) error {
			if err := model.Create(ctx, &converted); err != nil {
				return err
			}

			return model.Delete(ctx, database)
		})
		if err != nil {
			return web.Fail(fmt.Errorf("convert service database %s: %w", database.UUID, err))
		}
		u08FlashToast(r, "success", "Converted to an application.")
	}

	return web.Redirect(u08ServiceHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID))
}

func u08FindPartView(parts []U08Part, uuid string) *U08Part {
	for index := range parts {
		if parts[index].UUID == uuid {
			return &parts[index]
		}
	}

	return nil
}

func u08ParseInt32(value string) (int32, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0, nil
	}
	parsed, err := strconv.ParseInt(trimmed, 10, 32)
	if err != nil {
		return 0, err
	}

	return int32(parsed), nil
}
