package security

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/rate"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/jobs"
	"app/models"
	"app/policies"
)

// u17UsageLimit is how many "Used by" rows the editor shows, as
// Security\PrivateKey\Show::USAGE_LIMIT.
const u17UsageLimit = 20

// u17RotationTTL is how long the rotation result stays readable, as
// RotatePrivateKeyJob::RESULT_TTL_SECONDS.
const u17RotationTTL = 24 * time.Hour

// u17RotatedNamePattern strips the date suffix of an earlier rotation, so a
// second rotation does not stack suffixes.
var u17RotatedNamePattern = regexp.MustCompile(`( \(rotated \d{4}-\d{2}-\d{2}\))+$`)

// U17PrivateKeyUsage is one row of the "Used by" list.
type U17PrivateKeyUsage struct {
	Type string  `json:"type"`
	Name string  `json:"name"`
	URL  *string `json:"url"`
}

// U17RotationServer is one server row of the rotation result.
type U17RotationServer struct {
	Name        string `json:"name"`
	Status      string `json:"status"`
	Message     string `json:"message"`
	Reachable   bool   `json:"reachable"`
	Transferred bool   `json:"transferred"`
}

// U17Rotation is the state of the last rotation of a key.
type U17Rotation struct {
	Running      bool                `json:"running"`
	Status       string              `json:"status"`
	Error        string              `json:"error"`
	NewKeyName   string              `json:"newKeyName"`
	HasServers   bool                `json:"hasServers"`
	Rows         []U17RotationServer `json:"rows"`
	UsedByOthers bool                `json:"usedByOthers"`
}

// U17PrivateKey is one row of the private key list, with everything its editor
// shows.
type U17PrivateKey struct {
	UUID         string               `json:"uuid"`
	Name         string               `json:"name"`
	Description  *string              `json:"description"`
	IsGitRelated bool                 `json:"isGitRelated"`
	PublicKey    string               `json:"publicKey"`
	Fingerprint  *string              `json:"fingerprint"`
	KeyType      string               `json:"keyType"`
	KeyBits      int                  `json:"keyBits"`
	IsWeak       bool                 `json:"isWeak"`
	IsInUse      bool                 `json:"isInUse"`
	CanView      bool                 `json:"canView"`
	CanUpdate    bool                 `json:"canUpdate"`
	CanDelete    bool                 `json:"canDelete"`
	UsageCounts  map[string]int       `json:"usageCounts"`
	UsageRows    []U17PrivateKeyUsage `json:"usageRows"`
	UsageMatches int                  `json:"usageMatches"`
	Rotation     U17Rotation          `json:"rotation"`
}

// U17PrivateKeyPage is the props of the private keys page.
type U17PrivateKeyPage struct {
	Keys         []U17PrivateKey  `json:"keys"`
	CanCreate    bool             `json:"canCreate"`
	KeyTypes     []U17ScopeOption `json:"keyTypes"`
	SkipPassword bool             `json:"skipPassword"`
}

// U17GenerateKeyRequest is the generated-key form.
type U17GenerateKeyRequest struct {
	Type string `json:"type"`
}

func (f *U17GenerateKeyRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Type, rule.Required, rule.In("ed25519", "rsa")),
	)
}

// U17CreateKeyRequest is the manual key form.
type U17CreateKeyRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Value       string  `json:"value"`
}

func (f *U17CreateKeyRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Description, rule.Max(255)),
		rule.Field(&f.Value, rule.Required),
	)
}

// U17UpdateKeyRequest is the key editor form.
type U17UpdateKeyRequest struct {
	Name          string  `json:"name"`
	Description   *string `json:"description"`
	NewPrivateKey *string `json:"newPrivateKey"`
	IsGitRelated  bool    `json:"isGitRelated"`
}

func (f *U17UpdateKeyRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Description, rule.Max(255)),
	)
}

// U17RevealKeyRequest asks for the password that reveals the stored key.
type U17RevealKeyRequest struct {
	Password string `json:"password"`
}

func (f *U17RevealKeyRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Password, rule.Required),
	)
}

// U17RotateKeyRequest picks the type of the replacement key.
type U17RotateKeyRequest struct {
	KeyType string `json:"keyType"`
}

func (f *U17RotateKeyRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.KeyType, rule.Required, rule.In("ed25519", "rsa")),
	)
}

// U17PrivateKeys answers GET /security/private-key.
func U17PrivateKeys(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.ViewAnyPrivateKey()); failure != nil {
		return failure
	}

	keys, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the private keys of team %d: %w", teamID, err))
	}

	rows := make([]U17PrivateKey, 0, len(keys))
	for index := range keys {
		row, err := u17PrivateKeyRow(r, &keys[index])
		if err != nil {
			return web.Fail(err)
		}
		rows = append(rows, row)
	}

	canCreate, err := auth.Can(r, policies.CreatePrivateKey(teamID))
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Security/PrivateKeys", inertia.Props{
		"keys":      rows,
		"canCreate": canCreate,
		"keyTypes": []U17ScopeOption{
			{Value: "ed25519", Label: "Ed25519"},
			{Value: "rsa", Label: "RSA 4096"},
		},
		"skipPassword": false,
	})
}

// U17GeneratePrivateKey answers POST /security/private-key/generate.
func U17GeneratePrivateKey(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.CreatePrivateKey(teamID)); failure != nil {
		return failure
	}

	form, err := r.Validate[U17GenerateKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}

	private, err := u17GenerateKeyPair(form.Type)
	if err != nil {
		u17FlashToast(r, u17ToastError, "Failed to generate new "+form.Type+" key: "+err.Error())

		return web.Back()
	}
	name := "generated-key-" + strings.ToLower(str.Random(8))
	description := "Created by Coolify"
	key := models.PrivateKey{
		Name:        name,
		Description: &description,
		PrivateKey:  integrationKeySecret(private),
		TeamID:      teamID,
	}
	if err := model.Create(r, &key); err != nil {
		if errors.Is(err, models.ErrDuplicatePrivateKey) {
			u17FlashToast(r, u17ToastError, "This private key already exists in this team.")
		} else {
			u17FlashToast(r, u17ToastError, "The private key could not be created.")
		}

		return web.Back()
	}

	u17FlashToast(r, u17ToastSuccess, "Private key generated successfully.")

	return web.Back()
}

// U17StorePrivateKey answers POST /security/private-key.
func U17StorePrivateKey(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.CreatePrivateKey(teamID)); failure != nil {
		return failure
	}

	form, err := r.Validate[U17CreateKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}
	// A browser form posts a textarea with CRLF line breaks, and ssh refuses a key with a CR.
	value := strings.ReplaceAll(form.Value, "\r\n", "\n")
	if message := models.PrivateKeyValidationError(strings.TrimSpace(value), true); message != "" {
		return web.Invalid("value", message)
	}

	key := models.PrivateKey{
		Name:        form.Name,
		Description: u17NullableText(form.Description),
		PrivateKey:  integrationKeySecret(value),
		TeamID:      teamID,
	}
	if err := model.Create(r, &key); err != nil {
		if errors.Is(err, models.ErrDuplicatePrivateKey) {
			return web.Invalid("value", "This private key already exists in this team.")
		}
		if errors.Is(err, models.ErrInvalidPrivateKey) {
			return web.Invalid("value", strings.TrimPrefix(err.Error(), models.ErrInvalidPrivateKey.Error()+": "))
		}

		return web.Fail(fmt.Errorf("create a private key in team %d: %w", teamID, err))
	}

	audit.LogRequest(r, "ui.private_key.created", map[string]any{
		"team_id":          teamID,
		"private_key_uuid": key.UUID,
		"private_key_name": key.Name,
	}, "")

	u17FlashToast(r, u17ToastSuccess, "Private key created successfully.")

	return web.RedirectRoute("security.private-key.index")
}

// U17UpdatePrivateKey answers PATCH /security/private-key/{uuid}.
func U17UpdatePrivateKey(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	key, failure := u17FindPrivateKey(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.UpdatePrivateKey(key)); failure != nil {
		return failure
	}

	form, err := r.Validate[U17UpdateKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}

	values := db.Values{
		"name":           form.Name,
		"description":    u17NullableText(form.Description),
		"is_git_related": form.IsGitRelated,
	}
	if form.NewPrivateKey != nil && strings.TrimSpace(*form.NewPrivateKey) != "" {
		values["private_key"] = strings.TrimSpace(*form.NewPrivateKey)
	}
	if err := models.F14Update(r, key, values); err != nil {
		if errors.Is(err, models.ErrDuplicatePrivateKey) {
			return web.Invalid("newPrivateKey", "This private key already exists in this team.")
		}
		if errors.Is(err, models.ErrInvalidPrivateKey) {
			return web.Invalid("newPrivateKey", strings.TrimPrefix(err.Error(), models.ErrInvalidPrivateKey.Error()+": "))
		}

		return web.Fail(fmt.Errorf("update private key %d: %w", key.ID, err))
	}

	audit.LogRequest(r, "ui.private_key.updated", map[string]any{
		"team_id":          key.TeamID,
		"private_key_uuid": key.UUID,
		"private_key_name": key.Name,
	}, "")

	u17FlashToast(r, u17ToastSuccess, "Private key updated.")

	return web.Back()
}

// U17DestroyPrivateKey answers DELETE /security/private-key/{uuid}.
func U17DestroyPrivateKey(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	key, failure := u17FindPrivateKey(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.DeletePrivateKey(key)); failure != nil {
		return failure
	}

	inUse, err := u17PrivateKeyInUse(r, teamID, key.ID)
	if err != nil {
		return web.Fail(err)
	}
	if inUse {
		u17FlashToast(r, u17ToastError, "This private key is currently used by a server, application, or Git app and cannot be deleted.")

		return web.Back()
	}

	uuid, name := key.UUID, key.Name
	if err := model.Delete(r, key); err != nil {
		return web.Fail(fmt.Errorf("delete private key %d: %w", key.ID, err))
	}

	audit.LogRequest(r, "ui.private_key.deleted", map[string]any{
		"team_id":          key.TeamID,
		"private_key_uuid": uuid,
		"private_key_name": name,
	}, "")

	u17FlashToast(r, u17ToastSuccess, "Private key deleted.")

	return web.Back()
}

// U17CleanupPrivateKeys answers POST /security/private-key/cleanup.
func U17CleanupPrivateKeys(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.CreatePrivateKey(teamID)); failure != nil {
		return failure
	}

	keys, err := model.Query[models.PrivateKey]().WhereEq("team_id", teamID).Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the private keys of team %d: %w", teamID, err))
	}
	for index := range keys {
		key := &keys[index]
		inUse, err := u17PrivateKeyInUse(r, teamID, key.ID)
		if err != nil {
			return web.Fail(err)
		}
		if inUse {
			continue
		}
		if err := model.Delete(r, key); err != nil {
			return web.Fail(fmt.Errorf("delete unused private key %d: %w", key.ID, err))
		}
	}

	u17FlashToast(r, u17ToastSuccess, "Unused keys have been cleaned up.")

	return web.Back()
}

// U17RevealPrivateKey answers POST /security/private-key/{uuid}/reveal with the
// stored key once the password matches.
func U17RevealPrivateKey(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.JSON(map[string]string{"error": "You are not signed in."}).WithStatus(http.StatusUnauthorized)
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	key, failure := u17FindPrivateKey(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.UpdatePrivateKey(key)); failure != nil {
		return failure
	}

	form, err := r.Validate[U17RevealKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}

	if _, err := rate.Attempt(r, fmt.Sprintf("u17-private-key-reveal:%d", user.ID), rate.Per(5, time.Minute)); err != nil {
		var tooMany *rate.TooManyAttemptsError
		if errors.As(err, &tooMany) {
			seconds := int(tooMany.RetryAfter.Seconds())
			if seconds < 1 {
				seconds = 1
			}

			return web.JSON(map[string]string{"error": fmt.Sprintf("Too many attempts. Try again in %d seconds.", seconds)}).WithStatus(http.StatusTooManyRequests)
		}

		return web.Fail(err)
	}

	context := map[string]any{
		"team_id":          key.TeamID,
		"private_key_uuid": key.UUID,
		"private_key_name": key.Name,
	}
	if !auth.CheckPassword(r, form.Password) {
		audit.LogRequest(r, "ui.private_key.reveal_failed", context, models.AuditLevelWarning)

		return web.JSON(map[string]string{"error": "The provided password is incorrect."}).WithStatus(http.StatusUnprocessableEntity)
	}

	audit.LogRequest(r, "ui.private_key.revealed", context, "")

	value := ""
	if key.PrivateKey != nil {
		value = key.PrivateKey.Value
	}

	return web.JSON(map[string]string{"value": value})
}

// U17RotatePrivateKey answers POST /security/private-key/{uuid}/rotate.
func U17RotatePrivateKey(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	key, failure := u17FindPrivateKey(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.UpdatePrivateKey(key)); failure != nil {
		return failure
	}

	form, err := r.Validate[U17RotateKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}

	servers, err := model.Query[models.Server]().
		WhereEq("team_id", key.TeamID).
		WhereEq("private_key_id", key.ID).
		Count(r)
	if err != nil {
		return web.Fail(fmt.Errorf("count the servers of private key %d: %w", key.ID, err))
	}
	if servers == 0 {
		u17FlashToast(r, u17ToastError, "No server uses this key.")

		return web.Back()
	}

	state, _, err := cache.Get[jobs.KeyRotationState](r, jobs.RotatePrivateKeyCacheKey(key))
	if err != nil {
		return web.Fail(err)
	}
	if state.Status == "running" {
		u17FlashToast(r, u17ToastError, "A rotation of this key is already running.")

		return web.Back()
	}

	newKey, err := u17CreateRotatedKey(r, key, form.KeyType)
	if err != nil {
		u17FlashToast(r, u17ToastError, "The new key could not be created.")

		return web.Back()
	}

	running := jobs.KeyRotationState{
		Status:          "running",
		NewPrivateKeyID: newKey.ID,
		Servers:         map[string]jobs.KeyRotationServer{},
	}
	if err := cache.Put(r, jobs.RotatePrivateKeyCacheKey(key), running, u17RotationTTL); err != nil {
		return web.Fail(err)
	}

	if _, err := queue.Dispatch(r, jobs.RotatePrivateKey{
		OldPrivateKeyID: key.ID,
		NewPrivateKeyID: newKey.ID,
		StartedByUserID: &user.ID,
	}); err != nil {
		return web.Fail(fmt.Errorf("queue the rotation of private key %d: %w", key.ID, err))
	}

	audit.LogRequest(r, "ui.private_key.rotation_started", map[string]any{
		"team_id":              key.TeamID,
		"private_key_uuid":     key.UUID,
		"private_key_name":     key.Name,
		"new_private_key_uuid": newKey.UUID,
	}, "")

	u17FlashToast(r, u17ToastSuccess, "Key rotation started.")

	return web.Back()
}

func u17FindPrivateKey(r *web.Request, teamID int64) (*models.PrivateKey, *web.Response) {
	key, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, u17NotFound("Private key not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("find private key %q: %w", r.PathValue("uuid"), err))
	}

	return &key, nil
}

func u17PrivateKeyRow(r *web.Request, key *models.PrivateKey) (U17PrivateKey, error) {
	actions, err := u17PrivateKeyActions(r, key)
	if err != nil {
		return U17PrivateKey{}, err
	}

	row := U17PrivateKey{
		UUID:         key.UUID,
		Name:         key.Name,
		Description:  key.Description,
		IsGitRelated: key.IsGitRelated,
		Fingerprint:  key.Fingerprint,
		IsWeak:       key.IsWeak(),
		CanView:      actions.CanView,
		CanUpdate:    actions.CanUpdate,
		CanDelete:    actions.CanDelete,
		UsageCounts:  map[string]int{},
		UsageRows:    []U17PrivateKeyUsage{},
	}
	if actions.CanView {
		row.PublicKey = key.PublicKey()
		if key.PrivateKey != nil {
			if info := models.KeyInfo(key.PrivateKey.Value); info != nil {
				row.KeyType = info.Type
				row.KeyBits = info.Bits
			}
		}
	}

	counts, matched, rows, err := u17PrivateKeyUsages(r, key)
	if err != nil {
		return row, err
	}
	row.UsageCounts = counts
	row.UsageMatches = matched
	row.UsageRows = rows
	row.IsInUse = matched > 0

	rotation, err := u17PrivateKeyRotation(r, key)
	if err != nil {
		return row, err
	}
	row.Rotation = rotation

	return row, nil
}

// u17PrivateKeyUsages lists what uses the key: a count per type and the first
// rows, in the order the PHP editor lists them.
func u17PrivateKeyUsages(r *web.Request, key *models.PrivateKey) (map[string]int, int, []U17PrivateKeyUsage, error) {
	counts := map[string]int{}
	matched := 0
	rows := []U17PrivateKeyUsage{}

	serverCount, err := db.Table("servers").
		WhereEq("private_key_id", key.ID).
		WhereNull("deleted_at").
		Count(r)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("count the servers of private key %d: %w", key.ID, err)
	}
	if serverCount > 0 {
		counts["Server"] = serverCount
		matched += serverCount
	}
	applicationCount, err := u17ApplicationKeyCount(r, key)
	if err != nil {
		return nil, 0, nil, err
	}
	if applicationCount > 0 {
		counts["Application"] = applicationCount
		matched += applicationCount
	}
	for label, table := range map[string]string{
		"GitHub App": "github_apps",
		"GitLab App": "gitlab_apps",
		"Gitea App":  "gitea_apps",
	} {
		count, err := db.Table(table).WhereEq("team_id", key.TeamID).WhereEq("private_key_id", key.ID).Count(r)
		if err != nil {
			return nil, 0, nil, fmt.Errorf("count the %s rows of private key %d: %w", table, key.ID, err)
		}
		if count > 0 {
			counts[label] = count
			matched += count
		}
	}

	remaining := u17UsageLimit
	servers, err := model.Query[models.Server]().
		WhereEq("team_id", key.TeamID).
		WhereEq("private_key_id", key.ID).
		WhereNull("deleted_at").
		OrderByRaw("lower(name)").
		Limit(remaining).
		Get(r)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("list the servers of private key %d: %w", key.ID, err)
	}
	for _, server := range servers {
		url := "/server/" + server.UUID
		rows = append(rows, U17PrivateKeyUsage{Type: "Server", Name: server.Name, URL: &url})
	}
	remaining = u17UsageLimit - len(rows)

	if remaining > 0 {
		applications, err := u17ApplicationKeyUsages(r, key, remaining)
		if err != nil {
			return nil, 0, nil, err
		}
		rows = append(rows, applications...)
	}
	remaining = u17UsageLimit - len(rows)

	for label, table := range map[string]string{
		"GitHub App": "github_apps",
		"GitLab App": "gitlab_apps",
		"Gitea App":  "gitea_apps",
	} {
		if remaining <= 0 {
			break
		}
		type appRow struct {
			UUID string `db:"uuid"`
			Name string `db:"name"`
		}
		apps, err := db.Table(table).
			WhereEq("team_id", key.TeamID).
			WhereEq("private_key_id", key.ID).
			OrderByRaw("lower(name)").
			Limit(remaining).
			Get[appRow](r)
		if err != nil {
			return nil, 0, nil, fmt.Errorf("list the %s rows of private key %d: %w", table, key.ID, err)
		}
		for _, app := range apps {
			prefix := map[string]string{
				"GitHub App": "/source/github/",
				"GitLab App": "/source/gitlab/",
				"Gitea App":  "/source/gitea/",
			}[label]
			url := prefix + app.UUID
			rows = append(rows, U17PrivateKeyUsage{Type: label, Name: app.Name, URL: &url})
		}
		remaining = u17UsageLimit - len(rows)
	}

	// The PHP editor lists servers first, then applications, then Git apps.
	return counts, matched, rows, nil
}

func u17ApplicationKeyCount(r *web.Request, key *models.PrivateKey) (int, error) {
	counts, err := db.Select[int](r, `
		select count(*)
		from applications
		join environments on environments.id = applications.environment_id
		join projects on projects.id = environments.project_id
		where applications.private_key_id = ? and projects.team_id = ?
		  and applications.deleted_at is null`,
		key.ID, key.TeamID)
	if err != nil {
		return 0, fmt.Errorf("count the applications of private key %d: %w", key.ID, err)
	}
	if len(counts) == 0 {
		return 0, nil
	}

	return counts[0], nil
}

func u17ApplicationKeyUsages(r *web.Request, key *models.PrivateKey, limit int) ([]U17PrivateKeyUsage, error) {
	type applicationRow struct {
		UUID            string `db:"uuid"`
		Name            string `db:"name"`
		ProjectUUID     string `db:"project_uuid"`
		EnvironmentUUID string `db:"environment_uuid"`
	}
	applications, err := db.Select[applicationRow](r, `
		select applications.uuid, applications.name, projects.uuid as project_uuid, environments.uuid as environment_uuid
		from applications
		join environments on environments.id = applications.environment_id
		join projects on projects.id = environments.project_id
		where applications.private_key_id = ? and projects.team_id = ?
		  and applications.deleted_at is null
		order by lower(applications.name)
		limit ?`, key.ID, key.TeamID, limit)
	if err != nil {
		return nil, fmt.Errorf("list the applications of private key %d: %w", key.ID, err)
	}

	rows := make([]U17PrivateKeyUsage, 0, len(applications))
	for _, application := range applications {
		url := "/project/" + application.ProjectUUID + "/environment/" + application.EnvironmentUUID + "/application/" + application.UUID
		rows = append(rows, U17PrivateKeyUsage{Type: "Application", Name: application.Name, URL: &url})
	}

	return rows, nil
}

// u17PrivateKeyInUse reports whether a server, application, Git app, or S3
// storage uses the key.
func u17PrivateKeyInUse(r *web.Request, teamID, keyID int64) (bool, error) {
	count, err := db.Table("servers").WhereEq("team_id", teamID).WhereEq("private_key_id", keyID).WhereNull("deleted_at").Count(r)
	if err != nil {
		return false, fmt.Errorf("count the servers of private key %d: %w", keyID, err)
	}
	if count > 0 {
		return true, nil
	}
	applicationCounts, err := db.Select[int](r, `
		select count(*)
		from applications
		join environments on environments.id = applications.environment_id
		join projects on projects.id = environments.project_id
		where applications.private_key_id = ? and projects.team_id = ?
		  and applications.deleted_at is null`, keyID, teamID)
	if err != nil {
		return false, fmt.Errorf("count the applications of private key %d: %w", keyID, err)
	}
	if len(applicationCounts) > 0 && applicationCounts[0] > 0 {
		return true, nil
	}
	for _, table := range []string{"github_apps", "gitlab_apps", "gitea_apps", "s3_storages"} {
		count, err := db.Table(table).WhereEq("team_id", teamID).WhereEq("private_key_id", keyID).Count(r)
		if err != nil {
			return false, fmt.Errorf("count the %s rows of private key %d: %w", table, keyID, err)
		}
		if count > 0 {
			return true, nil
		}
	}

	return false, nil
}

func u17PrivateKeyRotation(r *web.Request, key *models.PrivateKey) (U17Rotation, error) {
	rotation := U17Rotation{Rows: []U17RotationServer{}}

	state, ok, err := cache.Get[jobs.KeyRotationState](r, jobs.RotatePrivateKeyCacheKey(key))
	if err != nil {
		return rotation, fmt.Errorf("read the rotation state of private key %d: %w", key.ID, err)
	}
	if ok {
		rotation.Status = state.Status
		rotation.Error = state.Error
		rotation.Running = state.Status == "running"
		if state.NewPrivateKeyID != 0 {
			if newKey, err := model.Query[models.PrivateKey]().
				WhereEq("team_id", key.TeamID).
				Find(r, state.NewPrivateKeyID); err == nil {
				rotation.NewKeyName = newKey.Name
			}
		}
		for _, server := range state.Servers {
			rotation.Rows = append(rotation.Rows, U17RotationServer{
				Name:      server.Name,
				Status:    server.Status,
				Message:   server.Message,
				Reachable: true,
			})
		}
	}

	servers, err := model.Query[models.Server]().
		WhereEq("team_id", key.TeamID).
		WhereEq("private_key_id", key.ID).
		WhereNull("deleted_at").
		With("settings").
		OrderByRaw("lower(name)").
		Get(r)
	if err != nil {
		return rotation, fmt.Errorf("list the servers of private key %d: %w", key.ID, err)
	}
	rotation.HasServers = len(servers) > 0
	for _, server := range servers {
		if state.Servers != nil {
			if _, seen := state.Servers[server.UUID]; seen {
				continue
			}
		}
		row := U17RotationServer{
			Name:        server.Name,
			Transferred: server.IsTransferredAway(),
		}
		if server.Settings != nil {
			row.Reachable = server.Settings.IsReachable
		}
		rotation.Rows = append(rotation.Rows, row)
	}

	otherUses, err := u17PrivateKeyUsedByOthers(r, key)
	if err != nil {
		return rotation, err
	}
	rotation.UsedByOthers = otherUses

	return rotation, nil
}

func u17PrivateKeyUsedByOthers(r *web.Request, key *models.PrivateKey) (bool, error) {
	applications, err := u17ApplicationKeyCount(r, key)
	if err != nil {
		return false, err
	}
	if applications > 0 {
		return true, nil
	}
	for _, table := range []string{"github_apps", "gitlab_apps", "gitea_apps"} {
		count, err := db.Table(table).WhereEq("team_id", key.TeamID).WhereEq("private_key_id", key.ID).Count(r)
		if err != nil {
			return false, fmt.Errorf("count the %s rows of private key %d: %w", table, key.ID, err)
		}
		if count > 0 {
			return true, nil
		}
	}

	return false, nil
}

// u17GenerateKeyPair creates the private key PEM of the requested type.
func u17GenerateKeyPair(kind string) (string, error) {
	if kind == "rsa" {
		key, err := rsa.GenerateKey(rand.Reader, 4096)
		if err != nil {
			return "", err
		}
		encoded := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})

		return string(encoded), nil
	}

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return "", err
	}

	return string(pem.EncodeToMemory(block)), nil
}

// u17CreateRotatedKey stores the replacement key of a rotation, with the
// suffix the PHP page uses.
func u17CreateRotatedKey(r *web.Request, key *models.PrivateKey, kind string) (*models.PrivateKey, error) {
	private, err := u17GenerateKeyPair(kind)
	if err != nil {
		return nil, fmt.Errorf("generate the replacement key: %w", err)
	}
	base := u17RotatedNamePattern.ReplaceAllString(key.Name, "")
	name := base + " (rotated " + date.Now(r).Format("2006-01-02") + ")"
	if len([]rune(name)) > 255 {
		runes := []rune(name)
		name = string(runes[:255])
	}
	created := models.PrivateKey{
		Name:        name,
		Description: key.Description,
		PrivateKey:  integrationKeySecret(private),
		TeamID:      key.TeamID,
	}
	if err := model.Create(r, &created); err != nil {
		return nil, err
	}

	return &created, nil
}

func u17NullableText(value *string) *string {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil
	}
	trimmed := strings.TrimSpace(*value)

	return &trimmed
}

func integrationKeySecret(value string) *crypt.Encrypted[string] {
	return &crypt.Encrypted[string]{Value: value}
}
