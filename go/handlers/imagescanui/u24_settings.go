package imagescanui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/imagescan"
	"app/models"
	"app/policies"
)

// Option is one entry of a rule select.
type Option struct {
	Value       string  `json:"value"`
	Label       string  `json:"label"`
	Description *string `json:"description,omitempty"`
}

// IgnoreView is one row of the ignored findings table.
type IgnoreView struct {
	UUID            string  `json:"uuid"`
	VulnerabilityID *string `json:"vulnerabilityId"`
	Package         *string `json:"package"`
	Reason          string  `json:"reason"`
	ExpiresAt       string  `json:"expiresAt"`
	SetFor          string  `json:"setFor"`
	TeamWide        bool    `json:"teamWide"`
	// Action is remove, team-link, or empty.
	Action string `json:"action"`
}

// SettingsView is what ScanSettings renders: the rules of one level and its
// ignores. A rule value of "" inherits from the level above.
type SettingsView struct {
	ScopeType string `json:"scopeType"`
	ScopeUUID string `json:"scopeUuid"`
	// ScopeKey is what the write endpoints take as the scope identifier.
	ScopeKey              string            `json:"scopeKey"`
	CanEdit               bool              `json:"canEdit"`
	IgnoreOnly            bool              `json:"ignoreOnly"`
	GateMode              string            `json:"gateMode"`
	OnScanError           string            `json:"onScanError"`
	CountMedium           string            `json:"countMedium"`
	AppScanEnabled        bool              `json:"appScanEnabled"`
	BuildsByTeam          string            `json:"buildsByTeam"`
	ScanNewServers        bool              `json:"scanNewServers"`
	InheritLabels         map[string]string `json:"inheritLabels"`
	GateModeOptions       []Option          `json:"gateModeOptions"`
	OnScanErrorOptions    []Option          `json:"onScanErrorOptions"`
	CountMediumOptions    []Option          `json:"countMediumOptions"`
	AppScanOn             bool              `json:"appScanOn"`
	IsDockerImage         bool              `json:"isDockerImage"`
	ShowsIgnores          bool              `json:"showsIgnores"`
	ShowsTeamSettingsLink bool              `json:"showsTeamSettingsLink"`
	Ignores               []IgnoreView      `json:"ignores"`
}

var u24LevelNames = map[string]string{"instance": "Coolify", "team": "team", "server": "server"}

// SettingsFor builds the ScanSettings view of a scope.
func SettingsFor(r *web.Request, scope *Scope) (SettingsView, error) {
	ctx := r.Context()
	canEdit, err := scope.CanEdit(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	key := scope.UUID
	if scope.Type == ScopeInstance {
		key = "instance"
	}
	view := SettingsView{
		ScopeType:          scope.Type,
		ScopeUUID:          scope.UUID,
		ScopeKey:           key,
		CanEdit:            canEdit,
		IgnoreOnly:         scope.IgnoreOnly(),
		AppScanOn:          true,
		AppScanEnabled:     true,
		GateModeOptions:    u24GateModeOptions(),
		OnScanErrorOptions: []Option{{Value: string(models.ImageScanOnErrorDeploy), Label: models.ImageScanOnErrorDeploy.Label()}, {Value: string(models.ImageScanOnErrorBlock), Label: models.ImageScanOnErrorBlock.Label()}},
		CountMediumOptions: []Option{{Value: "1", Label: "Yes"}, {Value: "0", Label: "No"}},
		Ignores:            []IgnoreView{},
	}

	if !scope.IgnoreOnly() {
		row, err := policyRowOf(ctx, scope)
		if err != nil {
			return SettingsView{}, err
		}
		if row != nil {
			if row.GateMode != nil {
				view.GateMode = string(*row.GateMode)
			}
			if row.OnScanError != nil {
				view.OnScanError = string(*row.OnScanError)
			}
			view.CountMedium = boolOption(row.CountMedium)
		}
	}
	if scope.Application != nil {
		settings := scope.Application.Settings
		view.AppScanEnabled = settings != nil && settings.IsImageScanEnabled
		view.AppScanOn = view.AppScanEnabled
		if settings != nil {
			view.BuildsByTeam = boolOption(settings.ImageBuildsByTeam)
		}
		view.IsDockerImage = scope.Application.BuildPack == models.BuildPackDockerImage
	}
	if scope.Team != nil {
		view.ScanNewServers = scope.Team.ScanImagesOnNewServers
	}
	if scope.Type != ScopeInstance && !scope.IgnoreOnly() {
		labels, err := inheritLabels(ctx, scope)
		if err != nil {
			return SettingsView{}, err
		}
		view.InheritLabels = labels
	}

	view.ShowsIgnores = scope.Type == ScopeTeam || scope.IsResource()
	if view.ShowsIgnores {
		link, err := showsTeamSettingsLink(r, scope)
		if err != nil {
			return SettingsView{}, err
		}
		view.ShowsTeamSettingsLink = link
		view.Ignores, err = ignoreViews(ctx, scope, canEdit, link)
		if err != nil {
			return SettingsView{}, err
		}
	}

	return view, nil
}

func u24GateModeOptions() []Option {
	options := []Option{}
	for _, mode := range []models.ImageScanGateMode{models.ImageScanGateOff, models.ImageScanGateOn, models.ImageScanGateStrict} {
		options = append(options, Option{Value: string(mode), Label: mode.Label(), Description: mode.Description()})
	}

	return options
}

func boolOption(value *bool) string {
	switch {
	case value == nil:
		return ""
	case *value:
		return "1"
	}

	return "0"
}

func optionBool(value string) *bool {
	switch value {
	case "1":
		yes := true
		return &yes
	case "0":
		no := false
		return &no
	}

	return nil
}

// policyRowOf is ImageScanPolicyResolver::forScope for an existing row, nil when
// the level stores no rules yet.
func policyRowOf(ctx context.Context, scope *Scope) (*models.ImageScanPolicy, error) {
	query := model.Query[models.ImageScanPolicy]()
	if scope.Type == ScopeInstance {
		query = query.WhereNull("scope_type").OrderBy("id")
	} else {
		query = query.WhereEq("scope_type", scope.MorphType()).WhereEq("scope_id", scope.ScopeKey())
	}
	row, err := query.First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the image scan rules of %s: %w", scope.Type, err)
	}

	return &row, nil
}

// inheritLabels is ScanSettings::inheritLabels: the label of the "use the level
// above" option of each rule.
func inheritLabels(ctx context.Context, scope *Scope) (map[string]string, error) {
	type level struct {
		name string
		row  *models.ImageScanPolicy
	}
	instance, err := policyRowOf(ctx, &Scope{Type: ScopeInstance})
	if err != nil {
		return nil, err
	}
	levels := []level{{"instance", instance}}
	if scope.Type != ScopeTeam {
		team, err := policyRowOf(ctx, &Scope{Type: ScopeTeam, Team: &models.Team{ID: scope.TeamID}})
		if err != nil {
			return nil, err
		}
		levels = append(levels, level{"team", team})
	}
	if scope.Application != nil {
		server, err := imagescan.E21cMainServerOf(ctx, scope.Application)
		if err != nil {
			return nil, err
		}
		if server != nil {
			row, err := policyRowOf(ctx, &Scope{Type: ScopeServer, Server: server})
			if err != nil {
				return nil, err
			}
			levels = append(levels, level{"server", row})
		}
	}

	gate, gateSource := models.ImageScanGateOff, "instance"
	onError, errorSource := models.ImageScanOnErrorDeploy, "instance"
	countMedium, mediumSource := false, "instance"
	for _, l := range levels {
		if l.row == nil {
			continue
		}
		if l.row.GateMode != nil {
			gate, gateSource = *l.row.GateMode, l.name
		}
		if l.row.OnScanError != nil {
			onError, errorSource = *l.row.OnScanError, l.name
		}
		if l.row.CountMedium != nil {
			countMedium, mediumSource = *l.row.CountMedium, l.name
		}
	}
	text := "No"
	if countMedium {
		text = "Yes"
	}
	label := func(source, value string) string {
		return "Use " + u24LevelNames[source] + " default (" + value + ")"
	}

	return map[string]string{
		"gate_mode":     label(gateSource, gate.Label()),
		"on_scan_error": label(errorSource, onError.Label()),
		"count_medium":  label(mediumSource, text),
	}, nil
}

// showsTeamSettingsLink: the team settings page opens the session team, so the
// link is shown only when that is the team of the resource and the user can
// open team-wide pages.
func showsTeamSettingsLink(r *web.Request, scope *Scope) (bool, error) {
	if !scope.IsResource() {
		return false, nil
	}
	sessionTeam, ok := sessionTeamID(r)
	if !ok || sessionTeam != scope.TeamID {
		return false, nil
	}

	return policies.NewResolver(r.Context()).CoversWholeTeam(r.Context(), scope.User, scope.TeamID)
}

// resourceOwners are the owners whose ignores a resource page lists: the
// applications and databases of a service, with the service, else the resource.
func resourceOwners(ctx context.Context, scope *Scope) ([]imagescan.E21dOwner, error) {
	owners, err := imagescan.E21cOwnersOf(ctx, scope.Model())
	if err != nil {
		return nil, err
	}
	if scope.Type == ScopeService {
		service, err := scope.OwnerOf(ctx)
		if err != nil {
			return nil, err
		}
		owners = append(owners, service)
	}

	return owners, nil
}

func ownerKey(owner imagescan.E21dOwner) int64 {
	switch id := owner.ID.(type) {
	case int64:
		return id
	case int:
		return int64(id)
	case int32:
		return int64(id)
	case string:
		parsed, _ := strconv.ParseInt(id, 10, 64)

		return parsed
	}

	return 0
}

// ignoreQuery is the query of the ignores a scope lists: the team-wide ones of
// a team, and for a resource its own plus the team-wide ones.
func ignoreRows(ctx context.Context, scope *Scope, owners []imagescan.E21dOwner) ([]models.ImageScanIgnore, error) {
	query := model.Query[models.ImageScanIgnore]().WhereEq("team_id", scope.TeamID)
	if scope.Type == ScopeTeam {
		query = query.WhereNull("resource_id")
	} else {
		query = query.WhereGroup(func(q *model.Builder[models.ImageScanIgnore]) *model.Builder[models.ImageScanIgnore] {
			q = q.WhereNull("resource_id")
			for _, owner := range owners {
				owner := owner
				q = q.OrWhereGroup(func(q *model.Builder[models.ImageScanIgnore]) *model.Builder[models.ImageScanIgnore] {
					return q.WhereEq("resource_type", owner.MorphType).WhereEq("resource_id", ownerKey(owner))
				})
			}

			return q
		}).OrderByRaw("resource_id is null")
	}
	rows, err := query.OrderByDesc("created_at").OrderByDesc("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the image scan ignores of %s: %w", scope.Type, err)
	}

	return rows, nil
}

func ignoreViews(ctx context.Context, scope *Scope, canEdit, teamLink bool) ([]IgnoreView, error) {
	var owners []imagescan.E21dOwner
	if scope.IsResource() {
		var err error
		if owners, err = resourceOwners(ctx, scope); err != nil {
			return nil, err
		}
	}
	rows, err := ignoreRows(ctx, scope, owners)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	if scope.Type == ScopeService {
		for _, owner := range owners {
			if owner.Kind != "service" {
				names[owner.MorphType+":"+strconv.FormatInt(ownerKey(owner), 10)] = owner.DisplayName()
			}
		}
	}

	views := make([]IgnoreView, 0, len(rows))
	for _, row := range rows {
		teamWide := row.ResourceID == nil
		setFor := "All team resources"
		if !teamWide {
			setFor = "This resource"
			if name, ok := names[strings.TrimSpace(*row.ResourceType)+":"+strconv.FormatInt(*row.ResourceID, 10)]; ok {
				setFor = name
			}
		}
		view := IgnoreView{
			UUID: row.UUID, VulnerabilityID: row.VulnerabilityID, Package: row.Package, Reason: row.Reason,
			SetFor: setFor, TeamWide: teamWide,
		}
		if row.ExpiresAt != nil {
			view.ExpiresAt = row.ExpiresAt.UTC().Format("2006-01-02")
		}
		switch {
		case scope.IsResource() && teamWide:
			if teamLink {
				view.Action = "team-link"
			}
		case canEdit:
			view.Action = "remove"
		}
		views = append(views, view)
	}

	return views, nil
}
