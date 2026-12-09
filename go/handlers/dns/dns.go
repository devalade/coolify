// Package dns serves the managed DNS records of the REST API: the zones of the
// team's Cloudflare tokens and the records of an application or a service.
package dns

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	manageddns "app/internal/dns"
	"app/middleware"
	"app/models"
)

var a19Required = rule.Required.Message("This field is required.")

// A19Zone is one DNS zone of the team, as the zones endpoint returns it.
type A19Zone struct {
	Zone                 string  `json:"zone"`
	AccountName          *string `json:"account_name"`
	IntegrationTokenUUID string  `json:"integration_token_uuid"`
	IntegrationTokenName string  `json:"integration_token_name"`
	ManagedRecordsCount  int     `json:"managed_records_count"`
}

// Zones lists the DNS zones that the Cloudflare tokens of the team can access.
func Zones(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return apiresponse.A19Unauthenticated()
	}
	if failure := a19RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	zones, err := model.Query[models.DnsProviderZone]().
		WhereHas("integration_token", func(q *model.Builder[models.IntegrationToken]) *model.Builder[models.IntegrationToken] {
			return q.WhereEq("team_id", teamID).WhereEq("provider", models.IntegrationProviderCloudflare)
		}).
		With("integration_token").
		OrderBy("name").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the DNS zones of team %d: %w", teamID, err))
	}

	bodies := make([]A19Zone, 0, len(zones))
	for index := range zones {
		zone := &zones[index]
		count, err := db.Table("managed_dns_records").WhereEq("dns_provider_zone_id", zone.ID).Count(r)
		if err != nil {
			return web.Fail(fmt.Errorf("count the DNS records of zone %d: %w", zone.ID, err))
		}
		body := A19Zone{
			Zone:                zone.Name,
			AccountName:         zone.AccountName,
			ManagedRecordsCount: count,
		}
		if zone.IntegrationToken != nil {
			body.IntegrationTokenUUID = zone.IntegrationToken.UUID
			body.IntegrationTokenName = zone.IntegrationToken.Name
		}
		bodies = append(bodies, body)
	}

	return web.JSON(bodies)
}

// ApplicationStatus answers GET /api/v1/applications/{uuid}/dns.
func ApplicationStatus(r *web.Request) *web.Response {
	resource, failure := a19FindApplication(r, a19LevelRead)
	if failure != nil {
		return failure
	}

	return a19Status(r, resource)
}

// ServiceStatus answers GET /api/v1/services/{uuid}/dns.
func ServiceStatus(r *web.Request) *web.Response {
	resource, failure := a19FindService(r, a19LevelRead)
	if failure != nil {
		return failure
	}

	return a19Status(r, resource)
}

// ApplicationCreate answers POST /api/v1/applications/{uuid}/dns.
func ApplicationCreate(r *web.Request) *web.Response {
	resource, failure := a19FindApplication(r, a19LevelWrite)
	if failure != nil {
		return failure
	}

	return a19Create(r, resource)
}

// ServiceCreate answers POST /api/v1/services/{uuid}/dns.
func ServiceCreate(r *web.Request) *web.Response {
	resource, failure := a19FindService(r, a19LevelWrite)
	if failure != nil {
		return failure
	}

	return a19Create(r, resource)
}

// ApplicationReplace answers POST /api/v1/applications/{uuid}/dns/replace.
func ApplicationReplace(r *web.Request) *web.Response {
	resource, failure := a19FindApplication(r, a19LevelWrite)
	if failure != nil {
		return failure
	}

	return a19Replace(r, resource)
}

// ServiceReplace answers POST /api/v1/services/{uuid}/dns/replace.
func ServiceReplace(r *web.Request) *web.Response {
	resource, failure := a19FindService(r, a19LevelWrite)
	if failure != nil {
		return failure
	}

	return a19Replace(r, resource)
}

// ApplicationRelease answers DELETE /api/v1/applications/{uuid}/dns/{hostname}.
func ApplicationRelease(r *web.Request) *web.Response {
	resource, failure := a19FindApplication(r, a19LevelWrite)
	if failure != nil {
		return failure
	}

	return a19Release(r, resource)
}

// ServiceRelease answers DELETE /api/v1/services/{uuid}/dns/{hostname}.
func ServiceRelease(r *web.Request) *web.Response {
	resource, failure := a19FindService(r, a19LevelWrite)
	if failure != nil {
		return failure
	}

	return a19Release(r, resource)
}

type a19CreateBody struct {
	Hostname             string  `json:"hostname"`
	IntegrationTokenUUID *string `json:"integration_token_uuid"`
	Address              *string `json:"address"`
}

func (b *a19CreateBody) Rules() validation.Rules {
	return validation.For(b, rule.Field(&b.Hostname, a19Required, rule.Max(255)))
}

type a19ReplaceBody struct {
	Hostname             string  `json:"hostname"`
	IntegrationTokenUUID *string `json:"integration_token_uuid"`
	RecordID             string  `json:"record_id"`
	Current              string  `json:"current"`
	Address              *string `json:"address"`
}

func (b *a19ReplaceBody) Rules() validation.Rules {
	return validation.For(b,
		rule.Field(&b.Hostname, a19Required, rule.Max(255)),
		rule.Field(&b.RecordID, a19Required),
		rule.Field(&b.Current, a19Required),
	)
}

func a19Status(r *web.Request, resource manageddns.ResourceRef) *web.Response {
	records := &manageddns.ResourceRecords{}
	status, err := records.Status(r, resource)
	if err != nil {
		return web.Fail(fmt.Errorf("read the DNS status of %s %d: %w", resource.Type, resource.ID, err))
	}

	return web.JSON(status)
}

func a19Create(r *web.Request, resource manageddns.ResourceRef) *web.Response {
	body, failure := apiresponse.A16Validate[a19CreateBody](r, []string{"hostname", "integration_token_uuid", "address"})
	if failure != nil {
		return failure
	}

	records := &manageddns.ResourceRecords{}
	record, err := records.Create(r, resource, body.Hostname, body.IntegrationTokenUUID, body.Address)
	if err != nil {
		return a19DNSFailure(r, err, strings.ToLower(body.Hostname))
	}

	if failure := a19LoadToken(r, record); failure != nil {
		return failure
	}

	return web.JSON(map[string]any{"record": manageddns.RecordDataOf(record)}).WithStatus(http.StatusCreated)
}

func a19Replace(r *web.Request, resource manageddns.ResourceRef) *web.Response {
	body, failure := apiresponse.A16Validate[a19ReplaceBody](r, []string{"hostname", "integration_token_uuid", "record_id", "current", "address"})
	if failure != nil {
		return failure
	}

	records := &manageddns.ResourceRecords{}
	record, err := records.Replace(r, resource, body.Hostname, body.IntegrationTokenUUID, body.RecordID, body.Current, body.Address)
	if err != nil {
		return a19DNSFailure(r, err, strings.ToLower(body.Hostname))
	}

	if failure := a19LoadToken(r, record); failure != nil {
		return failure
	}

	return web.JSON(map[string]any{"record": manageddns.RecordDataOf(record)})
}

func a19Release(r *web.Request, resource manageddns.ResourceRef) *web.Response {
	hostname := r.PathValue("hostname")
	records := &manageddns.ResourceRecords{}
	result, err := records.Release(r, resource, hostname, a19DeleteRecord(r))
	if err != nil {
		var invalid *manageddns.ValidationError
		switch {
		case errors.As(err, &invalid):
			return apiresponse.A19ValidationFailed(map[string][]string{invalid.Field: {invalid.Message}})
		case errors.Is(err, manageddns.ErrManagedRecordNotFound):
			return apiresponse.A19Message(http.StatusNotFound, "No managed DNS record of this resource for "+hostname+".")
		default:
			return web.Fail(fmt.Errorf("release %s of %s %d: %w", hostname, resource.Type, resource.ID, err))
		}
	}

	if result == nil {
		return web.JSON(map[string]any{
			"result":  "kept",
			"message": "The DNS record was kept: another resource uses the hostname, or delete_record was false.",
		})
	}

	switch *result {
	case manageddns.Busy:
		return apiresponse.A19Message(http.StatusLocked, a19BusyMessage(hostname))
	case manageddns.Failed:
		return apiresponse.A19Message(http.StatusBadGateway, "Cloudflare did not respond. The record was left untouched; try again.")
	case manageddns.Deleted:
		return a19Released("deleted", "The DNS record was deleted.")
	case manageddns.AlreadyGone:
		return a19Released("already_gone", "The DNS record no longer existed.")
	case manageddns.NotOwned:
		return a19Released("not_owned", "Coolify did not create the DNS record, so it was kept.")
	case manageddns.ChangedExternally:
		return a19Released("changed_externally", "The DNS record changed outside Coolify, so it was kept.")
	default:
		return a19Released(string(*result), "The DNS record was kept: another resource uses the hostname, or delete_record was false.")
	}
}

func a19Released(result, message string) *web.Response {
	return web.JSON(map[string]any{"result": result, "message": message})
}

// a19DNSFailure turns the errors of a DNS change into the answers of the PHP
// controller.
func a19DNSFailure(r *web.Request, err error, hostname string) *web.Response {
	var invalid *manageddns.ValidationError
	var conflict *manageddns.ConflictError
	var busy *manageddns.BusyError
	switch {
	case errors.As(err, &invalid):
		return apiresponse.A19ValidationFailed(map[string][]string{invalid.Field: {invalid.Message}})
	case errors.As(err, &conflict):
		return web.JSON(map[string]any{
			"message": conflict.Error(),
			"conflict": map[string]any{
				"record_id": conflict.ProviderRecordID,
				"current":   conflict.CurrentValue,
				"proposed":  conflict.ProposedValue,
			},
		}).WithStatus(http.StatusConflict)
	case errors.As(err, &busy):
		return apiresponse.A19Message(http.StatusLocked, a19BusyMessage(hostname))
	case err.Error() == manageddns.TeamWideAccessMessage:
		return apiresponse.A19Forbidden(manageddns.TeamWideAccessMessage)
	default:
		return apiresponse.A19Message(http.StatusBadRequest, err.Error())
	}
}

// a19LoadToken loads the token of a record so its view carries the token uuid,
// as the PHP controller loads the relationship before it serializes.
func a19LoadToken(r *web.Request, record *models.ManagedDnsRecord) *web.Response {
	if record == nil || record.IntegrationToken != nil {
		return nil
	}
	token, err := model.Find[models.IntegrationToken](r, record.IntegrationTokenID)
	if err != nil {
		return web.Fail(fmt.Errorf("load the token of managed DNS record %d: %w", record.ID, err))
	}
	record.IntegrationToken = &token

	return nil
}

// a19BusyMessage is the 423 body of a locked hostname.
func a19BusyMessage(hostname string) string {
	return "Another DNS change for " + hostname + " is in progress. Try again in a few seconds."
}

// a19DeleteRecord reads Laravel's boolean() of the delete_record query
// parameter: true unless the client sends a false value.
func a19DeleteRecord(r *web.Request) bool {
	value, present := r.URL.Query()["delete_record"]
	if !present || len(value) == 0 {
		return true
	}

	switch strings.ToLower(strings.TrimSpace(value[0])) {
	case "1", "true", "on", "yes":
		return true
	case "0", "false", "off", "no", "":
		return false
	}

	return true
}

type a19Level string

const (
	a19LevelRead  a19Level = "read"
	a19LevelWrite a19Level = "write"
)

// a19FindApplication loads the application of the token team named by the uuid
// route parameter, and applies the policy level.
func a19FindApplication(r *web.Request, level a19Level) (manageddns.ResourceRef, *web.Response) {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return manageddns.ResourceRef{}, apiresponse.A19Unauthenticated()
	}

	application, err := models.ApplicationsOwnedByTeam(teamID).WhereEq("uuid", r.PathValue("uuid")).First(r)
	if db.IsNotFound(err) {
		return manageddns.ResourceRef{}, apiresponse.A19Message(http.StatusNotFound, "Application not found.")
	}
	if err != nil {
		return manageddns.ResourceRef{}, web.Fail(fmt.Errorf("find application %q: %w", r.PathValue("uuid"), err))
	}

	if level == a19LevelWrite {
		allowed, err := a19CanWrite(r, teamID)
		if err != nil {
			return manageddns.ResourceRef{}, web.Fail(err)
		}
		if !allowed {
			return manageddns.ResourceRef{}, apiresponse.A19Forbidden("You need at least admin or owner permissions to update this application.")
		}
	}

	server, err := application.DestinationServer(r)
	if err != nil {
		return manageddns.ResourceRef{}, web.Fail(err)
	}
	uuid, name := application.UUID, application.Name

	return manageddns.ResourceRef{
		Type:   manageddns.ApplicationType,
		ID:     application.ID,
		UUID:   &uuid,
		Name:   &name,
		TeamID: teamID,
		Server: server,
	}, nil
}

// a19FindService loads the service of the token team named by the uuid route
// parameter, and applies the policy level.
func a19FindService(r *web.Request, level a19Level) (manageddns.ResourceRef, *web.Response) {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return manageddns.ResourceRef{}, apiresponse.A19Unauthenticated()
	}

	service, err := model.Query[models.Service]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereNull("deleted_at").
		WhereEq("uuid", r.PathValue("uuid")).
		With("server").
		First(r)
	if db.IsNotFound(err) {
		return manageddns.ResourceRef{}, apiresponse.A19Message(http.StatusNotFound, "Service not found.")
	}
	if err != nil {
		return manageddns.ResourceRef{}, web.Fail(fmt.Errorf("find service %q: %w", r.PathValue("uuid"), err))
	}

	if level == a19LevelWrite {
		allowed, err := a19CanWrite(r, teamID)
		if err != nil {
			return manageddns.ResourceRef{}, web.Fail(err)
		}
		if !allowed {
			return manageddns.ResourceRef{}, apiresponse.A19Forbidden("")
		}
	}

	uuid, name := service.UUID, service.Name

	return manageddns.ResourceRef{
		Type:   `App\Models\Service`,
		ID:     service.ID,
		UUID:   &uuid,
		Name:   &name,
		TeamID: teamID,
		Server: service.Server,
	}, nil
}

// a19RequireAdmin answers 403 when the user is not an admin or owner of teamID.
func a19RequireAdmin(r *web.Request, teamID int64) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return apiresponse.A19Unauthenticated()
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return apiresponse.A19Forbidden("")
	}

	return nil
}

// a19CanWrite reports whether the user may change the resources of teamID. The
// resource access grants of a member arrive with the policy port (M-17); until
// then a member needs a write grant on the whole team.
func a19CanWrite(r *web.Request, teamID int64) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}
	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return false, fmt.Errorf("load the role of user %d in team %d: %w", user.ID, teamID, err)
	}
	if role.IsAdmin() {
		return true, nil
	}

	membership, err := db.Table("team_user").
		WhereEq("user_id", user.ID).
		WhereEq("team_id", teamID).
		First[struct {
		Access *db.JSON[[]struct {
			Scope  string   `json:"scope"`
			Levels []string `json:"levels"`
		}] `db:"access"`
	}](r)
	if db.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load the membership of user %d in team %d: %w", user.ID, teamID, err)
	}
	if membership.Access == nil {
		return false, nil
	}
	for _, grant := range membership.Access.V {
		if grant.Scope != "team" {
			continue
		}
		for _, level := range grant.Levels {
			if level == "write" || level == "delete" || level == "root" {
				return true, nil
			}
		}
	}

	return false, nil
}
