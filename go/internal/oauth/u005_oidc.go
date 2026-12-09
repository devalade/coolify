package oauth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/httpclient"
	"go.laravel.com/model"

	"app/models"
)

// The generic OpenID Connect login of App\Auth\Oidc: discovery, the
// authorization code exchange with a nonce and optional PKCE, strict RS256
// id_token validation against the provider's JWKS, and the account resolution
// that OauthLoginService applies to an OidcUser.
const (
	u005DiscoveryCacheLife  = time.Hour
	u005JWKSCacheLife       = 6 * time.Hour
	u005JWKSRefreshCooldown = time.Minute
	u005OIDCAlgorithm       = "RS256"
)

// u005OIDCError reports a discovery, JWKS, token, or id_token failure. The PHP
// application throws an OidcException for the same cases, which its controller
// reports as a generic callback error.
type u005OIDCError struct {
	Reason string
}

func (e *u005OIDCError) Error() string {
	return "oauth: " + e.Reason
}

func u005OIDCErrorf(format string, args ...any) error {
	return &u005OIDCError{Reason: fmt.Sprintf(format, args...)}
}

// errU005SigningKeyNotFound lets the login refresh the JWKS once when a
// provider rotated its signing keys, as the PHP provider does.
var errU005SigningKeyNotFound = &u005OIDCError{Reason: "no matching JWKS key found for id_token kid"}

// U005OIDCConfig is the OIDC login of one oauth_settings row, as OidcConfig
// builds it from the row.
type U005OIDCConfig struct {
	IssuerURL        string
	ClientID         string
	ClientSecret     string
	RedirectURI      string
	Scopes           []string
	UsePKCE          bool
	ClockSkewSeconds int
}

// U005OIDCConfigFromSetting reads the login options of the oidc row. It uses
// redirectURI when the row does not set one.
func U005OIDCConfigFromSetting(setting *models.OauthSetting, redirectURI string) U005OIDCConfig {
	issuerURL := ""
	if setting.BaseURL != nil {
		issuerURL = strings.TrimRight(strings.TrimSpace(*setting.BaseURL), "/")
	}
	clientID := ""
	if setting.ClientID != nil {
		clientID = *setting.ClientID
	}
	secret := ""
	if setting.ClientSecret != nil {
		secret = setting.ClientSecret.Value
	}
	if setting.RedirectURI != nil && strings.TrimSpace(*setting.RedirectURI) != "" {
		redirectURI = strings.TrimSpace(*setting.RedirectURI)
	}

	return U005OIDCConfig{
		IssuerURL:        issuerURL,
		ClientID:         clientID,
		ClientSecret:     secret,
		RedirectURI:      redirectURI,
		Scopes:           setting.ScopeList(),
		UsePKCE:          setting.UsePkce,
		ClockSkewSeconds: int(setting.ClockSkewSeconds),
	}
}

// u005Discovery is the part of the provider's discovery document that a login
// reads.
type u005Discovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	EndSessionEndpoint    string `json:"end_session_endpoint,omitempty"`
}

// u005DiscoveryFor reads the provider's discovery document, cached for an hour
// as OidcDiscoveryService caches it.
func u005DiscoveryFor(ctx context.Context, issuerURL string) (u005Discovery, error) {
	issuerURL = strings.TrimRight(strings.TrimSpace(issuerURL), "/")
	if err := u005AssertHTTPS(issuerURL, "issuer URL"); err != nil {
		return u005Discovery{}, err
	}

	key := "oidc:discovery:" + u005Hash(issuerURL)

	return cache.Remember(ctx, key, u005DiscoveryCacheLife, func(ctx context.Context) (u005Discovery, error) {
		target := issuerURL + "/.well-known/openid-configuration"
		res, err := httpclient.AcceptJSON().Timeout(15*time.Second).Get(ctx, target)
		if err != nil {
			return u005Discovery{}, u005OIDCErrorf("failed to fetch discovery document: %v", err)
		}
		if !res.Successful() {
			return u005Discovery{}, u005OIDCErrorf("discovery endpoint returned HTTP %d", res.Status)
		}

		payload, err := res.JSON[map[string]any]()
		if err != nil || len(payload) == 0 {
			return u005Discovery{}, u005OIDCErrorf("discovery endpoint returned invalid JSON")
		}
		discovery, err := u005DiscoveryFromArray(payload)
		if err != nil {
			return u005Discovery{}, err
		}
		if strings.TrimRight(discovery.Issuer, "/") != issuerURL {
			return u005Discovery{}, u005OIDCErrorf("discovery issuer does not match the configured issuer URL")
		}

		return discovery, nil
	})
}

func u005DiscoveryFromArray(payload map[string]any) (u005Discovery, error) {
	required := func(field string) (string, error) {
		value, ok := payload[field].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return "", u005OIDCErrorf("discovery document is missing required field: %s", field)
		}

		return value, nil
	}

	issuer, err := required("issuer")
	if err != nil {
		return u005Discovery{}, err
	}
	authorize, err := required("authorization_endpoint")
	if err != nil {
		return u005Discovery{}, err
	}
	token, err := required("token_endpoint")
	if err != nil {
		return u005Discovery{}, err
	}
	userinfo, err := required("userinfo_endpoint")
	if err != nil {
		return u005Discovery{}, err
	}
	jwks, err := required("jwks_uri")
	if err != nil {
		return u005Discovery{}, err
	}
	endSession, _ := payload["end_session_endpoint"].(string)

	return u005Discovery{
		Issuer:                issuer,
		AuthorizationEndpoint: authorize,
		TokenEndpoint:         token,
		UserinfoEndpoint:      userinfo,
		JWKSURI:               jwks,
		EndSessionEndpoint:    endSession,
	}, nil
}

// u005JSONWebKey and u005JWKSet are the parts of a JWKS that verify an id_token.
type u005JSONWebKey struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type u005JWKSet struct {
	Keys []u005JSONWebKey `json:"keys"`
}

// u005JWKSFor reads the signing keys of the provider, cached for six hours. A
// forced refresh bypasses the cache at most once a minute, so many logins that
// miss the same freshly rotated kid do not flood the provider.
func u005JWKSFor(ctx context.Context, jwksURI string, forceRefresh bool) (u005JWKSet, error) {
	if err := u005AssertHTTPS(jwksURI, "JWKS URI"); err != nil {
		return u005JWKSet{}, err
	}

	key := "oidc:jwks:" + u005Hash(jwksURI)
	if forceRefresh {
		if added, err := cache.Add(ctx, key+":refresh", true, u005JWKSRefreshCooldown); err == nil && added {
			_ = cache.Forget(ctx, key)
		}
	}

	return cache.Remember(ctx, key, u005JWKSCacheLife, func(ctx context.Context) (u005JWKSet, error) {
		res, err := httpclient.AcceptJSON().Timeout(15*time.Second).Get(ctx, jwksURI)
		if err != nil {
			return u005JWKSet{}, u005OIDCErrorf("failed to fetch JWKS: %v", err)
		}
		if !res.Successful() {
			return u005JWKSet{}, u005OIDCErrorf("JWKS endpoint returned HTTP %d", res.Status)
		}

		set, err := res.JSON[u005JWKSet]()
		if err != nil || set.Keys == nil {
			return u005JWKSet{}, u005OIDCErrorf("JWKS endpoint returned an invalid payload without keys")
		}

		return set, nil
	})
}

// U005OIDCAuthorizeURL returns the provider page that asks the user to approve
// the login, with the state, the nonce, and the PKCE challenge of this login.
func U005OIDCAuthorizeURL(ctx context.Context, cfg U005OIDCConfig, state, nonce, verifier string) (string, error) {
	discovery, err := u005DiscoveryFor(ctx, cfg.IssuerURL)
	if err != nil {
		return "", err
	}

	authorize, err := url.Parse(discovery.AuthorizationEndpoint)
	if err != nil {
		return "", u005OIDCErrorf("the authorization endpoint is invalid: %v", err)
	}
	query := authorize.Query()
	query.Set("client_id", cfg.ClientID)
	query.Set("redirect_uri", cfg.RedirectURI)
	query.Set("scope", strings.Join(cfg.Scopes, " "))
	query.Set("response_type", "code")
	query.Set("state", state)
	query.Set("nonce", nonce)
	if cfg.UsePKCE {
		query.Set("code_challenge", u005CodeChallenge(verifier))
		query.Set("code_challenge_method", "S256")
	}
	authorize.RawQuery = query.Encode()

	return authorize.String(), nil
}

// U005OIDCProfile is the account an OIDC login resolves: the id_token claims
// that OauthLoginService reads from an OidcUser, next to the merged userinfo
// payload.
type U005OIDCProfile struct {
	ID            string
	Name          string
	Email         string
	Issuer        string
	Subject       string
	EmailVerified bool
	Raw           map[string]any
}

// U005OIDCProfileFromCode exchanges the callback's code for tokens, validates
// the id_token, and reads the userinfo the access token allows, as
// OidcProvider::user does.
func U005OIDCProfileFromCode(ctx context.Context, cfg U005OIDCConfig, code, verifier, expectedNonce string) (*U005OIDCProfile, error) {
	discovery, err := u005DiscoveryFor(ctx, cfg.IssuerURL)
	if err != nil {
		return nil, err
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {cfg.ClientID},
		"client_secret": {cfg.ClientSecret},
		"code":          {code},
		"redirect_uri":  {cfg.RedirectURI},
	}
	if cfg.UsePKCE {
		form.Set("code_verifier", verifier)
	}

	res, err := httpclient.AcceptJSON().
		ConnectTimeout(5*time.Second).
		Timeout(10*time.Second).
		Form(form).
		Post(ctx, discovery.TokenEndpoint)
	if err != nil {
		return nil, u005OIDCErrorf("failed to request the access token: %v", err)
	}
	if !res.Successful() {
		return nil, u005OIDCErrorf("the token endpoint returned HTTP %d", res.Status)
	}

	tokens, err := res.JSON[map[string]any]()
	if err != nil {
		return nil, u005OIDCErrorf("the token endpoint returned invalid JSON")
	}
	accessToken := text(tokens["access_token"])
	idToken := text(tokens["id_token"])
	if accessToken == "" || idToken == "" {
		return nil, u005OIDCErrorf("the token endpoint did not return required tokens")
	}

	claims, err := u005ValidateWithRefresh(ctx, idToken, discovery, cfg, &expectedNonce)
	if err != nil {
		return nil, err
	}

	userinfo, err := u005UserinfoFor(ctx, discovery.UserinfoEndpoint, accessToken)
	if err != nil {
		return nil, err
	}

	// OIDC core §5.3.2: userinfo must describe the same subject as the
	// signed id_token. An unsigned response never overrides the signed one.
	if sub := strings.TrimSpace(text(userinfo["sub"])); sub != "" && sub != text(claims["sub"]) {
		return nil, u005OIDCErrorf("the userinfo subject does not match the id_token subject")
	}

	merged := u005MergeClaims(userinfo, claims)

	return &U005OIDCProfile{
		ID:            strings.TrimSpace(text(merged["sub"])),
		Name:          u005ResolveName(merged),
		Email:         text(merged["email"]),
		Issuer:        text(claims["iss"]),
		Subject:       text(claims["sub"]),
		EmailVerified: u005ClaimsVerifyEmail(claims),
		Raw:           merged,
	}, nil
}

func u005UserinfoFor(ctx context.Context, userinfoURI, accessToken string) (map[string]any, error) {
	res, err := httpclient.AcceptJSON().
		ConnectTimeout(5*time.Second).
		Timeout(10*time.Second).
		Header("Authorization", "Bearer "+accessToken).
		Get(ctx, userinfoURI)
	if err != nil {
		return nil, u005OIDCErrorf("failed to read the userinfo: %v", err)
	}
	if !res.Successful() {
		return nil, u005OIDCErrorf("the userinfo endpoint returned HTTP %d", res.Status)
	}

	userinfo, err := res.JSON[map[string]any]()
	if err != nil {
		return map[string]any{}, nil
	}

	return userinfo, nil
}

// u005ValidateWithRefresh validates the id_token and retries once with a fresh
// JWKS when the signing key is unknown, so a login keeps working right after a
// key rotation.
func u005ValidateWithRefresh(ctx context.Context, idToken string, discovery u005Discovery, cfg U005OIDCConfig, expectedNonce *string) (map[string]any, error) {
	for _, forceRefresh := range []bool{false, true} {
		jwks, err := u005JWKSFor(ctx, discovery.JWKSURI, forceRefresh)
		if err != nil {
			return nil, err
		}

		claims, err := u005ValidateIDToken(ctx, idToken, discovery, jwks, cfg.ClientID, expectedNonce, cfg.ClockSkewSeconds)
		if err == nil {
			return claims, nil
		}
		if !errors.Is(err, errU005SigningKeyNotFound) || forceRefresh {
			return nil, err
		}
	}

	return nil, errU005SigningKeyNotFound
}

// u005ValidateIDToken verifies an RS256 id_token against the provider's signing
// keys and checks its expiry, issuer, audience, nonce, and subject.
func u005ValidateIDToken(ctx context.Context, idToken string, discovery u005Discovery, jwks u005JWKSet, clientID string, expectedNonce *string, clockSkewSeconds int) (map[string]any, error) {
	segments := strings.Split(idToken, ".")
	if len(segments) != 3 {
		return nil, u005OIDCErrorf("malformed id_token")
	}

	headerJSON, err := u005Base64URL(segments[0])
	if err != nil {
		return nil, u005OIDCErrorf("invalid base64url value in id_token header")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		return nil, u005OIDCErrorf("id_token header contains invalid JSON")
	}
	if header.Alg != u005OIDCAlgorithm {
		return nil, u005OIDCErrorf("id_token uses a disallowed algorithm")
	}
	if strings.TrimSpace(header.Kid) == "" {
		return nil, u005OIDCErrorf("id_token header is missing kid")
	}

	keys, err := u005SigningKeys(jwks)
	if err != nil {
		return nil, err
	}
	key, ok := keys[header.Kid]
	if !ok {
		return nil, errU005SigningKeyNotFound
	}

	signature, err := u005Base64URL(segments[2])
	if err != nil {
		return nil, u005OIDCErrorf("invalid base64url value in id_token signature")
	}
	digest := sha256.Sum256([]byte(segments[0] + "." + segments[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature); err != nil {
		return nil, u005OIDCErrorf("id_token validation failed: the signature is invalid")
	}

	payload, err := u005Base64URL(segments[1])
	if err != nil {
		return nil, u005OIDCErrorf("invalid base64url value in id_token payload")
	}
	claims := map[string]any{}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, u005OIDCErrorf("id_token payload contains invalid JSON")
	}

	now := date.Now(ctx).Unix()
	leeway := int64(clockSkewSeconds)
	expires, ok := u005Number(claims["exp"])
	if !ok {
		return nil, u005OIDCErrorf("id_token is missing the exp claim")
	}
	if now-leeway >= expires {
		return nil, u005OIDCErrorf("id_token validation failed: the token is expired")
	}
	if notBefore, ok := u005Number(claims["nbf"]); ok && notBefore-leeway > now {
		return nil, u005OIDCErrorf("id_token validation failed: the token is not valid yet")
	}
	if issuedAt, ok := u005Number(claims["iat"]); ok && issuedAt-leeway > now {
		return nil, u005OIDCErrorf("id_token validation failed: the token was issued in the future")
	}

	if text(claims["iss"]) != discovery.Issuer {
		return nil, u005OIDCErrorf("id_token issuer does not match the discovery issuer")
	}
	if err := u005AssertAudience(claims, clientID); err != nil {
		return nil, err
	}
	if expectedNonce != nil && text(claims["nonce"]) != *expectedNonce {
		return nil, u005OIDCErrorf("id_token nonce does not match")
	}
	if strings.TrimSpace(text(claims["sub"])) == "" {
		return nil, u005OIDCErrorf("id_token subject is missing or invalid")
	}

	return claims, nil
}

func u005AssertAudience(claims map[string]any, clientID string) error {
	var audience []string
	switch value := claims["aud"].(type) {
	case string:
		audience = []string{value}
	case []any:
		for _, entry := range value {
			if name, ok := entry.(string); ok {
				audience = append(audience, name)
			}
		}
	default:
		return u005OIDCErrorf("id_token audience does not include the configured client id")
	}

	if !contains(audience, clientID) {
		return u005OIDCErrorf("id_token audience does not include the configured client id")
	}
	if len(audience) > 1 && text(claims["azp"]) != clientID {
		return u005OIDCErrorf("id_token azp is required when aud contains multiple values and must match the configured client id")
	}
	if azp, ok := claims["azp"]; ok && azp != nil && text(azp) != clientID {
		return u005OIDCErrorf("id_token azp does not match the configured client id")
	}

	return nil
}

// u005SigningKeys parses the JWKS entries that may sign an id_token. Entries
// marked for encryption are dropped, as firebase/php-jwt would otherwise accept
// them.
func u005SigningKeys(jwks u005JWKSet) (map[string]*rsa.PublicKey, error) {
	keys := map[string]*rsa.PublicKey{}
	for _, jwk := range jwks.Keys {
		if jwk.Use != "" && jwk.Use != "sig" {
			continue
		}
		if jwk.Kty != "" && jwk.Kty != "RSA" {
			continue
		}
		if jwk.Kid == "" {
			continue
		}

		modulus, err := u005Base64URL(jwk.N)
		if err != nil || len(modulus) == 0 {
			return nil, u005OIDCErrorf("unable to parse JWKS: the modulus of key %q is invalid", jwk.Kid)
		}
		exponent, err := u005Base64URL(jwk.E)
		if err != nil || len(exponent) == 0 {
			return nil, u005OIDCErrorf("unable to parse JWKS: the exponent of key %q is invalid", jwk.Kid)
		}

		keys[jwk.Kid] = &rsa.PublicKey{
			N: new(big.Int).SetBytes(modulus),
			E: u005BigEndianInt(exponent),
		}
	}

	return keys, nil
}

func u005BigEndianInt(value []byte) int {
	result := 0
	for _, octet := range value {
		result = result<<8 | int(octet)
	}

	return result
}

// u005MergeClaims overlays the signed id_token claims on the userinfo payload,
// as array_merge($userinfo, $claims) does.
func u005MergeClaims(userinfo, claims map[string]any) map[string]any {
	merged := make(map[string]any, len(userinfo)+len(claims))
	for name, value := range userinfo {
		merged[name] = value
	}
	for name, value := range claims {
		merged[name] = value
	}

	return merged
}

// u005ResolveName reads the display name: the name claim, then the given and
// family names.
func u005ResolveName(claims map[string]any) string {
	if name := strings.TrimSpace(text(claims["name"])); name != "" {
		return name
	}

	given := strings.TrimSpace(text(claims["given_name"]))
	family := strings.TrimSpace(text(claims["family_name"]))

	return strings.TrimSpace(given + " " + family)
}

// u005ClaimsVerifyEmail mirrors OidcUser::claimsVerifyEmail. Microsoft Entra
// ID sends xms_edov instead of email_verified.
func u005ClaimsVerifyEmail(claims map[string]any) bool {
	verified, ok := claims["email_verified"].(bool)
	if ok && verified {
		return true
	}
	edov, ok := claims["xms_edov"].(bool)

	return ok && edov
}

// U005OIDCLogin resolves the local account of an OIDC profile, as
// OauthLoginService::resolveOidcUser does: an identity keyed by the verified
// issuer and subject, linked to an account only when the provider attests the
// email address.
func U005OIDCLogin(ctx context.Context, setting *models.OauthSetting, profile *U005OIDCProfile) (*models.User, error) {
	email := strings.ToLower(strings.TrimSpace(profile.Email))
	if !validEmail(email) {
		return nil, &DeniedError{Message: "OAuth provider did not return a valid email address"}
	}

	issuer := strings.TrimSpace(profile.Issuer)
	subject := strings.TrimSpace(profile.Subject)
	if issuer == "" || subject == "" {
		return nil, &DeniedError{Message: "OIDC provider did not return issuer and subject claims"}
	}
	if setting.RequireEmailVerified && !profile.EmailVerified {
		return nil, &PublicError{Message: messageEmailUnverified}
	}

	rawClaims := profile.Raw
	if rawClaims == nil {
		rawClaims = map[string]any{}
	}

	user, err := db.TransactionValue(ctx, func(txCtx context.Context) (*models.User, error) {
		identity, err := model.Query[models.OauthIdentity]().
			WhereEq("provider", models.OauthProviderOIDC).
			WhereEq("issuer", issuer).
			WhereEq("provider_user_id", subject).
			First(txCtx)
		if err == nil {
			return refreshIdentity(txCtx, &identity, email, rawClaims)
		}
		if !db.IsNotFound(err) {
			return nil, fmt.Errorf("load the oidc identity %q of %s: %w", subject, issuer, err)
		}

		return u005CreateOIDCIdentity(txCtx, setting, profile, email, issuer, subject, rawClaims)
	})
	if db.IsUniqueViolation(err) {
		identity, findErr := model.Query[models.OauthIdentity]().
			WhereEq("provider", models.OauthProviderOIDC).
			WhereEq("issuer", issuer).
			WhereEq("provider_user_id", subject).
			First(ctx)
		if findErr != nil {
			return nil, err
		}
		found, findErr := model.Find[models.User](ctx, identity.UserID)
		if findErr != nil {
			return nil, fmt.Errorf("load the account of the oidc identity %q: %w", subject, findErr)
		}

		return &found, nil
	}
	if err != nil {
		return nil, err
	}

	return user, nil
}

// u005CreateOIDCIdentity links a verified OIDC identity to the account with the
// same address, or creates one when the instance allows it.
func u005CreateOIDCIdentity(ctx context.Context, setting *models.OauthSetting, profile *U005OIDCProfile, email, issuer, subject string, rawClaims map[string]any) (*models.User, error) {
	user, err := models.UserByEmail(ctx, email)
	if err != nil && !db.IsNotFound(err) {
		return nil, fmt.Errorf("load the account %q: %w", email, err)
	}
	if db.IsNotFound(err) {
		user = nil
	}

	// Linking a new identity to an existing account by email is account
	// takeover unless the provider attests the address. This is independent of
	// the require_email_verified toggle, which governs the whole login.
	if user != nil && !profile.EmailVerified {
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
		Provider:       models.OauthProviderOIDC,
		Issuer:         issuer,
		ProviderUserID: subject,
		Email:          &email,
		RawClaims:      &raw,
		LastLoginAt:    &now,
	}
	if err := model.Create(ctx, &identity); err != nil {
		return nil, fmt.Errorf("link the oidc identity %q to user %d: %w", subject, user.ID, err)
	}
	if linksExistingUser {
		auditIdentityLinked(ctx, user, models.OauthProviderOIDC, issuer)
	}

	return user, nil
}

// u005AssertHTTPS refuses a non-HTTPS endpoint, as OidcDiscoveryService does
// before every request.
func u005AssertHTTPS(rawURL, subject string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return u005OIDCErrorf("%s must be an absolute HTTPS URL", subject)
	}

	return nil
}

// u005Hash is the sha256 cache suffix the PHP service appends to its keys.
func u005Hash(value string) string {
	digest := sha256.Sum256([]byte(value))

	return fmt.Sprintf("%x", digest)
}

// u005CodeChallenge is the S256 PKCE challenge of a verifier.
func u005CodeChallenge(verifier string) string {
	digest := sha256.Sum256([]byte(verifier))

	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// u005Base64URL decodes an unpadded base64url value, accepting padding as the
// PHP decoder does.
func u005Base64URL(value string) ([]byte, error) {
	if remainder := len(value) % 4; remainder != 0 {
		value += strings.Repeat("=", 4-remainder)
	}

	return base64.URLEncoding.DecodeString(value)
}

// u005Number reads a numeric JWT claim.
func u005Number(value any) (int64, bool) {
	switch value := value.(type) {
	case float64:
		return int64(value), true
	case int64:
		return value, true
	case json.Number:
		number, err := value.Int64()

		return number, err == nil
	}

	return 0, false
}
