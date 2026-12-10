package oauth

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/internal/audit"
	"app/models"
)

// The messages of lang/en.json that the login page shows for a refused
// sign-in. The PHP controller translates the keys of App\Exceptions\OauthLoginException.
const (
	messageEmailUnverified      = "Your sign-in provider did not verify your email address. Verify it with the provider and try again."
	messageAlreadyLinked        = "This account already uses another sign-in method. Sign in with that method."
	messageInvitationAccount    = "An invitation created this account, and it is already in use. Sign in with its password, or reset the password with the email link, then sign in with this provider. If email is not set up, ask your administrator."
	messageRegistrationDisabled = "Registration is disabled. Please contact the administrator."
)

// PublicError is a refused sign-in whose message the login page shows, as
// App\Exceptions\OauthLoginException carries a translation key.
type PublicError struct {
	Message string
}

func (e *PublicError) Error() string {
	return e.Message
}

// DeniedError is a refused sign-in that the PHP controller answered as a 403
// HttpException: a disabled provider, a missing or invalid email address or
// user ID, a Google account outside the configured Workspace, or an
// unconfigured provider instance. The login page shows the generic OAuth
// message for it.
type DeniedError struct {
	Message string
}

func (e *DeniedError) Error() string {
	return e.Message
}

// Login resolves the local account of a provider profile, as
// App\Services\Auth\OauthLoginService::login does for every non-OIDC provider.
// It links an identity to the account with the same verified address, creates
// the account when the instance allows it, and returns the account to sign in.
func Login(ctx context.Context, setting *models.OauthSetting, profile *Profile) (*models.User, error) {
	if setting.Provider == models.OauthProviderOIDC {
		return nil, fmt.Errorf("%w: oidc", ErrUnsupportedProvider)
	}

	email := strings.ToLower(strings.TrimSpace(profile.Email))
	if !validEmail(email) {
		return nil, &DeniedError{Message: "OAuth provider did not return a valid email address"}
	}

	return resolveOauthUser(ctx, setting, profile, email)
}

func resolveOauthUser(ctx context.Context, setting *models.OauthSetting, profile *Profile, email string) (*models.User, error) {
	providerUserID := strings.TrimSpace(profile.ID)
	if providerUserID == "" {
		return nil, &DeniedError{Message: "OAuth provider did not return a valid user ID"}
	}

	rawClaims := profile.Raw
	if rawClaims == nil {
		rawClaims = map[string]any{}
	}

	if setting.Provider == Google && !isInGoogleWorkspace(setting.Tenant, rawClaims["hd"]) {
		return nil, &DeniedError{Message: "Google account is not in the configured Workspace"}
	}

	issuer := IssuerForSetting(setting)
	if issuer == "" {
		return nil, &DeniedError{Message: "OAuth provider instance is not configured"}
	}

	user, err := db.TransactionValue(ctx, func(txCtx context.Context) (*models.User, error) {
		identity, err := model.Query[models.OauthIdentity]().
			WhereEq("provider", setting.Provider).
			WhereEq("issuer", issuer).
			WhereEq("provider_user_id", providerUserID).
			First(txCtx)
		if err == nil {
			return refreshIdentity(txCtx, &identity, email, rawClaims)
		}
		if !db.IsNotFound(err) {
			return nil, fmt.Errorf("load the %s identity %q: %w", setting.Provider, providerUserID, err)
		}

		return createIdentity(txCtx, setting, profile, email, issuer, providerUserID, rawClaims)
	})
	if db.IsUniqueViolation(err) {
		// Another request created the identity first; its transaction holds
		// the account this one signs in, as the PHP catch does.
		identity, findErr := model.Query[models.OauthIdentity]().
			WhereEq("provider", setting.Provider).
			WhereEq("issuer", issuer).
			WhereEq("provider_user_id", providerUserID).
			First(ctx)
		if findErr != nil {
			return nil, err
		}
		found, findErr := model.Find[models.User](ctx, identity.UserID)
		if findErr != nil {
			return nil, fmt.Errorf("load the account of the %s identity %q: %w", setting.Provider, providerUserID, findErr)
		}

		return &found, nil
	}
	if err != nil {
		return nil, err
	}

	return user, nil
}

// refreshIdentity records the login on an existing identity. It keeps the
// account the identity first linked to, even when the provider's address
// changed.
func refreshIdentity(ctx context.Context, identity *models.OauthIdentity, email string, rawClaims map[string]any) (*models.User, error) {
	if err := model.Update(ctx, identity, db.Values{
		"email":         email,
		"raw_claims":    db.NewJSON(rawValue(rawClaims)),
		"last_login_at": date.Now(ctx),
	}); err != nil {
		return nil, fmt.Errorf("record the login of identity %d: %w", identity.ID, err)
	}

	user, err := model.Find[models.User](ctx, identity.UserID)
	if err != nil {
		return nil, fmt.Errorf("load the account of identity %d: %w", identity.ID, err)
	}

	return &user, nil
}

// createIdentity links the profile to an account: the one with the same email
// address when linking is safe, or a new one when the instance allows
// registrations.
func createIdentity(ctx context.Context, setting *models.OauthSetting, profile *Profile, email, issuer, providerUserID string, rawClaims map[string]any) (*models.User, error) {
	user, err := models.UserByEmail(ctx, email)
	if err != nil && !db.IsNotFound(err) {
		return nil, fmt.Errorf("load the account %q: %w", email, err)
	}
	if db.IsNotFound(err) {
		user = nil
	}

	// Linking to an existing account always needs a verified email. A
	// password-less account from before OAuth identities existed links its
	// first identity without a verification claim. The check runs before the
	// linked-account check, so an unverified address cannot reveal an account.
	isPreUpgradeOauthUser := user != nil && user.CreatedBeforeOauthIdentities && !user.HasPassword()
	needsVerifiedEmail := setting.RequireEmailVerified
	if user != nil {
		needsVerifiedEmail = !isPreUpgradeOauthUser
	}
	if needsVerifiedEmail && !hasVerifiedEmail(setting.Provider, rawClaims, email) {
		return nil, &PublicError{Message: messageEmailUnverified}
	}

	if user != nil {
		linked, err := hasIdentity(ctx, user.ID)
		if err != nil {
			return nil, err
		}
		if linked {
			return nil, &PublicError{Message: messageAlreadyLinked}
		}
		if err := claimInvitationAccount(ctx, user); err != nil {
			return nil, err
		}
	}

	linksExistingUser := user != nil
	if user == nil {
		allowed, err := setting.AllowsUserCreation(ctx)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, &PublicError{Message: messageRegistrationDisabled}
		}

		name := strings.TrimSpace(profile.Name)
		if name == "" {
			name = email
		}
		user, err = createUser(ctx, name, email, setting)
		if err != nil {
			return nil, err
		}
	}

	now := date.Now(ctx)
	raw := db.NewJSON(rawValue(rawClaims))
	identity := models.OauthIdentity{
		UserID:         user.ID,
		Provider:       setting.Provider,
		Issuer:         issuer,
		ProviderUserID: providerUserID,
		Email:          &email,
		RawClaims:      &raw,
		LastLoginAt:    &now,
	}
	if err := model.Create(ctx, &identity); err != nil {
		return nil, fmt.Errorf("link the %s identity %q to user %d: %w", setting.Provider, providerUserID, user.ID, err)
	}
	if linksExistingUser {
		auditIdentityLinked(ctx, user, setting.Provider, issuer)
	}

	if user.CreatedBeforeOauthIdentities {
		if err := models.F14Update(ctx, user, db.Values{"created_before_oauth_identities": false}); err != nil {
			return nil, fmt.Errorf("mark user %d as upgraded: %w", user.ID, err)
		}
	}

	return user, nil
}

// hasIdentity reports whether the account already signs in with a provider.
func hasIdentity(ctx context.Context, userID int64) (bool, error) {
	found, err := db.Table("oauth_identities").WhereEq("user_id", userID).Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("look for an identity of user %d: %w", userID, err)
	}

	return found, nil
}

// claimInvitationAccount links an unused invitation account to its first
// identity and removes the temporary password, as the PHP service does. A used
// invitation account links only after a password reset or user:allow-sso-link.
func claimInvitationAccount(ctx context.Context, user *models.User) error {
	if !user.CreatedByInvitation {
		return nil
	}

	usable, err := needsInitialInvitationLogin(ctx, user)
	if err != nil {
		return err
	}
	if !usable {
		return &PublicError{Message: messageInvitationAccount}
	}

	now := date.Now(ctx)
	if err := models.F14Update(ctx, user, db.Values{
		"password":              nil,
		"remember_token":        str.Random(60),
		"force_password_reset":  false,
		"email_verified_at":     now,
		"created_by_invitation": false,
	}); err != nil {
		return fmt.Errorf("claim the invitation account %d: %w", user.ID, err)
	}

	return nil
}

// needsInitialInvitationLogin reports whether nobody used the invitation
// account yet: it is unverified, still forces a password reset, and belongs to
// no shared team.
func needsInitialInvitationLogin(ctx context.Context, user *models.User) (bool, error) {
	if user.EmailVerifiedAt != nil || !user.ForcePasswordReset {
		return false, nil
	}

	shared, err := belongsToNonPersonalTeam(ctx, user.ID)
	if err != nil {
		return false, err
	}

	return !shared, nil
}

// belongsToNonPersonalTeam reports whether the account is a member of a team
// that is not its own personal team.
func belongsToNonPersonalTeam(ctx context.Context, userID int64) (bool, error) {
	shared, err := db.Table("teams").
		Join("team_user", "team_user.team_id", "=", "teams.id").
		WhereEq("team_user.user_id", userID).
		WhereRaw("teams.personal_team = false or exists (select 1 from team_user others where others.team_id = teams.id and others.user_id <> ?)", userID).
		Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("look for a shared team of user %d: %w", userID, err)
	}

	return shared, nil
}

// createUser provisions an account for a new identity and records the
// registration.
func createUser(ctx context.Context, name, email string, setting *models.OauthSetting) (*models.User, error) {
	user, err := provisionUser(ctx, name, email, setting)
	if err != nil {
		return nil, err
	}

	teamID, err := firstTeamID(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	audit.Log(ctx, "auth.user.registered", map[string]any{
		"team_id":     teamValue(teamID),
		"resource":    "user",
		"user_name":   user.Name,
		"actor_id":    user.ID,
		"actor_name":  user.Name,
		"actor_email": user.Email,
		"provider":    setting.Provider,
		"via":         "oauth",
	}, models.AuditLevelInfo)

	return user, nil
}

// provisionUser creates the account: the first account of the instance is the
// root account at key 0, auto_join_root_team makes a member of the root team,
// and every other account starts without a team until it signs in.
func provisionUser(ctx context.Context, name, email string, setting *models.OauthSetting) (*models.User, error) {
	count, err := model.Query[models.User]().Count(ctx)
	if err != nil {
		return nil, fmt.Errorf("count the users: %w", err)
	}
	if count == 0 {
		return provisionRootUser(ctx, name, email)
	}
	if setting.AutoJoinRootTeam {
		return provisionRootTeamMember(ctx, name, email)
	}

	hashed, err := randomPassword(ctx)
	if err != nil {
		return nil, err
	}
	user := models.User{Name: name, Email: email, Password: &hashed}
	if err := model.Create(ctx, &user); err != nil {
		return nil, fmt.Errorf("create the account %q: %w", email, err)
	}

	return &user, nil
}

func provisionRootUser(ctx context.Context, name, email string) (*models.User, error) {
	hashed, err := randomPassword(ctx)
	if err != nil {
		return nil, err
	}
	now := date.Now(ctx)
	if err := db.Table("users").Insert(ctx, db.Values{
		"id":         0,
		"name":       name,
		"email":      email,
		"password":   hashed,
		"created_at": now,
		"updated_at": now,
	}); err != nil {
		return nil, fmt.Errorf("create the root account %q: %w", email, err)
	}

	if _, err := model.Find[models.Team](ctx, models.RootTeamID); err == nil {
		member, err := db.Table("team_user").WhereEq("user_id", 0).WhereEq("team_id", models.RootTeamID).Exists(ctx)
		if err != nil {
			return nil, fmt.Errorf("look for the root membership: %w", err)
		}
		if !member {
			if err := attachTeam(ctx, 0, models.RootTeamID, models.RoleOwner); err != nil {
				return nil, err
			}
		}
	} else if !db.IsNotFound(err) {
		return nil, fmt.Errorf("load the root team: %w", err)
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the instance settings: %w", err)
	}
	if err := settings.Update(ctx, db.Values{"is_registration_enabled": false}); err != nil {
		return nil, err
	}

	user, err := model.Find[models.User](ctx, 0)
	if err != nil {
		return nil, fmt.Errorf("load the root account: %w", err)
	}

	return &user, nil
}

func provisionRootTeamMember(ctx context.Context, name, email string) (*models.User, error) {
	return db.TransactionValue(ctx, func(txCtx context.Context) (*models.User, error) {
		if _, err := model.Find[models.Team](txCtx, models.RootTeamID); err != nil {
			if db.IsNotFound(err) {
				return nil, &DeniedError{Message: "Root team is not available for OAuth user provisioning"}
			}

			return nil, fmt.Errorf("load the root team: %w", err)
		}

		hashed, err := randomPassword(txCtx)
		if err != nil {
			return nil, err
		}
		user := models.User{Name: name, Email: email, Password: &hashed}
		if err := model.Create(txCtx, &user); err != nil {
			return nil, fmt.Errorf("create the account %q: %w", email, err)
		}
		if err := attachTeam(txCtx, user.ID, models.RootTeamID, models.RoleMember); err != nil {
			return nil, err
		}

		return &user, nil
	})
}

func attachTeam(ctx context.Context, userID, teamID int64, role models.Role) error {
	now := date.Now(ctx)
	if err := db.Table("team_user").Insert(ctx, db.Values{
		"team_id":    teamID,
		"user_id":    userID,
		"role":       string(role),
		"created_at": now,
		"updated_at": now,
	}); err != nil {
		return fmt.Errorf("add user %d to team %d: %w", userID, teamID, err)
	}

	return nil
}

// firstTeamID returns the first team of the account, or nil when it has none.
func firstTeamID(ctx context.Context, userID int64) (*int64, error) {
	teamID, err := db.Table("team_user").WhereEq("user_id", userID).OrderBy("team_id").Value[int64](ctx, "team_id")
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the first team of user %d: %w", userID, err)
	}

	return &teamID, nil
}

func auditIdentityLinked(ctx context.Context, user *models.User, provider, issuer string) {
	teamID := user.CurrentTeamID
	if teamID != nil {
		member, err := db.Table("team_user").WhereEq("user_id", user.ID).WhereEq("team_id", *teamID).Exists(ctx)
		if err != nil || !member {
			teamID = nil
		}
	}
	if teamID == nil {
		first, err := firstTeamID(ctx, user.ID)
		if err == nil {
			teamID = first
		}
	}

	audit.Log(ctx, "auth.user.oauth_identity_linked", map[string]any{
		"team_id":     teamValue(teamID),
		"resource":    "user",
		"user_name":   user.Name,
		"actor_id":    user.ID,
		"actor_name":  user.Name,
		"actor_email": user.Email,
		"provider":    provider,
		"issuer":      issuer,
	}, models.AuditLevelInfo)
}

// teamValue passes an optional team ID to the audit context, which reads a
// missing team from nil.
func teamValue(teamID *int64) any {
	if teamID == nil {
		return nil
	}

	return *teamID
}

func randomPassword(ctx context.Context) (string, error) {
	hashed, err := hash.Make(ctx, str.Random(64))
	if err != nil {
		return "", fmt.Errorf("hash a random password: %w", err)
	}

	return hashed, nil
}

// rawValue stores the provider claims the way the PHP JSON cast does: an
// object, or an empty array when the provider returned nothing.
func rawValue(raw map[string]any) any {
	if len(raw) == 0 {
		return []any{}
	}

	return raw
}

// hasVerifiedEmail mirrors OauthLoginService::hasVerifiedEmail. GitHub selects
// only verified primary addresses, GitLab confirms the primary address,
// Microsoft only issues a user principal name in a domain the tenant verified,
// and other providers must return an explicit boolean claim.
func hasVerifiedEmail(provider string, raw map[string]any, email string) bool {
	switch provider {
	case GitHub, "bitbucket":
		return true
	case "discord":
		verified, ok := raw["verified"].(bool)

		return ok && verified
	case Azure:
		return strings.ToLower(text(raw["userPrincipalName"])) == email
	case GitLab:
		return strings.TrimSpace(text(raw["confirmed_at"])) != ""
	default:
		verified, ok := raw["email_verified"].(bool)

		return ok && verified
	}
}

// isInGoogleWorkspace reports whether the account's hosted domain is the one
// the setting configures. An empty setting allows every account, a "*" allows
// any Workspace account, and domains compare without case or spaces.
func isInGoogleWorkspace(tenant *string, hostedDomain any) bool {
	configured := ""
	if tenant != nil {
		configured = strings.ToLower(strings.TrimSpace(*tenant))
	}
	if configured == "" {
		return true
	}

	claim := strings.ToLower(strings.TrimSpace(text(hostedDomain)))
	if claim == "" {
		return false
	}

	return configured == "*" || claim == configured
}

// validEmail reports whether email is an address the PHP FILTER_VALIDATE_EMAIL
// filter accepts for the common forms: printable ASCII, one @, a local part
// without a leading, trailing, or double dot, and a domain with at least one
// dot and non-empty labels.
func validEmail(email string) bool {
	if email == "" || len(email) > 254 {
		return false
	}
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return false
	}
	local, domain := email[:at], email[at+1:]
	if strings.Contains(local, "@") {
		return false
	}
	if strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return false
	}
	if !strings.Contains(domain, ".") {
		return false
	}
	for _, r := range email {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" {
			return false
		}
		for _, r := range label {
			letter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
			digit := r >= '0' && r <= '9'
			if !letter && !digit && r != '-' {
				return false
			}
		}
	}
	for _, r := range local {
		letter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		digit := r >= '0' && r <= '9'
		if !letter && !digit && !strings.ContainsRune("!#$%&'*+-/=?^_`{|}~.", r) {
			return false
		}
	}

	return true
}
