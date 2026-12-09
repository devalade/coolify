package imagescan

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/model"

	"app/models"
)

// E21cStatusOrder is TeamVulnerabilities::STATUS_ORDER.
var E21cStatusOrder = []string{"update_now", "update_available", "no_fix", "check_needed", "ok", "not_checked"}

// E21cTeamEntry is one resource row of the team security page, reduced to
// what the digest reads.
type E21cTeamEntry struct {
	Owner    E21dOwner
	TeamID   int64
	Scanned  bool
	Scans    []models.ImageScan
	Security ResourceSecurity
}

// E21cTeamVulnerabilities is TeamVulnerabilities::load for the digest: the
// applications, services, and databases of a team whose images Coolify scans,
// with their stored status. Access control for the page belongs to the UI
// tasks; the digest has no request.
func E21cTeamVulnerabilities(ctx context.Context, teamID int64) ([]E21cTeamEntry, error) {
	projectIDs, err := model.Query[models.Project]().WhereEq("team_id", teamID).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("load the projects of team %d: %w", teamID, err)
	}
	if len(projectIDs) == 0 {
		return []E21cTeamEntry{}, nil
	}
	environmentIDs, err := model.Query[models.Environment]().
		WhereIn("project_id", e21cAnySlice(projectIDs)).
		Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("load the environments of team %d: %w", teamID, err)
	}
	if len(environmentIDs) == 0 {
		return []E21cTeamEntry{}, nil
	}
	entries := []E21cTeamEntry{}
	applications, err := model.Query[models.Application]().WhereIn("environment_id", e21cAnySlice(environmentIDs)).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the applications of team %d: %w", teamID, err)
	}
	for index := range applications {
		entry, err := e21cTeamEntryFor(ctx, &applications[index], teamID)
		if err != nil {
			return nil, err
		}
		if entry != nil {
			entries = append(entries, *entry)
		}
	}
	services, err := model.Query[models.Service]().WhereIn("environment_id", e21cAnySlice(environmentIDs)).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the services of team %d: %w", teamID, err)
	}
	for index := range services {
		entry, err := e21cTeamEntryFor(ctx, &services[index], teamID)
		if err != nil {
			return nil, err
		}
		if entry != nil {
			entries = append(entries, *entry)
		}
	}
	databases, err := e21cDatabasesOfEnvironments(ctx, environmentIDs)
	if err != nil {
		return nil, err
	}
	for _, database := range databases {
		entry, err := e21cTeamEntryFor(ctx, database, teamID)
		if err != nil {
			return nil, err
		}
		if entry != nil {
			entries = append(entries, *entry)
		}
	}

	return entries, nil
}

func e21cDatabasesOfEnvironments(ctx context.Context, environmentIDs []int64) ([]any, error) {
	result := []any{}
	queries := []func() ([]int64, error){}
	collect := func(query *model.Builder[models.StandalonePostgresql]) error { return nil }
	_ = collect
	_ = queries

	postgres, err := model.Query[models.StandalonePostgresql]().WhereIn("environment_id", e21cAnySlice(environmentIDs)).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range postgres {
		result = append(result, &postgres[index])
	}
	mysql, err := model.Query[models.StandaloneMysql]().WhereIn("environment_id", e21cAnySlice(environmentIDs)).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range mysql {
		result = append(result, &mysql[index])
	}
	mariadb, err := model.Query[models.StandaloneMariadb]().WhereIn("environment_id", e21cAnySlice(environmentIDs)).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range mariadb {
		result = append(result, &mariadb[index])
	}
	mongodb, err := model.Query[models.StandaloneMongodb]().WhereIn("environment_id", e21cAnySlice(environmentIDs)).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range mongodb {
		result = append(result, &mongodb[index])
	}
	redis, err := model.Query[models.StandaloneRedis]().WhereIn("environment_id", e21cAnySlice(environmentIDs)).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range redis {
		result = append(result, &redis[index])
	}
	keydb, err := model.Query[models.StandaloneKeydb]().WhereIn("environment_id", e21cAnySlice(environmentIDs)).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range keydb {
		result = append(result, &keydb[index])
	}
	dragonfly, err := model.Query[models.StandaloneDragonfly]().WhereIn("environment_id", e21cAnySlice(environmentIDs)).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range dragonfly {
		result = append(result, &dragonfly[index])
	}
	clickhouse, err := model.Query[models.StandaloneClickhouse]().WhereIn("environment_id", e21cAnySlice(environmentIDs)).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range clickhouse {
		result = append(result, &clickhouse[index])
	}
	sqlite, err := model.Query[models.StandaloneSqlite]().WhereIn("environment_id", e21cAnySlice(environmentIDs)).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range sqlite {
		result = append(result, &sqlite[index])
	}

	return result, nil
}

func e21cTeamEntryFor(ctx context.Context, resource any, teamID int64) (*E21cTeamEntry, error) {
	owner, err := E21cOwnerOf(ctx, resource)
	if err != nil {
		return nil, err
	}
	on, err := E21cIsScanOn(ctx, resource)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, nil
	}
	scans, err := E21cCurrentFor(ctx, owner)
	if err != nil {
		return nil, err
	}
	security, err := E21cStoredStatus(ctx, owner)
	if err != nil {
		return nil, err
	}

	return &E21cTeamEntry{Owner: owner, TeamID: teamID, Scanned: len(scans) > 0, Scans: scans, Security: security}, nil
}

// E21cStoredStatus is SecurityStatus::stored for one resource.
func E21cStoredStatus(ctx context.Context, owner E21dOwner) (ResourceSecurity, error) {
	off, err := e21cOffStateOfOwner(ctx, owner)
	if err != nil {
		return ResourceSecurity{}, err
	}
	if off != "" {
		return e21dNotChecked(off), nil
	}
	owners := []E21dOwner{owner}
	if owner.IsService() {
		service, err := model.Find[models.Service](ctx, e21cOwnerID(owner))
		if err != nil {
			return ResourceSecurity{}, fmt.Errorf("load service %d: %w", e21cOwnerID(owner), err)
		}
		loaded, err := E21cOwnersOf(ctx, &service)
		if err != nil {
			return ResourceSecurity{}, err
		}
		owners = loaded
	}
	groups := []E21dImageGroup{}
	for _, member := range owners {
		if owner.IsService() && !E21cIsScanTarget(member) {
			continue
		}
		scans, err := E21cCurrentFor(ctx, member)
		if err != nil {
			return ResourceSecurity{}, err
		}
		parts := []ResourceSecurity{}
		for index := range scans {
			scan := &scans[index]
			if stored, ok := E21dSecurityStatusFromStored(scan); ok {
				parts = append(parts, stored)

				continue
			}
			parts = append(parts, e21dNotChecked(SecurityNotScanned))
		}
		unchecked := 0
		if owner.IsService() {
			unchecked, err = E21cUncheckedComposeImages(ctx, member, scans)
			if err != nil {
				return ResourceSecurity{}, err
			}
		}
		groups = append(groups, E21dImageGroup{Parts: parts, Unchecked: unchecked})
	}

	return E21dCombineGroups(groups, owner.IsService(), E21cNow(ctx)), nil
}

func e21cOffStateOfOwner(ctx context.Context, owner E21dOwner) (string, error) {
	resource := e21cOwnerModelRef(owner)
	if owner.IsApplication() {
		application, err := model.Find[models.Application](ctx, e21cOwnerID(owner))
		if err != nil {
			return "server", nil
		}

		return E21cOffState(ctx, &application, nil)
	}
	if resource == nil {
		return "", nil
	}

	return E21cOffState(ctx, resource, nil)
}

// E21cVulnerabilitiesPath is TeamVulnerabilities::vulnerabilitiesUrl for a
// resource, as a path.
func E21cVulnerabilitiesPath(ctx context.Context, owner E21dOwner) string {
	page, err := E21cPageResource(ctx, owner)
	if err != nil {
		page = owner
	}
	environmentID, err := e21cOwnerEnvironmentID(ctx, page)
	if err != nil || environmentID == 0 {
		return ""
	}
	environment, err := model.Find[models.Environment](ctx, environmentID)
	if err != nil {
		return ""
	}
	project, err := model.Find[models.Project](ctx, environment.ProjectID)
	if err != nil {
		return ""
	}
	kind := "database"
	switch {
	case page.IsApplication():
		kind = "application"
	case page.IsService():
		kind = "service"
	}

	return "/project/" + project.UUID + "/environment/" + environment.UUID + "/" + kind + "/" + page.UUID + "/vulnerabilities"
}

// E21cTeamAction is TeamVulnerabilities::action.
func E21cTeamAction(security ResourceSecurity) map[string]any {
	return E21dTeamAction(security, E21cNow(context.Background()))
}

// E21cDigestResourceSentence is VulnerabilityDigest::resourceSentence.
func E21cDigestResourceSentence(badge string, action *string) string {
	text := badge + ". "
	if action != nil {
		text += *action
	}

	return strings.TrimSpace(text)
}
