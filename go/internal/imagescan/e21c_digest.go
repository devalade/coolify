package imagescan

import (
	"context"
	"fmt"
	"sort"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/model"

	"app/models"
	"app/notifications"
)

// E21cDigestOutcome is what one team digest found.
type E21cDigestOutcome struct {
	Resources  []notifications.DigestResource
	Ignores    []notifications.DigestIgnore
	Servers    []notifications.DigestServer
	Marks      []E21cDigestMark
	IgnoreKeys []E21cDigestIgnoreMark
	ServerIDs  []int64
}

// E21cDigestIgnoreMark is one ignore a sent digest named.
type E21cDigestIgnoreMark struct {
	Key    string
	Expiry string
}

// E21cDigestSendable reports whether the digest names anything.
func (o E21cDigestOutcome) Sendable() bool {
	return len(o.Resources) > 0 || len(o.Ignores) > 0 || len(o.Servers) > 0
}

// E21cBuildDigest is ImageScanDigestJob::handle, without sending.
func E21cBuildDigest(ctx context.Context, team *models.Team) (E21cDigestOutcome, error) {
	outcome := E21cDigestOutcome{}
	entries, err := E21cTeamVulnerabilities(ctx, team.ID)
	if err != nil {
		return outcome, err
	}
	for _, entry := range entries {
		if !entry.Scanned {
			continue
		}
		digest, marks := e21cResourceDigest(ctx, entry)
		outcome.Marks = append(outcome.Marks, marks...)
		if digest != nil {
			outcome.Resources = append(outcome.Resources, *digest)
		}
	}
	ignores, ignoreMarks, err := e21cEndingIgnores(ctx, team.ID)
	if err != nil {
		return outcome, err
	}
	outcome.Ignores = ignores
	outcome.IgnoreKeys = ignoreMarks
	servers, serverIDs, err := e21cFailingServers(ctx, team.ID)
	if err != nil {
		return outcome, err
	}
	outcome.Servers = servers
	outcome.ServerIDs = serverIDs
	if !outcome.Sendable() {
		return outcome, nil
	}
	order := map[string]int{}
	for index, status := range E21cStatusOrder {
		order[status] = index
	}
	sort.SliceStable(outcome.Resources, func(i, j int) bool {
		first, second := outcome.Resources[i], outcome.Resources[j]
		if order[first.Status] != order[second.Status] {
			return order[first.Status] < order[second.Status]
		}

		return first.Name < second.Name
	})

	return outcome, nil
}

func e21cResourceDigest(ctx context.Context, entry E21cTeamEntry) (*notifications.DigestResource, []E21cDigestMark) {
	owners := []E21dOwner{}
	seen := map[string]bool{}
	for index := range entry.Scans {
		scan := &entry.Scans[index]
		owner, err := E21cLoadOwner(ctx, scan.ResourceType, scan.ResourceID)
		if err != nil {
			continue
		}
		key := owner.MorphType + ":" + fmt.Sprintf("%d", e21cOwnerID(owner))
		if seen[key] || (owner.MorphType == entry.Owner.MorphType && e21cOwnerID(owner) == e21cOwnerID(entry.Owner)) {
			continue
		}
		seen[key] = true
		owners = append(owners, owner)
	}
	if len(owners) == 0 {
		owners = append(owners, entry.Owner)
	}
	plans := []*E21cDigestPlan{}
	for _, owner := range owners {
		plan, err := E21cDigestPlanFor(ctx, owner)
		if err != nil || plan == nil {
			continue
		}
		plans = append(plans, plan)
	}
	if len(plans) == 0 {
		return nil, nil
	}
	needsCheck := entry.Security.Status == SecurityStatusCheckNeeded
	pending := false
	for _, plan := range plans {
		pending = pending || plan.Pending
	}
	if needsCheck && entry.Security.CheckReason != nil && *entry.Security.CheckReason == SecurityReasonVersionsUnchecked && pending {
		return nil, nil
	}
	active := []*E21cDigestPlan{}
	for _, plan := range plans {
		if !plan.Baseline {
			active = append(active, plan)
		}
	}
	holds := func(plan *E21cDigestPlan) bool {
		return len(plan.NewFixable) > len(plan.NewSignalFixable) || len(plan.NewCandidates) > len(plan.NewSignalCandidates)
	}
	bypass := false
	release := false
	for _, plan := range active {
		if len(plan.NewSignalFixable) > 0 || len(plan.NewSignalCandidates) > 0 {
			bypass = true
		}
		if plan.HeldDigests >= 3 && holds(plan) {
			release = true
		}
	}
	report := false
	switch entry.Security.Status {
	case SecurityStatusUpdateNow, SecurityStatusUpdateAvailable:
		for _, plan := range active {
			if len(plan.NewFixable) > 0 || len(plan.NewCandidates) > 0 {
				report = true

				break
			}
		}
	case SecurityStatusCheckNeeded:
		reported := false
		for _, plan := range active {
			if plan.CheckReported {
				reported = true
			}
		}
		report = len(active) > 0 && (bypass || release || !reported)
	}
	marks := []E21cDigestMark{}
	checkReported := needsCheck
	for _, plan := range plans {
		mark := plan.Mark
		mark.CheckReported = &checkReported
		held := 0
		if needsCheck && !plan.Baseline && !release {
			ids := []string{}
			for _, finding := range plan.NewSignalFixable {
				ids = append(ids, finding.ID)
			}
			mark.AddIDs = e21cMerge(mark.AddIDs, ids)
			mark.AddCandidates = e21cMerge(mark.AddCandidates, plan.NewSignalCandidates)
			if holds(plan) {
				held = plan.HeldDigests + 1
			}
		}
		mark.HeldDigests = &held
		marks = append(marks, mark)
	}
	if !report {
		return nil, marks
	}
	action := E21cTeamAction(entry.Security)["text"]
	var actionText *string
	if text, ok := action.(string); ok {
		actionText = &text
	}
	if needsCheck && (bypass || release) {
		if primary := entry.Security.Primary(); primary != nil && primary.Sentence != "" {
			sentence := primary.Sentence
			actionText = &sentence
		}
	}
	badge := ""
	if value := E21dBadge(entry.Security.Status); value != nil {
		badge = *value
	}
	why := []notifications.VulnerabilityWhy{}
	if !(needsCheck && !bypass && !release) {
		for _, entry := range entry.Security.Why {
			why = append(why, notifications.VulnerabilityWhy{
				Title:     entry.Title,
				DisplayID: entry.DisplayID,
				Score:     entry.Score,
				Severity:  entry.Severity,
				Signal:    signalOrEmpty(entry.Signal),
			})
		}
	}
	url := E21cDigestLink(ctx, entry.Owner, E21cBaseURL(ctx))

	return &notifications.DigestResource{
		Name:   entry.Owner.DisplayName(),
		UUID:   entry.Owner.UUID,
		URL:    url,
		Status: string(entry.Security.Status),
		Badge:  badge,
		Action: actionText,
		Why:    why,
	}, marks
}

func e21cEndingIgnores(ctx context.Context, teamID int64) ([]notifications.DigestIgnore, []E21cDigestIgnoreMark, error) {
	rows, err := model.Query[models.ImageScanIgnore]().
		WhereEq("team_id", teamID).
		WhereNotNull("expires_at").
		WhereGt("expires_at", E21cNow(ctx)).
		WhereLe("expires_at", E21cNow(ctx).AddDate(0, 0, 7)).
		OrderBy("expires_at").
		Get(ctx)
	if err != nil {
		return nil, nil, err
	}
	result := []notifications.DigestIgnore{}
	marks := []E21cDigestIgnoreMark{}
	for index := range rows {
		ignore := &rows[index]
		if ignore.ExpiresAt == nil {
			continue
		}
		key := e21cIgnoreCacheKey(ignore)
		cached, ok, _ := cache.Get[string](ctx, key)
		if ok && cached == ignore.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z07:00") {
			continue
		}
		var resource *string
		if ignore.ResourceType != nil && ignore.ResourceID != nil {
			if owner, err := E21cLoadOwner(ctx, *ignore.ResourceType, *ignore.ResourceID); err == nil {
				page, err := E21cPageResource(ctx, owner)
				if err == nil {
					name := page.DisplayName()
					resource = &name
				}
			}
		}
		expires := ignore.ExpiresAt.UTC().Format("2006-01-02")
		result = append(result, notifications.DigestIgnore{
			Resource:  resource,
			ID:        ignore.VulnerabilityID,
			Package:   ignore.Package,
			ExpiresAt: expires,
		})
		marks = append(marks, E21cDigestIgnoreMark{Key: key, Expiry: ignore.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z07:00")})
	}

	return result, marks, nil
}

func e21cIgnoreCacheKey(ignore *models.ImageScanIgnore) string {
	return "image-scan-digest:ignore:" + fmt.Sprintf("%d", ignore.ID)
}

func e21cFailingServers(ctx context.Context, teamID int64) ([]notifications.DigestServer, []int64, error) {
	rows, err := model.Query[models.Server]().WhereEq("team_id", teamID).Get(ctx)
	if err != nil {
		return nil, nil, err
	}
	result := []notifications.DigestServer{}
	ids := []int64{}
	for index := range rows {
		server := &rows[index]
		if server.Settings == nil {
			settings, err := e21cServerSettings(ctx, server)
			if err != nil || settings == nil {
				continue
			}
			server.Settings = settings
		}
		if !server.Settings.IsImageScanEnabled || server.IsTransferredAway() {
			continue
		}
		if E21cFailedRescanDays(ctx, server) < 2 || E21cRescanFailureNotified(ctx, server) {
			continue
		}
		result = append(result, notifications.DigestServer{Name: server.Name, URL: E21cBaseURL(ctx) + "/server/" + server.UUID})
		ids = append(ids, server.ID)
	}

	return result, ids, nil
}

// E21cMarkDigestNotified records the ignores and failing servers a sent
// digest covered.
func E21cMarkDigestNotified(ctx context.Context, outcome E21cDigestOutcome) {
	for _, mark := range outcome.IgnoreKeys {
		expiry, err := time.Parse(time.RFC3339, mark.Expiry)
		ttl := 24 * time.Hour
		if err == nil {
			ttl = expiry.Sub(E21cNow(ctx)) + 24*time.Hour
		}
		if ttl <= 0 {
			ttl = time.Hour
		}
		_ = cache.Put(ctx, mark.Key, mark.Expiry, ttl)
	}
	for _, serverID := range outcome.ServerIDs {
		server, err := model.Find[models.Server](ctx, serverID)
		if err == nil {
			E21cMarkRescanFailureNotified(ctx, &server)
		}
	}
}
