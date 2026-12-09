package cloudproviders

import (
	"net/http"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

const (
	a18ScriptNotFoundMessage = "Cloud-init script not found."
	a18ScriptDeletedMessage  = "Cloud-init script deleted."
)

// a18ScriptFields are the fields a cloud-init script payload may carry.
var a18ScriptFields = map[string]bool{
	"name":   true,
	"script": true,
}

// InitScriptsIndex answers GET /api/v1/cloud-init-scripts.
func InitScriptsIndex(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}
	if failure := a18RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	scripts, err := model.Query[models.CloudInitScript]().
		WhereEq("team_id", teamID).
		Latest("created_at").
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	payloads := make([]map[string]any, 0, len(scripts))
	for _, script := range scripts {
		payloads = append(payloads, a18ScriptPayload(script, a18Sensitive(r, teamID)))
	}

	return web.JSON(payloads)
}

// InitScriptsShow answers GET /api/v1/cloud-init-scripts/{uuid}.
func InitScriptsShow(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}

	script, found, err := a18ScriptByUUID(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound(a18ScriptNotFoundMessage)
	}
	if failure := a18RequireAdmin(r, script.TeamID); failure != nil {
		return failure
	}

	return web.JSON(a18ScriptPayload(script, a18Sensitive(r, script.TeamID)))
}

// InitScriptsStore answers POST /api/v1/cloud-init-scripts.
func InitScriptsStore(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}
	if failure := a18RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	input, bad := a18Body(r)
	if bad != nil {
		return bad
	}
	if errors := a18ScriptCreateErrors(input); !errors.empty() {
		return errors.response()
	}

	name, _ := a18StringValue(input, "name")
	scriptText, _ := a18StringValue(input, "script")
	script := models.CloudInitScript{
		TeamID: teamID,
		Name:   name,
		Script: crypt.Encrypted[string]{Value: scriptText},
	}
	if err := model.Create(r, &script); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.cloud_init_script.created", map[string]any{
		"team_id":                teamID,
		"cloud_init_script_uuid": script.UUID,
		"cloud_init_script_name": script.Name,
	}, "info")

	return web.JSON(a18ScriptPayload(script, a18Sensitive(r, teamID))).WithStatus(http.StatusCreated)
}

// InitScriptsUpdate answers PATCH /api/v1/cloud-init-scripts/{uuid}.
func InitScriptsUpdate(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}

	input, bad := a18Body(r)
	if bad != nil {
		return bad
	}

	script, found, err := a18ScriptByUUID(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound(a18ScriptNotFoundMessage)
	}
	if failure := a18RequireAdmin(r, script.TeamID); failure != nil {
		return failure
	}

	if errors := a18ScriptUpdateErrors(input); !errors.empty() {
		return errors.response()
	}

	values := db.Values{}
	changed := make([]string, 0, 2)
	for _, field := range []string{"name", "script"} {
		raw, present := input[field]
		if !present {
			continue
		}
		text, _ := raw.(string)
		if field == "script" {
			values[field] = crypt.Encrypted[string]{Value: text}
		} else {
			values[field] = text
		}
		changed = append(changed, field)
	}
	if len(values) > 0 {
		if err := model.Update(r, &script, values); err != nil {
			return web.Fail(err)
		}
	}

	audit.LogRequest(r, "api.cloud_init_script.updated", map[string]any{
		"team_id":                teamID,
		"cloud_init_script_uuid": script.UUID,
		"cloud_init_script_name": script.Name,
		"changed_fields":         changed,
	}, "info")

	fresh, err := model.Find[models.CloudInitScript](r.Context(), script.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a18ScriptPayload(fresh, a18Sensitive(r, fresh.TeamID)))
}

// InitScriptsDestroy answers DELETE /api/v1/cloud-init-scripts/{uuid}.
func InitScriptsDestroy(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}

	script, found, err := a18ScriptByUUID(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound(a18ScriptNotFoundMessage)
	}
	if failure := a18RequireAdmin(r, script.TeamID); failure != nil {
		return failure
	}

	uuid, name := script.UUID, script.Name
	if err := model.Delete(r, &script); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.cloud_init_script.deleted", map[string]any{
		"team_id":                teamID,
		"cloud_init_script_uuid": uuid,
		"cloud_init_script_name": name,
	}, "info")

	return web.JSON(map[string]string{"message": a18ScriptDeletedMessage})
}

// a18ScriptByUUID loads the cloud-init script of the path within the token's
// team.
func a18ScriptByUUID(r *web.Request, teamID int64) (models.CloudInitScript, bool, error) {
	uuid := r.PathValue("uuid")
	if uuid == "" {
		return models.CloudInitScript{}, false, nil
	}

	script, err := model.Query[models.CloudInitScript]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		First(r)
	if db.IsNotFound(err) {
		return models.CloudInitScript{}, false, nil
	}
	if err != nil {
		return models.CloudInitScript{}, false, err
	}

	return script, true, nil
}

// a18ScriptPayload serializes a script without its id and team, and with the
// script itself only when the token may read sensitive data.
func a18ScriptPayload(script models.CloudInitScript, reveal bool) map[string]any {
	payload := a18Models(script, reveal)
	delete(payload, "id")
	delete(payload, "team_id")

	return payload
}

func a18ScriptCreateErrors(input map[string]any) a18Errors {
	errors := a18Errors{}

	if !a18Filled(input, "name") {
		a18Required(errors, "name")
	} else if name, isText := a18StringValue(input, "name"); !isText {
		a18MustBeString(errors, "name")
	} else if len([]rune(name)) > 255 {
		a18MustNotExceedCharacters(errors, "name", 255)
	}

	if !a18Filled(input, "script") {
		a18Required(errors, "script")
	} else if text, isText := a18StringValue(input, "script"); !isText {
		a18MustBeString(errors, "script")
	} else {
		a18CheckCloudInit(errors, "script", text)
	}

	for field := range input {
		if !a18ScriptFields[field] {
			errors.add(field, "This field is not allowed.")
		}
	}

	return errors
}

func a18ScriptUpdateErrors(input map[string]any) a18Errors {
	errors := a18Errors{}

	if raw, present := input["name"]; present {
		if name, isText := raw.(string); !isText {
			a18MustBeString(errors, "name")
		} else if len([]rune(name)) > 255 {
			a18MustNotExceedCharacters(errors, "name", 255)
		}
	}

	if raw, present := input["script"]; present {
		if text, isText := raw.(string); !isText {
			a18MustBeString(errors, "script")
		} else {
			a18CheckCloudInit(errors, "script", text)
		}
	}

	for field := range input {
		if !a18ScriptFields[field] {
			errors.add(field, "This field is not allowed.")
		}
	}

	return errors
}
