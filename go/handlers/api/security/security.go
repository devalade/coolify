// Package security serves the private key endpoints of the REST API.
package security

import (
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/handlers/api/shared"
	"app/internal/audit"
	"app/middleware"
	"app/models"
)

const (
	a01NamePattern        = `^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`
	a01DescriptionPattern = `^[\p{L}\p{M}\p{N}\s\-_.,!?()'"+=*@/&]+$`
)

var (
	a01NameExpression        = regexp.MustCompile(a01NamePattern)
	a01DescriptionExpression = regexp.MustCompile(a01DescriptionPattern)
)

// A01JSONBody answers the 400 body that validateIncomingRequest() sends for a
// malformed JSON body. The router parses the body before a handler runs and
// would answer with its own message, so the routes that call
// validateIncomingRequest() carry this middleware.
type A01JSONBody struct{}

// Handle rewrites a malformed JSON body as the PHP endpoint does and leaves
// every other request untouched.
func (A01JSONBody) Handle(r *web.Request, next web.Next) *web.Response {
	if !r.IsJSON() {
		return next(r)
	}

	if err := r.ParseInput(); err != nil {
		var httpError *web.Error
		if errors.As(err, &httpError) && httpError.Status == http.StatusBadRequest {
			return a01InvalidRequest("Invalid JSON.")
		}

		return web.Fail(err)
	}

	return next(r)
}

// Index answers GET /api/v1/security/keys.
func Index(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}

	keys, err := model.Query[models.PrivateKey]().WhereEq("team_id", teamID).OrderBy("id").Get(r)
	if err != nil {
		return web.Fail(err)
	}

	includeSecret := a01CanReadSensitive(r)
	payload := make([]map[string]any, 0, len(keys))
	for index := range keys {
		payload = append(payload, a01KeyPayload(&keys[index], includeSecret))
	}

	return web.JSON(payload)
}

// Show answers GET /api/v1/security/keys/{uuid}.
func Show(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}

	key, failure := a01Key(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}

	return web.JSON(a01KeyPayload(key, a01CanReadSensitive(r)))
}

// Create answers POST /api/v1/security/keys.
func Create(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return shared.A01Unauthorized()
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return shared.A01Unauthorized()
	}

	body, failure := a01ReadBody(r)
	if failure != nil {
		return failure
	}
	if problems := a01KeyErrors(body, true); len(problems) > 0 {
		return shared.A01ValidationFailed(problems)
	}

	name := a01Text(body["name"])
	if name == "" {
		name = "key-" + strings.ToLower(str.Random(24))
	}
	description := a01Text(body["description"])
	if description == "" {
		description = "Created by Coolify via API"
	}

	privateKey := a01Text(body["private_key"])
	if !strings.HasPrefix(privateKey, "-----BEGIN") {
		if decoded, err := base64.StdEncoding.DecodeString(a01WithoutWhitespace(privateKey)); err == nil {
			privateKey = string(decoded)
		}
	}
	if message := models.PrivateKeyValidationError(privateKey, true); message != "" {
		return shared.A01Message(http.StatusUnprocessableEntity, message)
	}

	fingerprint, err := models.GenerateFingerprint(models.FormatPrivateKey(privateKey))
	if err != nil {
		return shared.A01Message(http.StatusUnprocessableEntity,
			"The private key is invalid. Paste an unencrypted private key, not a public key or a certificate.")
	}
	exists, err := models.FingerprintExists(r.Context(), &fingerprint, nil, &teamID)
	if err != nil {
		return web.Fail(err)
	}
	if exists {
		return shared.A01Message(http.StatusUnprocessableEntity, "Private key already exists.")
	}

	key := models.PrivateKey{
		TeamID:      teamID,
		Name:        name,
		Description: &description,
		PrivateKey:  &crypt.Encrypted[string]{Value: models.FormatPrivateKey(privateKey)},
	}
	if err := model.Create(r, &key); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.private_key.created", map[string]any{
		"team_id":          teamID,
		"private_key_uuid": key.UUID,
		"private_key_name": key.Name,
		"fingerprint":      fingerprint,
	}, "info")

	return web.Created(map[string]string{"uuid": key.UUID})
}

// Update answers PATCH /api/v1/security/keys/{uuid}.
func Update(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}

	body, failure := a01ReadBody(r)
	if failure != nil {
		return failure
	}
	problems := a01KeyErrors(body, false)
	for field := range body {
		if !a01AllowedKeyField(field) {
			problems[field] = append(problems[field], "This field is not allowed.")
		}
	}
	if len(problems) > 0 {
		return shared.A01ValidationFailed(problems)
	}

	key, failure := a01Key(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if failure := a01AuthorizeKeyChange(r, key); failure != nil {
		return failure
	}

	values := db.Values{}
	changed := make([]string, 0, len(a01KeyUpdateFields))
	for _, field := range a01KeyUpdateFields {
		value, present := body[field]
		if !present {
			continue
		}
		values[field] = a01Text(value)
		changed = append(changed, field)
	}
	if err := models.F14Update(r, key, values); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.private_key.updated", map[string]any{
		"team_id":          teamID,
		"private_key_uuid": key.UUID,
		"private_key_name": key.Name,
		"changed_fields":   changed,
	}, "info")

	return web.JSON(map[string]string{"uuid": key.UUID}).WithStatus(http.StatusCreated)
}

// Delete answers DELETE /api/v1/security/keys/{uuid}.
func Delete(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}
	if r.PathValue("uuid") == "" {
		return shared.A01Message(http.StatusUnprocessableEntity, "UUID is required.")
	}

	key, failure := a01Key(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if failure := a01AuthorizeKeyChange(r, key); failure != nil {
		return failure
	}

	inUse, err := a01KeyInUse(r, key.ID)
	if err != nil {
		return web.Fail(err)
	}
	if inUse {
		return web.JSON(map[string]string{
			"message": "Private Key is in use and cannot be deleted.",
			"details": "This private key is currently being used by servers, applications, or Git integrations.",
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	keyUUID, keyName := key.UUID, key.Name
	if err := model.Delete(r, key); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.private_key.deleted", map[string]any{
		"team_id":          teamID,
		"private_key_uuid": keyUUID,
		"private_key_name": keyName,
	}, "info")

	return shared.A01Message(http.StatusOK, "Private Key deleted.")
}

var a01KeyUpdateFields = []string{"name", "description", "private_key"}

// a01AllowedKeyField reports whether a PATCH body may carry this field.
func a01AllowedKeyField(field string) bool {
	for _, allowed := range a01KeyUpdateFields {
		if field == allowed {
			return true
		}
	}

	return false
}

// a01Key loads a private key of the team, or answers 404 for a key that no
// longer exists and for a key of another team.
func a01Key(r *web.Request, teamID int64, uuid string) (*models.PrivateKey, *web.Response) {
	key, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		First(r)
	if db.IsNotFound(err) {
		return nil, shared.A01Message(http.StatusNotFound, "Private Key not found.")
	}
	if err != nil {
		return nil, web.Fail(err)
	}

	return &key, nil
}

// a01AuthorizeKeyChange applies PrivateKeyPolicy::update and ::delete: an
// admin or owner of the team, and for a key of the instance itself only an
// instance admin.
func a01AuthorizeKeyChange(r *web.Request, key *models.PrivateKey) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return shared.A01Unauthorized()
	}

	var member bool
	var err error
	if key.TeamID == models.RootTeamID {
		member, err = user.CanAccessSystemResources(r.Context())
	} else {
		_, err = user.RoleInTeam(r.Context(), key.TeamID)
		if err == nil {
			member, err = user.IsAdminOfTeam(r.Context(), key.TeamID)
		}
	}
	if err != nil {
		return web.Fail(err)
	}
	if !member {
		return shared.A01Unauthorized()
	}

	return nil
}

// a01KeyInUse applies PrivateKey::isInUse().
func a01KeyInUse(r *web.Request, keyID int64) (bool, error) {
	for _, table := range []string{"servers", "s3_storages", "applications", "github_apps", "gitlab_apps", "gitea_apps"} {
		query := db.Table(table).Where("private_key_id", "=", keyID)
		// Server and Application use SoftDeletes, so a deleted one does not hold the key.
		if table == "servers" || table == "applications" {
			query = query.WhereNull("deleted_at")
		}
		exists, err := query.Exists(r)
		if err != nil {
			return false, err
		}
		if exists {
			return true, nil
		}
	}

	return false, nil
}

// a01ReadBody applies validateIncomingRequest() and returns the JSON object.
func a01ReadBody(r *web.Request) (map[string]any, *web.Response) {
	if !r.IsJSON() {
		return nil, a01InvalidRequest("Content-Type must be application/json.")
	}

	body := map[string]any{}
	if err := r.JSONInto(&body); err != nil {
		return nil, a01InvalidRequest("Invalid JSON.")
	}
	if len(body) == 0 {
		return nil, a01InvalidRequest("Empty JSON.")
	}

	return body, nil
}

func a01InvalidRequest(reason string) *web.Response {
	return web.JSON(map[string]string{
		"message": "Invalid request.",
		"error":   reason,
	}).WithStatus(http.StatusBadRequest)
}

// a01KeyErrors applies the rules of SecurityController::create_key and
// ::update_key with the messages ValidationPatterns attaches to them.
func a01KeyErrors(body map[string]any, creating bool) map[string][]string {
	errors := map[string][]string{}

	if value, present := body["name"]; present && value != nil {
		name := a01Text(value)
		if _, ok := value.(string); !ok {
			errors["name"] = append(errors["name"], "The name field must be a string.")
		} else {
			if utf8.RuneCountInString(name) < 3 {
				errors["name"] = append(errors["name"], "The name must be at least 3 characters.")
			}
			if utf8.RuneCountInString(name) > 255 {
				errors["name"] = append(errors["name"], "The name may not be greater than 255 characters.")
			}
			if !a01NameExpression.MatchString(name) {
				errors["name"] = append(errors["name"],
					"The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +")
			}
		}
	}

	if value, present := body["description"]; present && value != nil {
		description := a01Text(value)
		if _, ok := value.(string); !ok {
			errors["description"] = append(errors["description"], "The description field must be a string.")
		} else {
			if utf8.RuneCountInString(description) > 255 {
				errors["description"] = append(errors["description"], "The description may not be greater than 255 characters.")
			}
			if !a01DescriptionExpression.MatchString(description) {
				errors["description"] = append(errors["description"],
					`The description may only contain letters (including Unicode), numbers, spaces, and common punctuation: - _ . , ! ? ( ) ' " + = * / @ &`)
			}
		}
	}

	value, present := body["private_key"]
	if creating {
		if !present || value == nil || a01Text(value) == "" {
			errors["private_key"] = append(errors["private_key"], "This field is required.")
		} else if _, ok := value.(string); !ok {
			errors["private_key"] = append(errors["private_key"], "The private key field must be a string.")
		}
	} else if present && value != nil {
		if _, ok := value.(string); !ok {
			errors["private_key"] = append(errors["private_key"], "The private key field must be a string.")
		}
	}

	return errors
}

// a01KeyPayload is the key as the API sends it. private_key is present only
// when the token may read sensitive data.
func a01KeyPayload(key *models.PrivateKey, includeSecret bool) map[string]any {
	plain := ""
	if key.PrivateKey != nil {
		plain = key.PrivateKey.Value
	}
	info := models.KeyInfo(plain)
	var keyType, keyBits any
	if info != nil {
		keyType = info.Type
		keyBits = info.Bits
	}

	payload := map[string]any{
		"id":             key.ID,
		"uuid":           key.UUID,
		"name":           key.Name,
		"description":    key.Description,
		"fingerprint":    key.Fingerprint,
		"is_git_related": key.IsGitRelated,
		"is_weak":        key.IsWeak(),
		"key_bits":       keyBits,
		"key_type":       keyType,
		"public_key":     key.PublicKey(),
		"team_id":        key.TeamID,
		"created_at":     a01Timestamp(key.CreatedAt),
		"updated_at":     a01Timestamp(key.UpdatedAt),
	}
	if includeSecret {
		payload["private_key"] = plain
	}

	return payload
}

// a01CanReadSensitive reports whether the request carries the read:sensitive
// ability of an admin, which is what ApiSensitiveData records.
func a01CanReadSensitive(r *web.Request) bool {
	flags, ok := middleware.SensitiveFlagsFrom(r.Context())

	return ok && flags.CanReadSensitive
}

// a01Text reads a decoded JSON string, or "" for any other value.
func a01Text(value any) string {
	text, _ := value.(string)

	return text
}

// a01WithoutWhitespace removes the line breaks a base64 key may carry.
func a01WithoutWhitespace(value string) string {
	return strings.Join(strings.Fields(value), "")
}

func a01Timestamp(value *time.Time) any {
	if value == nil {
		return nil
	}

	return *value
}
