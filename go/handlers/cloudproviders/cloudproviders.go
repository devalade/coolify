// Package cloudproviders serves the cloud provider endpoints of the REST API:
// the provider tokens, the cloud-init scripts, the Hetzner, DigitalOcean,
// Vultr, and Hostinger catalogs, and the servers those providers create.
// It ports App\Http\Controllers\Api\CloudProviderTokensController,
// CloudInitScriptsController, HetznerController, DigitalOceanController,
// VultrController, and HostingerController (task A-18).
package cloudproviders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/cloud"
	"app/middleware"
	"app/models"
)

const (
	a18UnauthorizedMessage = "This action is unauthorized."
	a18InvalidTokenMessage = "Invalid token."
	a18DocsURL             = "https://coolify.io/docs/api-reference/authorization"
	a18ValidationMessage   = "Validation failed."
)

// a18Errors is the error bag of a body or query that the endpoint rejects.
type a18Errors map[string][]string

func (e a18Errors) add(field, message string) {
	e[field] = append(e[field], message)
}

func (e a18Errors) empty() bool {
	return len(e) == 0
}

// response is the 422 body every controller sends for a rejected body.
func (e a18Errors) response() *web.Response {
	return web.JSON(map[string]any{
		"message": a18ValidationMessage,
		"errors":  e,
	}).WithStatus(http.StatusUnprocessableEntity)
}

func a18InvalidToken() *web.Response {
	return web.JSON(map[string]string{
		"message": a18InvalidTokenMessage,
		"docs":    a18DocsURL,
	}).WithStatus(http.StatusBadRequest)
}

// a18Unauthorized is the body CloudProviderTokensController::index sends when
// the token owner does not administer the team.
func a18Unauthorized() *web.Response {
	return web.JSON(map[string]string{"message": a18UnauthorizedMessage}).WithStatus(http.StatusForbidden)
}

// a18PolicyDenied is the body the exception handler sends for a failed policy
// check, which every authorize() call of these controllers runs.
func a18PolicyDenied() *web.Response {
	return web.JSON(map[string]string{
		"message": "You are not authorized to perform this action.",
		"error":   "Unauthorized",
	}).WithStatus(http.StatusForbidden)
}

func a18NotFound(message string) *web.Response {
	return web.JSON(map[string]string{"message": message}).WithStatus(http.StatusNotFound)
}

// a18BadRequest is the body validateIncomingRequest() sends for a body that is
// not a JSON object.
func a18BadRequest(reason string) *web.Response {
	return web.JSON(map[string]string{
		"message": "Invalid request.",
		"error":   reason,
	}).WithStatus(http.StatusBadRequest)
}

// a18DeployForbidden is the body RequiresDeployAbility sends.
func a18DeployForbidden(reason string) *web.Response {
	return web.JSON(map[string]string{
		"message": "Missing required permissions: deploy. " + reason,
	}).WithStatus(http.StatusForbidden)
}

// a18Body decodes the JSON body the way validateIncomingRequest() and
// $request->json()->all() read it.
func a18Body(r *web.Request) (map[string]any, *web.Response) {
	if !r.IsJSON() {
		return nil, a18BadRequest("Content-Type must be application/json.")
	}
	raw, err := r.PeekBody(10 << 20)
	if err != nil {
		return nil, a18BadRequest("Invalid JSON.")
	}

	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, a18BadRequest("Invalid JSON.")
	}
	object, ok := decoded.(map[string]any)
	if !ok {
		return nil, a18BadRequest("Invalid JSON.")
	}
	if len(object) == 0 {
		return nil, a18BadRequest("Empty JSON.")
	}

	return object, nil
}

// a18QueryInput is the query of a request as the map $request->all() merges.
func a18QueryInput(r *web.Request) map[string]any {
	query := r.URL.Query()
	input := make(map[string]any, len(query))
	for key, values := range query {
		if len(values) > 0 {
			input[key] = values[0]
		}
	}

	return input
}

// a18StringValue reads a string input value and reports whether the request
// sent a string there.
func a18StringValue(input map[string]any, key string) (string, bool) {
	value, present := input[key]
	if !present || value == nil {
		return "", false
	}
	text, ok := value.(string)

	return text, ok
}

func a18Text(input map[string]any, key string) string {
	text, _ := a18StringValue(input, key)

	return text
}

// a18IntegerValue reads an integer input value. A JSON number arrives as
// float64, so a fractional value is not an integer for the API either.
func a18IntegerValue(input map[string]any, key string) (int64, bool) {
	value, present := input[key]
	if !present || value == nil {
		return 0, false
	}
	switch typed := value.(type) {
	case float64:
		if typed != float64(int64(typed)) {
			return 0, false
		}

		return int64(typed), true
	case string:
		parsed, err := strconv.ParseInt(typed, 10, 64)
		if err != nil {
			return 0, false
		}

		return parsed, true
	}

	return 0, false
}

// a18BoolValue reads a boolean input value the way $request->boolean() does.
func a18BoolValue(input map[string]any, key string) bool {
	value, present := input[key]
	if !present {
		return false
	}
	switch typed := value.(type) {
	case bool:
		return typed
	case float64:
		return typed == 1
	case string:
		switch strings.ToLower(typed) {
		case "1", "true", "on", "yes":
			return true
		}
	}

	return false
}

// a18IsBooleanInput reports whether a value is one the boolean rule accepts.
func a18IsBooleanInput(value any) bool {
	switch typed := value.(type) {
	case bool:
		return true
	case float64:
		return typed == 0 || typed == 1
	case string:
		switch strings.ToLower(typed) {
		case "0", "1", "true", "false", "on", "off", "yes", "no":
			return true
		}
	}

	return false
}

// a18Filled reports whether a field is present and not empty, as Laravel's
// filled() reads it: null, "", and [] are empty and false is not.
func a18Filled(input map[string]any, key string) bool {
	value, present := input[key]
	if !present || value == nil {
		return false
	}
	switch typed := value.(type) {
	case string:
		return typed != ""
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	}

	return true
}

// a18Attribute renders a field name in an error message, as Laravel does. A
// wildcard field keeps its raw name, with its underscores and its index.
func a18Attribute(field string) string {
	if strings.Contains(field, ".") {
		return field
	}

	return strings.ReplaceAll(field, "_", " ")
}

func a18Required(e a18Errors, field string) {
	e.add(field, "This field is required.")
}

func a18MustBeString(e a18Errors, field string) {
	e.add(field, "The "+a18Attribute(field)+" field must be a string.")
}

func a18MustNotExceedCharacters(e a18Errors, field string, max int) {
	e.add(field, "The "+a18Attribute(field)+" field must not be greater than "+strconv.Itoa(max)+" characters.")
}

func a18MustBeInteger(e a18Errors, field string) {
	e.add(field, "The "+a18Attribute(field)+" field must be an integer.")
}

func a18MustBeBoolean(e a18Errors, field string) {
	e.add(field, "The "+a18Attribute(field)+" field must be true or false.")
}

func a18MustBeArray(e a18Errors, field string) {
	e.add(field, "The "+a18Attribute(field)+" field must be an array.")
}

func a18MustBeIn(e a18Errors, field string) {
	e.add(field, "The selected "+a18Attribute(field)+" is invalid.")
}

// a18RequiredWithout records the required_without pair of the token reference.
func a18RequiredWithout(e a18Errors, field, other string) {
	e.add(field, "The "+a18Attribute(field)+" field is required when "+a18Attribute(other)+" is not present.")
}

// a18TokenReferenceErrors validates the cloud_provider_token_uuid and its
// deprecated cloud_provider_token_id alias.
func a18TokenReferenceErrors(e a18Errors, input map[string]any) {
	uuidFilled := a18Filled(input, "cloud_provider_token_uuid")
	idFilled := a18Filled(input, "cloud_provider_token_id")
	if !uuidFilled && !idFilled {
		a18RequiredWithout(e, "cloud_provider_token_uuid", "cloud_provider_token_id")
		a18RequiredWithout(e, "cloud_provider_token_id", "cloud_provider_token_uuid")
	}
	for _, field := range []string{"cloud_provider_token_uuid", "cloud_provider_token_id"} {
		if !a18Filled(input, field) {
			continue
		}
		if _, ok := a18StringValue(input, field); !ok {
			a18MustBeString(e, field)
		}
	}
}

// a18TokenUUID is the token of the request: the UUID field, else the deprecated
// id field, as getCloudProviderTokenUuid() reads it.
func a18TokenUUID(input map[string]any) string {
	if value, present := input["cloud_provider_token_uuid"]; present && value != nil {
		text, _ := value.(string)

		return text
	}
	text, _ := input["cloud_provider_token_id"].(string)

	return text
}

func a18CheckHostname(e a18Errors, field, value string) {
	hostname := strings.TrimSpace(value)
	if hostname == "" {
		return
	}
	attribute := a18Attribute(field)
	invalid := "The " + attribute + " contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed."
	if len(hostname) > 253 {
		e.add(field, "The "+attribute+" must not exceed 253 characters.")

		return
	}
	for _, char := range hostname {
		if char < 0x20 || char == 0x7f {
			e.add(field, invalid)

			return
		}
	}
	if strings.ContainsAny(hostname, ";|&$`(){}<>\n\r\x00\"'\\!*?[]~^:#@%=+, ") {
		e.add(field, invalid)

		return
	}
	hostname = strings.ToLower(hostname)
	if strings.HasPrefix(hostname, ".") || strings.HasSuffix(hostname, ".") {
		e.add(field, "The "+attribute+" cannot start or end with a dot.")

		return
	}
	if strings.Contains(hostname, "..") {
		e.add(field, "The "+attribute+" cannot contain consecutive dots.")

		return
	}
	for _, label := range strings.Split(hostname, ".") {
		if label == "" || len(label) > 63 {
			e.add(field, "The "+attribute+" contains an invalid label. Each segment must be 1-63 characters.")

			return
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			e.add(field, "The "+attribute+" contains an invalid label. Labels cannot start or end with a hyphen.")

			return
		}
		for _, char := range label {
			if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '-' {
				continue
			}
			e.add(field, invalid)

			return
		}
	}
}

// a18CheckCloudInit applies the ValidCloudInitYaml rule. A bash script that
// starts with "#!" is accepted as is, and every other script must parse as
// YAML. The error text of a malformed document belongs to the PHP YAML parser,
// so this reports the rule's own wording for it.
func a18CheckCloudInit(e a18Errors, field, value string) {
	script := strings.TrimSpace(value)
	if script == "" {
		return
	}
	attribute := a18Attribute(field)
	if strings.HasPrefix(script, "#!") {
		return
	}
	document := script
	cloudConfig := strings.HasPrefix(script, "#cloud-config")
	if cloudConfig {
		document = strings.TrimPrefix(script, "#cloud-config")
	}
	if _, err := a18ParseYAML(document); err != nil {
		if cloudConfig {
			e.add(field, "The "+attribute+" must be valid YAML format. Error: "+err.Error())
		} else {
			e.add(field, "The "+attribute+" must be either a valid bash script (starting with #!) or valid cloud-config YAML. YAML parse error: "+err.Error())
		}
	}
}

// a18Sensitive reports whether the token of the request may read the secrets
// of a team, as removeSensitiveData() checks can_read_sensitive.
func a18Sensitive(r *web.Request, teamID int64) bool {
	flags, ok := middleware.SensitiveFlagsFrom(r.Context())

	return ok && flags.CanReadSensitive && teamID == a18Team(r)
}

func a18Team(r *web.Request) int64 {
	teamID, _ := a18TeamID(r)

	return teamID
}

// a18TeamID returns the team of the API token.
func a18TeamID(r *web.Request) (int64, bool) {
	return middleware.A16TeamID(r.Context())
}

// a18RequireAdmin answers 403 unless the token owner administers teamID, as
// the cloud provider token and cloud-init script policies require.
func a18RequireAdmin(r *web.Request, teamID int64) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return a18InvalidToken()
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return a18PolicyDenied()
	}

	return nil
}

// a18HasDeployAbility reports whether the token may run work on a server.
func a18HasDeployAbility(r *web.Request) bool {
	token := middleware.CurrentAPIToken(r.Context())

	return token != nil && (token.Can("deploy") || token.Can("root"))
}

// a18Models serializes a model with the columns PHP serializes. A hidden secret
// is included only when reveal is true.
func a18Models(value any, reveal bool) map[string]any {
	return apiresponse.A16Columns(value, reveal)
}

// a18TokenByUUID loads a provider token of a team. An empty provider matches
// every provider.
func a18TokenByUUID(ctx context.Context, teamID int64, provider, uuid string) (models.CloudProviderToken, bool, error) {
	if uuid == "" {
		return models.CloudProviderToken{}, false, nil
	}

	query := model.Query[models.CloudProviderToken]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid)
	if provider != "" {
		query = query.WhereEq("provider", provider)
	}

	token, err := query.First(ctx)
	if db.IsNotFound(err) {
		return models.CloudProviderToken{}, false, nil
	}
	if err != nil {
		return models.CloudProviderToken{}, false, err
	}

	return token, true, nil
}

// a18PrivateKeyByUUID loads a private key of a team.
func a18PrivateKeyByUUID(ctx context.Context, teamID int64, uuid string) (models.PrivateKey, bool, error) {
	if uuid == "" {
		return models.PrivateKey{}, false, nil
	}

	key, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		First(ctx)
	if db.IsNotFound(err) {
		return models.PrivateKey{}, false, nil
	}
	if err != nil {
		return models.PrivateKey{}, false, err
	}

	return key, true, nil
}

// a18SelfHosted reports whether this instance is self-hosted, which has no
// plan server limit.
func a18SelfHosted() bool {
	value, found := os.LookupEnv("SELF_HOSTED")
	if !found || strings.TrimSpace(value) == "" {
		return true
	}

	return a18LooseBool(value)
}

func a18LooseBool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes":
		return true
	}

	return false
}

// a18EnsureServerCapacity enforces the plan server limit of Coolify Cloud. A
// self-hosted instance, and the root team, have no limit.
func a18EnsureServerCapacity(ctx context.Context, teamID int64) *web.Response {
	if a18SelfHosted() {
		return nil
	}
	team, err := model.Find[models.Team](ctx, teamID)
	if err != nil {
		return web.Fail(err)
	}
	limit := int64(2)
	if team.ID == 0 {
		limit = 999999999999
	} else if team.CustomServerLimit != nil {
		limit = int64(*team.CustomServerLimit)
	}
	count, err := db.Table("servers").
		WhereEq("team_id", teamID).
		WhereNull("deleted_at").
		Count(ctx)
	if err != nil {
		return web.Fail(err)
	}
	if int64(count) >= limit {
		return web.JSON(map[string]string{"message": "Server limit reached for your subscription."}).WithStatus(http.StatusBadRequest)
	}

	return nil
}

// a18CreateServer writes the server a provider created, plus the settings,
// destination, and server variables the PHP Server::created hook writes.
func a18CreateServer(ctx context.Context, server *models.Server) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if server.Proxy == nil {
			server.Proxy = &db.JSON[map[string]any]{V: map[string]any{
				"type":             string(models.ProxyTraefik),
				"status":           "exited",
				"redirect_enabled": true,
			}}
		}
		if err := model.Create(ctx, server); err != nil {
			return fmt.Errorf("create server %q: %w", server.Name, err)
		}

		settings := models.ServerSetting{ServerID: server.ID}
		if err := model.Create(ctx, &settings); err != nil {
			return fmt.Errorf("create the settings of server %d: %w", server.ID, err)
		}

		destination := models.StandaloneDocker{
			Name:     "coolify",
			Network:  "coolify",
			ServerID: server.ID,
		}
		if err := model.Create(ctx, &destination); err != nil {
			return fmt.Errorf("create the destination of server %d: %w", server.ID, err)
		}

		for _, variable := range []struct{ key, value string }{
			{"COOLIFY_SERVER_UUID", server.UUID},
			{"COOLIFY_SERVER_NAME", server.Name},
		} {
			serverID := server.ID
			entry := models.SharedEnvironmentVariable{
				Key:       variable.key,
				Value:     crypt.Encrypted[string]{Value: variable.value},
				Type:      "server",
				ServerID:  &serverID,
				TeamID:    server.TeamID,
				IsLiteral: true,
			}
			if err := model.Create(ctx, &entry); err != nil {
				return fmt.Errorf("create variable %s of server %d: %w", variable.key, server.ID, err)
			}
		}

		return nil
	})
}

// a18ProviderClient is the HTTP client the provider services use. A test
// replaces the transport so the provider answers from fixtures; production
// leaves it nil so each client builds its own.
var a18ProviderClient *cloud.Client

// a18VultrAccount calls GET /v2/account, the endpoint the token check of the
// PHP controller reads. The Vultr client has no account call.
func a18VultrAccount(ctx context.Context, token string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, cloud.VultrBaseURL+"/account", nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token)

	client := http.DefaultClient
	if a18ProviderClient != nil && a18ProviderClient.HTTP != nil {
		client = a18ProviderClient.HTTP
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &cloud.APIError{Provider: "Vultr", Status: response.StatusCode}
	}

	return nil
}

// A18UseProviderClient makes the provider calls of this package use client, so
// a test can answer them from fixtures. Passing nil restores the production
// clients (task A-18).
func A18UseProviderClient(client *cloud.Client) {
	a18ProviderClient = client
}

func a18Hetzner(token string) *cloud.Hetzner {
	hetzner := cloud.NewHetzner(token)
	if a18ProviderClient != nil {
		hetzner.Client = a18ProviderClient
	}

	return hetzner
}

func a18DigitalOcean(token string) *cloud.DigitalOcean {
	digitalOcean := cloud.NewDigitalOcean(token)
	if a18ProviderClient != nil {
		digitalOcean.Client = a18ProviderClient
	}

	return digitalOcean
}

func a18Vultr(token string) *cloud.Vultr {
	vultr := cloud.NewVultr(token)
	if a18ProviderClient != nil {
		vultr.Client = a18ProviderClient
	}

	return vultr
}

func a18Hostinger(token string) *cloud.Hostinger {
	hostinger := cloud.NewHostinger(token)
	if a18ProviderClient != nil {
		hostinger.Client = a18ProviderClient
	}

	return hostinger
}

// a18HetznerFailure maps a Hetzner error to the response the controller sends:
// a rejected request is a 502 with the safe message, and anything else is a 500
// with the failure message.
func a18HetznerFailure(err error, failureMessage string) *web.Response {
	var apiError *cloud.APIError
	if errors.As(err, &apiError) {
		return web.JSON(map[string]any{
			"message":             failureMessage + " " + apiError.SafeMessage(),
			"provider_status":     apiError.Status,
			"provider_error_code": apiError.ErrorCode,
		}).WithStatus(http.StatusBadGateway)
	}

	return web.JSON(map[string]string{"message": failureMessage}).WithStatus(http.StatusInternalServerError)
}

// a18ProviderFailure is the 500 the DigitalOcean and Vultr controllers send for
// any provider error.
func a18ProviderFailure(failureMessage string) *web.Response {
	return web.JSON(map[string]string{"message": failureMessage}).WithStatus(http.StatusInternalServerError)
}

// a18RateLimit is the 429 the controllers send when a provider rate limited
// the request.
func a18RateLimit(err error) *web.Response {
	var rateLimit *cloud.RateLimitError
	if errors.As(err, &rateLimit) && rateLimit.RetryAfter != nil {
		return web.JSON(map[string]string{"message": rateLimit.Error()}).
			WithStatus(http.StatusTooManyRequests).
			WithHeader("Retry-After", strconv.Itoa(*rateLimit.RetryAfter))
	}

	return web.JSON(map[string]string{"message": "Rate limit exceeded. Please try again later."}).
		WithStatus(http.StatusTooManyRequests)
}

func a18OptionalString(value any) *string {
	text, ok := value.(string)
	if !ok {
		return nil
	}

	return &text
}

// a18Number reads a JSON integer or a decimal string, as a provider id may
// arrive either way.
func a18Number(value any) (int64, bool) {
	switch typed := value.(type) {
	case float64:
		if typed != float64(int64(typed)) {
			return 0, false
		}

		return int64(typed), true
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	case json.Number:
		parsed, err := typed.Int64()

		return parsed, err == nil
	case string:
		parsed, err := strconv.ParseInt(typed, 10, 64)

		return parsed, err == nil
	}

	return 0, false
}

// a18MapValue and a18ListValue read the object or list of a provider answer.
func a18MapValue(value any) map[string]any {
	object, _ := value.(map[string]any)

	return object
}

func a18ListValue(value any) []any {
	list, ok := value.([]any)
	if !ok {
		return []any{}
	}

	return list
}

// a18ExtraFields records one "This field is not allowed." error for each key a
// payload carries that the endpoint does not read.
func a18ExtraFields(errors a18Errors, input map[string]any, allowed []string) {
	permitted := make(map[string]bool, len(allowed))
	for _, field := range allowed {
		permitted[field] = true
	}
	for field := range input {
		if !permitted[field] {
			errors.add(field, "This field is not allowed.")
		}
	}
}

// a18IntList reads an integer array of a payload.
func a18IntList(input map[string]any, key string) []int64 {
	values := a18ListValue(input[key])
	list := make([]int64, 0, len(values))
	for _, value := range values {
		if number, ok := a18Number(value); ok {
			list = append(list, number)
		}
	}

	return list
}

func a18StringList(input map[string]any, key string) []string {
	values := a18ListValue(input[key])
	list := make([]string, 0, len(values))
	for _, value := range values {
		text, ok := value.(string)
		if ok {
			list = append(list, text)
		}
	}

	return list
}

// a18UniqueInts removes duplicate ids, keeping the first occurrence.
func a18UniqueInts(values []int64) []int64 {
	seen := make(map[int64]bool, len(values))
	unique := make([]int64, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		unique = append(unique, value)
	}

	return unique
}

func a18UniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		unique = append(unique, value)
	}

	return unique
}

// a18CatalogToken resolves the token a catalog read uses: it validates the
// token reference, loads the token of the provider, and checks that the token
// owner administers the team of the token.
func a18CatalogToken(r *web.Request, provider, notFoundMessage string) (models.CloudProviderToken, *web.Response) {
	teamID, ok := a18TeamID(r)
	if !ok {
		return models.CloudProviderToken{}, a18InvalidToken()
	}

	input := a18QueryInput(r)
	errors := a18Errors{}
	a18TokenReferenceErrors(errors, input)
	if !errors.empty() {
		return models.CloudProviderToken{}, errors.response()
	}

	token, found, err := a18TokenByUUID(r.Context(), teamID, provider, a18TokenUUID(input))
	if err != nil {
		return models.CloudProviderToken{}, web.Fail(err)
	}
	if !found {
		return models.CloudProviderToken{}, a18NotFound(notFoundMessage)
	}
	if failure := a18RequireAdmin(r, token.TeamID); failure != nil {
		return models.CloudProviderToken{}, failure
	}

	return token, nil
}

// a18ServerName is the name of a server the request did not name.
func a18ServerName(input map[string]any) string {
	name, _ := a18StringValue(input, "name")
	if strings.TrimSpace(name) == "" {
		name = str.Random(10)
	}

	return strings.ToLower(strings.TrimSpace(name))
}

// a18BooleanDefault reads a boolean that defaults when the request leaves it
// out or sends null.
func a18BooleanDefault(input map[string]any, key string, fallback bool) bool {
	value, present := input[key]
	if !present || value == nil {
		return fallback
	}

	return a18BoolValue(input, key)
}

// a18InstantValidate is the instant_validate of a create: the request's value
// when it sent one, else whether the token may deploy.
func a18InstantValidate(r *web.Request, input map[string]any) bool {
	if a18Filled(input, "instant_validate") {
		return a18BoolValue(input, "instant_validate")
	}

	return a18HasDeployAbility(r)
}

// a18BooleanOr reads a boolean that falls back only when the request leaves the
// field out, as $request->boolean($key, $default) does. A null value is false.
func a18BooleanOr(input map[string]any, key string, fallback bool) bool {
	if _, present := input[key]; !present {
		return fallback
	}

	return a18BoolValue(input, key)
}

// a18BodyRead reads an optional JSON body. A request without one, such as a
// catalog read, reports the failure and the caller ignores it.
func a18BodyRead(r *web.Request) (map[string]any, *web.Response) {
	return a18Body(r)
}

// a18Index renders the position of an array element in an error field.
func a18Index(index int) string {
	return strconv.Itoa(index)
}

// a18UpdateServerAddress stores the address a provider reported after the
// server row was created, with the provider status column that came with it.
func a18UpdateServerAddress(r *web.Request, server *models.Server, statusColumn string, status *string) error {
	values := db.Values{"ip": server.IP}
	if statusColumn != "" {
		values[statusColumn] = status
	}

	return models.F14Update(r, server, values)
}
