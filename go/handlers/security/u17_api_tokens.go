package security

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
	"app/policies"
)

// u17TokenAbilityPattern is the scope value of a token grant:
// project:<uuid>, environment:<uuid>, or resource:<uuid>.
var u17TokenAbilityPattern = regexp.MustCompile(`^(project|environment|resource):[A-Za-z0-9_-]+$`)

// u17TokenAbilities lists every ability a token may hold.
var u17TokenAbilities = []string{"read", "read:sensitive", "write", "write:sensitive", "deploy", "delete", "root"}

// U17APITokenScope is one scope row of the token list.
type U17APITokenScope struct {
	Value string `json:"value"`
	Type  string `json:"type"`
	Label string `json:"label"`
}

// U17ScopeOption is one choice of the scope picker.
type U17ScopeOption struct {
	Value   string   `json:"value"`
	Label   string   `json:"label"`
	Parents []string `json:"parents,omitempty"`
}

// U17ExpirationOption is one choice of the expiry picker.
type U17ExpirationOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// U17APIToken is one row of the issued tokens table.
type U17APIToken struct {
	ID            int64              `json:"id"`
	Name          string             `json:"name"`
	Abilities     []string           `json:"abilities"`
	Paused        bool               `json:"paused"`
	Scopes        []U17APITokenScope `json:"scopes"`
	ScopesSummary string             `json:"scopesSummary"`
	ScopeCounts   map[string]int     `json:"scopeCounts"`
	LastUsedAt    *time.Time         `json:"lastUsedAt"`
	CreatedAt     *time.Time         `json:"createdAt"`
	ExpiresAt     *time.Time         `json:"expiresAt"`
	Expired       bool               `json:"expired"`
	CanManage     bool               `json:"canManage"`
}

// U17APITokenPage is the props of the API tokens page.
type U17APITokenPage struct {
	Tokens            []U17APIToken         `json:"tokens"`
	ScopeOptions      []U17ScopeOption      `json:"scopeOptions"`
	ExpirationOptions []U17ExpirationOption `json:"expirationOptions"`
	CanUseRoot        bool                  `json:"canUseRoot"`
	CanUseWrite       bool                  `json:"canUseWrite"`
	CanUseDeploy      bool                  `json:"canUseDeploy"`
	CanUseSensitive   bool                  `json:"canUseSensitive"`
	CanUseDelete      bool                  `json:"canUseDelete"`
	CanUseTeamScope   bool                  `json:"canUseTeamScope"`
	APIEnabled        bool                  `json:"apiEnabled"`
}

// U17CreateTokenRequest is the new-token form. The expiry is text, because
// the picker sends an empty value for "Never".
type U17CreateTokenRequest struct {
	Description    string   `json:"description"`
	ExpiresInDays  *string  `json:"expiresInDays"`
	Permissions    []string `json:"permissions"`
	ScopeMode      string   `json:"scopeMode"`
	SelectedScopes []string `json:"selectedScopes"`
}

func (f *U17CreateTokenRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Description, rule.Required, rule.Min(3), rule.Max(255)),
		rule.Field(&f.Permissions, rule.Required, rule.Each(rule.In(u17TokenAbilities...))),
		rule.Field(&f.ScopeMode, rule.Required, rule.In("team", "selected")),
	)
}

// U17UpdateTokenRequest is the edit form. The expiry may be "keep".
type U17UpdateTokenRequest struct {
	Description    string   `json:"description"`
	ExpiresInDays  *string  `json:"expiresInDays"`
	Permissions    []string `json:"permissions"`
	ScopeMode      string   `json:"scopeMode"`
	SelectedScopes []string `json:"selectedScopes"`
}

func (f *U17UpdateTokenRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Description, rule.Required, rule.Min(3), rule.Max(255)),
		rule.Field(&f.Permissions, rule.Required, rule.Each(rule.In(u17TokenAbilities...))),
		rule.Field(&f.ScopeMode, rule.Required, rule.In("team", "selected")),
	)
}

// U17APITokens answers GET /security/api-tokens.
func U17APITokens(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.ViewAnyAPIToken()); failure != nil {
		return failure
	}

	catalog, err := u17BuildScopeCatalog(r, user, teamID)
	if err != nil {
		return web.Fail(err)
	}

	tokens, err := model.Query[models.PersonalAccessToken]().
		WhereEq("tokenable_type", models.UserMorphName).
		WhereEq("tokenable_id", user.ID).
		WhereEq("team_id", u17TeamIDString(teamID)).
		OrderByDesc("created_at").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the API tokens of user %d: %w", user.ID, err))
	}

	rows := make([]U17APIToken, 0, len(tokens))
	now := date.Now(r)
	for index := range tokens {
		token := &tokens[index]
		rows = append(rows, u17APITokenRow(token, catalog, user, now))
	}

	canUseRoot, err := auth.Can(r, policies.UseRootPermissions(teamID))
	if err != nil {
		return web.Fail(err)
	}
	canUseWrite, err := auth.Can(r, policies.UseWritePermissions(teamID))
	if err != nil {
		return web.Fail(err)
	}
	canUseDeploy, err := auth.Can(r, policies.UseDeployPermissions(teamID))
	if err != nil {
		return web.Fail(err)
	}
	canUseSensitive, err := auth.Can(r, policies.UseSensitivePermissions(teamID))
	if err != nil {
		return web.Fail(err)
	}
	canUseDelete, err := auth.Can(r, policies.UseDeletePermissions(teamID))
	if err != nil {
		return web.Fail(err)
	}
	canUseTeamScope, err := policies.NewResolver(r).CoversWholeTeam(r, user, teamID)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Security/ApiTokens", inertia.Props{
		"tokens":            rows,
		"scopeOptions":      catalog.Options,
		"expirationOptions": u17ExpirationOptions(),
		"canUseRoot":        canUseRoot,
		"canUseWrite":       canUseWrite,
		"canUseDeploy":      canUseDeploy,
		"canUseSensitive":   canUseSensitive,
		"canUseDelete":      canUseDelete,
		"canUseTeamScope":   canUseTeamScope,
		"apiEnabled":        u17APIEnabled(r),
	})
}

// U17StoreAPIToken answers POST /security/api-tokens.
func U17StoreAPIToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.CreateAPIToken()); failure != nil {
		return failure
	}

	form, err := r.Validate[U17CreateTokenRequest]()
	if err != nil {
		return web.Fail(err)
	}

	permissions, scopes, expiresAt, failure := u17ValidateTokenAccess(r, user, teamID, form.Permissions, form.ScopeMode, form.SelectedScopes, form.ExpiresInDays, false)
	if failure != nil {
		return failure
	}

	secret := models.GenerateTokenSecret()
	var created *models.PersonalAccessToken
	err = db.Transaction(r, func(ctx context.Context) error {
		token := models.PersonalAccessToken{
			TokenableType: models.UserMorphName,
			TokenableID:   user.ID,
			Name:          form.Description,
			Token:         models.HashToken(secret),
			TeamID:        u17TeamIDString(teamID),
			Abilities:     u17JSONAbilities(permissions),
			ExpiresAt:     expiresAt,
			Scopes:        u17JSONScopes(scopes),
		}
		if err := model.Create(ctx, &token); err != nil {
			return fmt.Errorf("create an API token for user %d: %w", user.ID, err)
		}
		created = &token

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "ui.api_token.created", map[string]any{
		"team_id":        teamID,
		"api_token_name": created.Name,
		"abilities":      permissions,
		"scopes":         u17AuditScopes(scopes),
		"expires_at":     u17AuditTime(expiresAt),
	}, "")

	u17FlashValue(r, "issuedToken", fmt.Sprintf("%d|%s", created.ID, secret))

	return web.RedirectRoute("security.api-tokens")
}

// U17UpdateAPIToken answers PATCH /security/api-tokens/{id}.
func U17UpdateAPIToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	token, failure := u17FindOwnToken(r, user, teamID)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.UpdateAPIToken(teamID, token)); failure != nil {
		return failure
	}

	form, err := r.Validate[U17UpdateTokenRequest]()
	if err != nil {
		return web.Fail(err)
	}

	permissions, scopes, expiresAt, failure := u17ValidateTokenAccess(r, user, teamID, form.Permissions, form.ScopeMode, form.SelectedScopes, form.ExpiresInDays, true)
	if failure != nil {
		return failure
	}

	before := map[string]any{
		"abilities":  u17AbilityStrings(token),
		"scopes":     u17AuditScopes(u17TokenScopes(token)),
		"expires_at": u17AuditTime(token.ExpiresAt),
	}

	values := db.Values{
		"name":      form.Description,
		"abilities": u17JSONAbilities(permissions),
		"scopes":    u17JSONScopes(scopes),
	}
	keepExpiry := form.ExpiresInDays == nil || *form.ExpiresInDays == "keep"
	if !keepExpiry {
		values["expires_at"] = expiresAt
		// A new expiry date needs a new expiration warning.
		values["api_token_expiration_warning_sent_at"] = nil
	}
	if err := model.Update(r, token, values); err != nil {
		return web.Fail(fmt.Errorf("update API token %d: %w", token.ID, err))
	}

	audit.LogRequest(r, "ui.api_token.updated", map[string]any{
		"team_id":        teamID,
		"api_token_name": token.Name,
		"before":         before,
		"after": map[string]any{
			"abilities":  permissions,
			"scopes":     u17AuditScopes(scopes),
			"expires_at": u17AuditTime(expiresAt),
		},
	}, "")

	u17FlashToast(r, u17ToastSuccess, "API token updated.")

	return web.Back()
}

// U17PauseAPIToken answers POST /security/api-tokens/{id}/pause.
func U17PauseAPIToken(r *web.Request) *web.Response {
	return u17SetTokenPaused(r, true)
}

// U17ResumeAPIToken answers POST /security/api-tokens/{id}/resume.
func U17ResumeAPIToken(r *web.Request) *web.Response {
	return u17SetTokenPaused(r, false)
}

// U17RollAPIToken answers POST /security/api-tokens/{id}/roll.
func U17RollAPIToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	token, failure := u17FindOwnToken(r, user, teamID)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.UpdateAPIToken(teamID, token)); failure != nil {
		return failure
	}

	plain, err := token.Roll(r)
	if err != nil {
		return web.Fail(fmt.Errorf("roll API token %d: %w", token.ID, err))
	}

	audit.LogRequest(r, "ui.api_token.rolled", map[string]any{
		"team_id":        token.TeamID,
		"api_token_name": token.Name,
	}, "")

	u17FlashValue(r, "issuedToken", plain)

	return web.Back()
}

// U17DestroyAPIToken answers DELETE /security/api-tokens/{id}.
func U17DestroyAPIToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	token, failure := u17FindOwnToken(r, user, teamID)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.DeleteAPIToken(teamID, token)); failure != nil {
		return failure
	}

	name := token.Name
	if err := model.Delete(r, token); err != nil {
		return web.Fail(fmt.Errorf("delete API token %d: %w", token.ID, err))
	}

	audit.LogRequest(r, "ui.api_token.revoked", map[string]any{
		"team_id":        teamID,
		"api_token_name": name,
	}, "")

	return web.Back()
}

func u17SetTokenPaused(r *web.Request, paused bool) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	token, failure := u17FindOwnToken(r, user, teamID)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.UpdateAPIToken(teamID, token)); failure != nil {
		return failure
	}

	if token.IsPaused() != paused {
		values := db.Values{"paused_at": nil}
		if paused {
			values["paused_at"] = date.Now(r)
		}
		if err := model.Update(r, token, values); err != nil {
			return web.Fail(fmt.Errorf("change the paused state of API token %d: %w", token.ID, err))
		}
		action := "ui.api_token.resumed"
		message := "API token resumed."
		if paused {
			action = "ui.api_token.paused"
			message = "API token paused."
		}
		audit.LogRequest(r, action, map[string]any{
			"team_id":        teamID,
			"api_token_name": token.Name,
		}, "")
		u17FlashToast(r, u17ToastSuccess, message)
	}

	return web.Back()
}

// u17FindOwnToken loads the token id of the route among the tokens of the
// signed-in user in the active team.
func u17FindOwnToken(r *web.Request, user *models.User, teamID int64) (*models.PersonalAccessToken, *web.Response) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil, u17NotFound("API token not found.")
	}

	token, err := model.Query[models.PersonalAccessToken]().
		WhereEq("tokenable_type", models.UserMorphName).
		WhereEq("tokenable_id", user.ID).
		WhereEq("team_id", u17TeamIDString(teamID)).
		WhereEq("id", id).
		First(r)
	if db.IsNotFound(err) {
		return nil, u17NotFound("API token not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("find API token %d: %w", id, err))
	}

	return &token, nil
}

// u17ValidateTokenAccess checks that the user may hand the token its access,
// and turns the picked scopes into stored grants. It never trusts the page's
// ability flags.
func u17ValidateTokenAccess(r *web.Request, user *models.User, teamID int64, permissions []string, scopeMode string, selected []string, expiresInDays *string, editing bool) ([]string, []models.TokenScope, *time.Time, *web.Response) {
	permissions = append([]string{}, permissions...)
	slices.Sort(permissions)

	for _, permission := range permissions {
		allowed, err := u17CanGrantAbility(r, teamID, permission)
		if err != nil {
			return nil, nil, nil, web.Fail(err)
		}
		if !allowed {
			return nil, nil, nil, web.Invalid("permissions", u17AbilityDeniedMessage(permission))
		}
	}
	if slices.Contains(permissions, "write:sensitive") {
		admin, err := u17TeamAdmin(r, user, teamID)
		if err != nil {
			return nil, nil, nil, web.Fail(err)
		}
		if !admin {
			return nil, nil, nil, web.Invalid("permissions", "You do not have permission to give tokens write:sensitive permissions.")
		}
	}

	levels := policies.ParseLevels(permissions)
	resolver := policies.NewResolver(r)
	catalog, err := u17BuildScopeCatalog(r, user, teamID)
	if err != nil {
		return nil, nil, nil, web.Fail(err)
	}
	var grants []policies.Grant
	var scopes []models.TokenScope
	switch scopeMode {
	case "selected":
		selected = u17WithoutCoveredScopes(selected, catalog.Options)
		if len(selected) == 0 {
			return nil, nil, nil, web.Invalid("selectedScopes", "Select at least one project, environment, or resource.")
		}
		seen := map[string]bool{}
		for _, value := range selected {
			if seen[value] {
				continue
			}
			seen[value] = true
			if !u17TokenAbilityPattern.MatchString(value) {
				return nil, nil, nil, web.Invalid("selectedScopes", "A selected project, environment, or resource is invalid.")
			}
			if catalog.Labels[value] == "" {
				return nil, nil, nil, web.Invalid("selectedScopes", "A selected project, environment, or resource does not exist in this team.")
			}
			scope, uuid, _ := strings.Cut(value, ":")
			uuidValue := uuid
			grants = append(grants, policies.Grant{Scope: policies.AccessScope(scope), UUID: &uuidValue, Levels: levels})
			scopes = append(scopes, models.TokenScope{Scope: scope, UUID: uuid})
		}
	default:
		grants = []policies.Grant{policies.TeamGrant(levels...)}
	}

	if len(grants) > 0 {
		held, err := resolver.UserHolds(r, user, teamID, grants)
		if err != nil {
			return nil, nil, nil, web.Fail(err)
		}
		if !held {
			return nil, nil, nil, web.Invalid("selectedScopes", "A token cannot have more access than you have. Choose fewer permissions or narrower projects, environments, or resources.")
		}
	}

	expiresAt, failure := u17Expiry(r, expiresInDays, editing)
	if failure != nil {
		return nil, nil, nil, failure
	}

	return permissions, scopes, expiresAt, nil
}

func u17CanGrantAbility(r *web.Request, teamID int64, ability string) (bool, error) {
	switch ability {
	case "root":
		return auth.Can(r, policies.UseRootPermissions(teamID))
	case "write", "write:sensitive":
		return auth.Can(r, policies.UseWritePermissions(teamID))
	case "deploy":
		return auth.Can(r, policies.UseDeployPermissions(teamID))
	case "read:sensitive":
		return auth.Can(r, policies.UseSensitivePermissions(teamID))
	case "delete":
		return auth.Can(r, policies.UseDeletePermissions(teamID))
	}

	return true, nil
}

func u17AbilityDeniedMessage(ability string) string {
	names := map[string]string{
		"root":            "root",
		"write":           "write",
		"write:sensitive": "write",
		"deploy":          "deploy",
		"read:sensitive":  "read:sensitive",
		"delete":          "delete",
	}

	return "You do not have permission to use " + names[ability] + " permissions."
}

// u17ScopesExist reports whether each grant names a record of the team.
func u17ScopesExist(r *web.Request, resolver *policies.Resolver, teamID int64, grants []policies.Grant) (bool, error) {
	layer, err := resolver.Resolve(r, teamID, grants)
	if err != nil {
		return false, err
	}

	for _, grant := range grants {
		switch grant.Scope {
		case policies.ScopeProject:
			if len(layer.VisibleProjectIDs()) == 0 {
				return false, nil
			}
		case policies.ScopeEnvironment:
			if len(layer.FullEnvironmentIDs()) == 0 {
				return false, nil
			}
		default:
			if len(layer.ResourceUUIDs()) == 0 {
				return false, nil
			}
		}
	}

	return true, nil
}

// u17Expiry turns the picker value into the expiry time. An empty value means
// never, and "keep" leaves the stored date alone.
func u17Expiry(r *web.Request, value *string, editing bool) (*time.Time, *web.Response) {
	if value == nil || *value == "" {
		return nil, nil
	}
	if editing && *value == "keep" {
		return nil, nil
	}
	days, err := strconv.Atoi(*value)
	if err != nil || !slices.Contains([]int{7, 30, 60, 90, 365}, days) {
		return nil, web.Invalid("expiresInDays", "The selected expires in is invalid.")
	}
	expires := date.Now(r).AddDate(0, 0, days)

	return &expires, nil
}

func u17ExpirationOptions() []U17ExpirationOption {
	return []U17ExpirationOption{
		{Value: "7", Label: "7 days"},
		{Value: "30", Label: "30 days"},
		{Value: "60", Label: "60 days"},
		{Value: "90", Label: "90 days"},
		{Value: "365", Label: "1 year"},
		{Value: "", Label: "Never"},
	}
}

func u17APITokenRow(token *models.PersonalAccessToken, catalog *u17ScopeCatalog, user *models.User, now time.Time) U17APIToken {
	row := U17APIToken{
		ID:          token.ID,
		Name:        token.Name,
		Abilities:   u17AbilityStrings(token),
		Paused:      token.IsPaused(),
		LastUsedAt:  token.LastUsedAt,
		CreatedAt:   token.CreatedAt,
		ExpiresAt:   token.ExpiresAt,
		Expired:     token.IsExpired(now),
		CanManage:   token.TokenableID == user.ID && token.TokenableType == models.UserMorphName,
		Scopes:      []U17APITokenScope{},
		ScopeCounts: map[string]int{},
	}

	stored := u17TokenScopes(token)
	if stored == nil {
		row.ScopesSummary = "All resources in the team"

		return row
	}

	for _, scope := range stored {
		label := catalog.Labels[scope.Scope+":"+scope.UUID]
		if label == "" {
			label = "Unavailable " + scope.Scope
		}
		row.Scopes = append(row.Scopes, U17APITokenScope{Value: scope.Scope + ":" + scope.UUID, Type: scope.Scope, Label: label})
		row.ScopeCounts[scope.Scope]++
	}
	slices.SortStableFunc(row.Scopes, func(a, b U17APITokenScope) int {
		order := map[string]int{"project": 0, "environment": 1, "resource": 2}

		if order[a.Type] != order[b.Type] {
			return order[a.Type] - order[b.Type]
		}

		return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
	})
	row.ScopesSummary = u17ScopeSummary(row.ScopeCounts)

	return row
}

func u17ScopeSummary(counts map[string]int) string {
	plural := map[string]string{"project": "projects", "environment": "environments", "resource": "resources"}
	parts := []string{}
	for _, kind := range []string{"project", "environment", "resource"} {
		count := counts[kind]
		if count == 0 {
			continue
		}
		noun := plural[kind]
		if count == 1 {
			noun = kind
		}
		parts = append(parts, strconv.Itoa(count)+" "+noun)
	}

	return strings.Join(parts, ", ")
}

func u17AuditScopes(scopes []models.TokenScope) any {
	if scopes == nil {
		return nil
	}

	return scopes
}

func u17AuditTime(value *time.Time) any {
	if value == nil {
		return nil
	}

	return value.Format(time.RFC3339)
}

func u17APIEnabled(r *web.Request) bool {
	settings, err := models.InstanceSettingsFor(r)
	if err != nil || settings == nil {
		return false
	}

	return settings.IsAPIEnabled
}
