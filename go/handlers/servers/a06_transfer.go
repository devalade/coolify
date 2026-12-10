package servers

import (
	"encoding/json"
	stderrors "errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/servertransfer"
	"app/jobs"
	"app/models"
	"app/policies"
)

// a06TransferKeys are the transfer fields the status endpoint reports from
// server_metadata.transfer.
var a06TransferKeys = []string{
	"status", "export_id", "imported_at", "claimed_at", "transferred_at", "target_instance_url",
}

// A06Status answers GET /api/v1/servers/{uuid}/transfer.
func A06Status(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, failure := a05FindServer(r, teamID)
	if failure != nil {
		return failure
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return a03InvalidToken()
	}
	if err := policies.ViewServer(server)(r.Context(), user); err != nil {
		return a05Forbidden()
	}

	metadata := a06Metadata(server)
	admin, err := user.IsAdminOfTeam(r.Context(), server.TeamID)
	if err != nil {
		return web.Fail(err)
	}

	// The log and the error of a transfer can name hosts and credential
	// problems, so a member sees only the state.
	migration := metadata["migration"]
	if !admin {
		if values, isObject := migration.(map[string]any); isObject {
			redacted := make(map[string]any, len(values))
			for key, value := range values {
				if key == "log" || key == "error" {
					continue
				}
				redacted[key] = value
			}
			migration = redacted
		}
	}

	return web.JSON(map[string]any{
		"server_uuid": server.UUID,
		"transfer":    a06Transfer(metadata),
		"migration":   migration,
	})
}

// A06Migrate answers POST /api/v1/servers/{uuid}/migrate.
func A06Migrate(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	if !a04CanReadSensitive(r.Context()) {
		return web.JSON(map[string]any{
			"message": "Migrating a server requires a token with read:sensitive (or root) ability and the owner team role.",
		}).WithStatus(403)
	}

	server, failure := a05FindServer(r, teamID)
	if failure != nil {
		return failure
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return a03InvalidToken()
	}
	if err := policies.TransferServer(server)(r.Context(), user); err != nil {
		return a05Forbidden()
	}

	input, badRequest := a03JSONBody(r)
	if badRequest != nil {
		return badRequest
	}

	errors := a03Errors{}
	targetURL, urlOK := a06RequiredString(errors, input, "target_url")
	if urlOK && !a03ValidURL(targetURL) {
		errors.add("target_url", "The target url field must be a valid URL.")
	}
	targetToken, _ := a06RequiredString(errors, input, "target_token")
	a03RejectUnknownFields(errors, input, []string{"target_url", "target_token"})
	if errors.any() {
		return errors.response()
	}

	if err := jobs.StartMigrateServerToInstance(
		r.Context(),
		server,
		targetURL,
		targetToken,
		nil,
	); err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}

	fresh, err := model.Find[models.Server](r.Context(), server.ID)
	if err != nil {
		return web.Fail(err)
	}

	var targetURLForAudit any
	if migration, isObject := a06Metadata(&fresh)["migration"].(map[string]any); isObject {
		targetURLForAudit = migration["target_url"]
	}
	audit.LogRequest(r, "api.server.migrate", map[string]any{
		"team_id":     teamID,
		"server_uuid": fresh.UUID,
		"target_url":  audit.URL(targetURLForAudit),
	}, "")

	return web.JSON(map[string]any{
		"server_uuid": fresh.UUID,
		"migration":   a06Metadata(&fresh)["migration"],
		"message":     "Transfer started. Follow it with GET /api/v1/servers/" + fresh.UUID + "/transfer.",
	}).WithStatus(202)
}

// A06Check answers GET /api/v1/servers/import/check.
func A06Check(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	if response := a03RequireTeamAdmin(r, teamID); response != nil {
		return response
	}

	query := a06QueryInput(r)
	systemGithub := a06StringList(query, "system_github_apps")
	systemGitlab := a06StringList(query, "system_gitlab_apps")

	errors := a03Errors{}
	serverUUID, _ := a06RequiredString(errors, query, "server_uuid")
	ipValue, ipIsString := a06RequiredString(errors, query, "ip")
	if ipIsString && !a03ValidServerIP(ipValue) {
		errors.add("ip", "The ip must be a valid IPv4 address, IPv6 address, or hostname.")
	}
	var port int64 = 22
	if value, isInt, present := a03Int(query, "port"); present {
		if !isInt {
			errors.add("port", "The port field must be an integer.")
		} else if value < 1 || value > 65535 {
			errors.add("port", "The port field must be between 1 and 65535.")
		} else {
			port = value
		}
	}
	var schemaVersion int64 = servertransfer.BundleSchemaVersion
	if value, isInt, present := a03Int(query, "schema_version"); present {
		if !isInt {
			errors.add("schema_version", "The schema version field must be an integer.")
		} else {
			schemaVersion = value
		}
	}
	a06ArrayRule(errors, query, "system_github_apps", 100, 64)
	a06ArrayRule(errors, query, "system_gitlab_apps", 100, 64)
	if errors.any() {
		return errors.response()
	}

	missingGithub, err := a06MissingGithubSources(r, systemGithub)
	if err != nil {
		return web.Fail(err)
	}
	missingGitlab, err := a06MissingGitlabSources(r, systemGitlab)
	if err != nil {
		return web.Fail(err)
	}

	ip := strings.TrimSpace(ipValue)
	checks := []map[string]any{
		{
			"label":   "the transfer bundle version is supported",
			"ok":      schemaVersion == servertransfer.BundleSchemaVersion,
			"message": a06OptionalString(a06VersionMessage(schemaVersion)),
		},
	}

	importChecks, err := servertransfer.A06ImportChecks(r.Context(), serverUUID, ip, teamID, true, port)
	if err != nil {
		return web.Fail(err)
	}
	for _, check := range importChecks {
		checks = append(checks, map[string]any{
			"label":   check.Label,
			"ok":      check.OK,
			"message": a06OptionalString(check.Message),
		})
	}

	// The target connects to the server over SSH when it takes over management,
	// so an unreachable server would leave an imported server here that this
	// instance cannot manage.
	probeAllowed := a06ProbeAllowed(ip)
	reachable := probeAllowed && a06ProbeReachable(ip, port)
	checks = append(checks, map[string]any{
		"label":   fmt.Sprintf("the target can reach the SSH port of the server (%s:%d)", ip, port),
		"ok":      reachable,
		"message": a06OptionalString(a06ProbeMessage(reachable, probeAllowed, ip, port)),
	})

	messages := make([]string, 0, len(checks))
	for _, check := range checks {
		if ok, _ := check["ok"].(bool); ok {
			continue
		}
		if message, isString := check["message"].(string); isString {
			messages = append(messages, message)
		}
	}

	response := map[string]any{
		"checks": checks,
		"missing_system_sources": map[string]any{
			"github": missingGithub,
			"gitlab": missingGitlab,
		},
	}
	if len(messages) == 0 {
		response["message"] = "This instance can import the server."

		return web.JSON(response)
	}

	response["message"] = strings.Join(messages, " ")

	return web.JSON(response).WithStatus(422)
}

// A06Import answers POST /api/v1/servers/import.
func A06Import(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	if response := a03RequireTeamAdmin(r, teamID); response != nil {
		return response
	}

	input, badRequest := a03JSONBody(r)
	if badRequest != nil {
		return badRequest
	}

	errors := a03Errors{}
	bundle, bundleIsMap := input["bundle"].(map[string]any)
	if raw, present := input["bundle"]; !present || raw == nil {
		errors.add("bundle", "This field is required.")
	} else if !bundleIsMap {
		errors.add("bundle", "The bundle field must be an array.")
	}
	a05AddBoolean(errors, input, "dry_run")
	a05AddBoolean(errors, input, "preserve_uuids")
	a05AddBoolean(errors, input, "adopt_mode")
	a03RejectUnknownFields(errors, input, []string{"bundle", "dry_run", "preserve_uuids", "adopt_mode"})
	if errors.any() {
		return errors.response()
	}

	options := servertransfer.ImportOptions{
		TeamID:          teamID,
		DryRun:          a04TruthyInput(input, "dry_run"),
		PreserveUUIDs:   a06BooleanValue(input, "preserve_uuids", true),
		AdoptMode:       a06BooleanValue(input, "adopt_mode", true),
		InstanceURL:     a06InstanceURL(r),
		InstanceVersion: a06CoolifyVersion(),
	}

	result, err := servertransfer.A06Import(r.Context(), bundle, options)
	if err != nil {
		payload := map[string]any{"message": err.Error()}
		var validation *servertransfer.A06ValidationError
		if stderrors.As(err, &validation) {
			payload["errors"] = validation.Errors()
		}

		return web.JSON(payload).WithStatus(422)
	}

	payload, err := a06ResultPayload(result, options.InstanceURL)
	if err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.server.import", map[string]any{
		"team_id":     teamID,
		"server_uuid": result.ServerUUID,
		"export_id":   result.ExportID,
		"dry_run":     result.DryRun,
	}, "")

	status := 201
	if result.DryRun {
		status = 200
	}

	return web.JSON(payload).WithStatus(status)
}

// A06Complete answers POST /api/v1/servers/{uuid}/transfer/complete.
func A06Complete(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, failure := a05FindServer(r, teamID)
	if failure != nil {
		return failure
	}

	if response := a03RequireTeamAdmin(r, server.TeamID); response != nil {
		return response
	}

	// The complete endpoint does not call validateIncomingRequest: an empty or
	// unreadable body reads as no fields at all.
	input, err := a03ObjectBody(r)
	if err != nil {
		input = map[string]any{}
	}

	errors := a03Errors{}
	exportID, exportOK := a04NullableString(errors, input, "export_id")
	exportID = strings.TrimSpace(exportID)
	targetInstanceURL, urlOK := a04NullableString(errors, input, "target_instance_url")
	if errors.any() {
		return errors.response()
	}

	var targetPointer *string
	if urlOK && strings.TrimSpace(targetInstanceURL) != "" {
		normalized, err := servertransfer.A06ValidateInstanceURL(r.Context(), targetInstanceURL)
		if err != nil {
			return web.JSON(map[string]any{
				"message": "Validation failed.",
				"errors":  map[string][]string{"target_instance_url": {err.Error()}},
			}).WithStatus(422)
		}
		targetPointer = &normalized
	}

	var exportPointer *string
	if _, present := input["export_id"]; present && exportOK {
		exportPointer = &exportID
	}

	result, err := servertransfer.A06MarkTransferred(r.Context(), server, exportPointer, targetPointer)
	if err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}

	audit.LogRequest(r, "api.server.transfer_complete", map[string]any{
		"team_id":     teamID,
		"server_uuid": server.UUID,
		"export_id":   exportPointer,
	}, "")

	return web.JSON(result)
}

// a06Metadata is server.server_metadata as an object, never nil.
func a06Metadata(server *models.Server) map[string]any {
	if server.ServerMetadata == nil || server.ServerMetadata.V == nil {
		return map[string]any{}
	}

	return server.ServerMetadata.V
}

// a06Transfer applies the only() of the status endpoint. An absent transfer is
// an empty JSON array, as collect([])->only()->all() encodes it.
func a06Transfer(metadata map[string]any) any {
	values, isObject := metadata["transfer"].(map[string]any)
	if !isObject {
		return []any{}
	}

	transfer := map[string]any{}
	for _, key := range a06TransferKeys {
		if value, exists := values[key]; exists {
			transfer[key] = value
		}
	}

	return transfer
}

// a06QueryInput is request.query() as a map: a repeated key, or a key with a
// bracket suffix such as tags[] or tags[0], is a list. PHP's parser builds the
// same nested array from both forms.
func a06QueryInput(r *web.Request) map[string]any {
	input := map[string]any{}
	for name, values := range r.URL.Query() {
		key := name
		if bracket := strings.Index(name, "["); bracket >= 0 {
			key = name[:bracket]
		}
		if len(values) == 1 && key == name {
			input[key] = values[0]
			continue
		}
		list, _ := input[key].([]any)
		for _, value := range values {
			list = append(list, value)
		}
		input[key] = list
	}

	return input
}

// a06StringList reads a list field that validation already accepted as strings.
func a06StringList(input map[string]any, field string) []string {
	values, _ := input[field].([]any)
	list := make([]string, 0, len(values))
	for _, value := range values {
		if text, isString := value.(string); isString {
			list = append(list, text)
		}
	}

	return list
}

// a06RequiredString applies the required|string rules of a field.
func a06RequiredString(errors a03Errors, input map[string]any, field string) (string, bool) {
	raw, present := input[field]
	if !present || raw == nil {
		errors.add(field, "This field is required.")

		return "", false
	}
	text, isString := raw.(string)
	if !isString {
		errors.add(field, "The "+a05Label(field)+" field must be a string.")

		return "", false
	}
	// TrimStrings and ConvertEmptyStringsToNull run before validation in PHP.
	if strings.TrimSpace(text) == "" {
		errors.add(field, "This field is required.")

		return "", false
	}

	return text, true
}

// a06ArrayRule applies nullable|array|max:count with string|max:length items.
func a06ArrayRule(errors a03Errors, input map[string]any, field string, maxItems, maxLength int) {
	raw, present := input[field]
	if !present || raw == nil {
		return
	}
	label := a05Label(field)
	list, isList := raw.([]any)
	if !isList {
		errors.add(field, "The "+label+" field must be an array.")

		return
	}
	if len(list) > maxItems {
		errors.add(field, fmt.Sprintf("The %s field must not have more than %d items.", label, maxItems))
	}
	for index, item := range list {
		attribute := fmt.Sprintf("%s.%d", label, index)
		text, isString := item.(string)
		if !isString {
			errors.add(field, "The "+attribute+" field must be a string.")

			continue
		}
		if len([]rune(text)) > maxLength {
			errors.add(field, fmt.Sprintf("The %s field may not be greater than %d characters.", attribute, maxLength))
		}
	}
}

// a06MissingGithubSources lists the system-wide GitHub Apps a request names
// that this instance does not have. System sources are not transferred.
func a06MissingGithubSources(r *web.Request, requested []string) ([]string, error) {
	if len(requested) == 0 {
		return []string{}, nil
	}
	uuids, err := model.Query[models.GithubApp]().
		WhereEq("is_system_wide", true).
		WhereIn("uuid", requested).
		Pluck[string](r.Context(), "uuid")
	if err != nil {
		return nil, fmt.Errorf("load the system GitHub Apps: %w", err)
	}

	return a06Absent(requested, uuids), nil
}

// a06MissingGitlabSources is a06MissingGithubSources for GitLab Apps.
func a06MissingGitlabSources(r *web.Request, requested []string) ([]string, error) {
	if len(requested) == 0 {
		return []string{}, nil
	}
	uuids, err := model.Query[models.GitlabApp]().
		WhereEq("is_system_wide", true).
		WhereIn("uuid", requested).
		Pluck[string](r.Context(), "uuid")
	if err != nil {
		return nil, fmt.Errorf("load the system GitLab Apps: %w", err)
	}

	return a06Absent(requested, uuids), nil
}

// a06Absent returns the values of wanted that known does not hold, in the order
// of wanted.
func a06Absent(wanted, known []string) []string {
	present := make(map[string]bool, len(known))
	for _, value := range known {
		present[value] = true
	}
	missing := make([]string, 0, len(wanted))
	for _, value := range wanted {
		if !present[value] {
			missing = append(missing, value)
		}
	}

	return missing
}

// a06OptionalString is the JSON value of a nullable message: null, or the text.
func a06OptionalString(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}

// a06VersionMessage is the message of the bundle version check.
func a06VersionMessage(schemaVersion int64) *string {
	if schemaVersion == servertransfer.BundleSchemaVersion {
		return nil
	}
	message := fmt.Sprintf(
		"This instance reads transfer bundle version %d, but the source sends version %d. Upgrade both instances to the same Coolify version.",
		servertransfer.BundleSchemaVersion,
		schemaVersion,
	)

	return &message
}

// a06ProbeAllowed reports whether the check endpoint may connect to the host.
// A self-hosted instance may probe any address; Cloud refuses a private,
// loopback, or link-local target so users cannot scan its own network.
func a06ProbeAllowed(host string) bool {
	if !a06IsCloud() {
		return true
	}

	address := strings.Trim(host, "[]")
	if net.ParseIP(address) == nil {
		resolved, err := net.LookupHost(address)
		if err != nil || len(resolved) == 0 {
			return false
		}
		address = resolved[0]
	}
	ip := net.ParseIP(address)

	return ip != nil && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() &&
		!ip.IsUnspecified() && !ip.IsMulticast()
}

// a06ProbeReachable opens the SSH port of the server, as @fsockopen does.
func a06ProbeReachable(host string, port int64) bool {
	address := strings.Trim(host, "[]")
	connection, err := net.DialTimeout("tcp", net.JoinHostPort(address, fmt.Sprint(port)), 5*time.Second)
	if err != nil {
		return false
	}
	_ = connection.Close()

	return true
}

// a06ProbeMessage is the message of the SSH port check.
func a06ProbeMessage(reachable, allowed bool, host string, port int64) *string {
	if reachable {
		return nil
	}
	var message string
	switch {
	case !allowed:
		message = fmt.Sprintf("This instance cannot connect to %s: it is a private, loopback, or link-local address, or it does not resolve to a public IPv4 address. Use the public IP address of the server.", host)
	default:
		message = fmt.Sprintf("This instance cannot reach the server at %s:%d. Allow SSH from this instance to the server, then transfer again.", host, port)
	}

	return &message
}

// a06BooleanValue is Request::boolean(): an absent key reads the default, and a
// present value goes through FILTER_VALIDATE_BOOLEAN.
func a06BooleanValue(input map[string]any, field string, fallback bool) bool {
	raw, present := input[field]
	if !present || raw == nil {
		return fallback
	}
	switch typed := raw.(type) {
	case bool:
		return typed
	case json.Number:
		return typed.String() == "1"
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "on", "yes":
			return true
		}
	}

	return false
}

// a06IsCloud is isCloud(): everything that is not a self-hosted install.
func a06IsCloud() bool {
	return !a03SelfHosted()
}

// a06CoolifyVersion is config('constants.coolify.version').
func a06CoolifyVersion() string {
	return os.Getenv("COOLIFY_VERSION")
}

// a06InstanceURL is rtrim(instanceSettings()->fqdn ?: config('app.url'), '/').
func a06InstanceURL(r *web.Request) string {
	settings, err := models.InstanceSettingsFor(r.Context())
	if err == nil && settings != nil && settings.FQDN != nil && *settings.FQDN != "" {
		return strings.TrimRight(*settings.FQDN, "/")
	}

	return strings.TrimRight(os.Getenv("APP_URL"), "/")
}

// a06ResultPayload is the JSON of an import result, plus the server URL that
// PHP adds when the claim succeeded.
func a06ResultPayload(result *servertransfer.ImportResult, instanceURL string) (map[string]any, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode the import result: %w", err)
	}
	payload := map[string]any{}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("decode the import result: %w", err)
	}
	if result.Claimed && result.ServerUUID != nil {
		payload["server_url"] = strings.TrimRight(instanceURL, "/") + "/server/" + *result.ServerUUID
	}

	return payload, nil
}
