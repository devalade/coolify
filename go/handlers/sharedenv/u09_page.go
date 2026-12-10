package sharedenv

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/envvars"
	"app/models"
)

// u09Screen is the frame of the page: the breadcrumb, the resource heading, and
// the section links.
type u09Screen struct {
	Type         string          `json:"type"`
	Project      u09Project      `json:"project"`
	Environment  u09Environment  `json:"environment"`
	Resource     u09ResourceView `json:"resource"`
	BaseHref     string          `json:"baseHref"`
	PageHref     string          `json:"pageHref"`
	Links        []u09Link       `json:"links"`
	CanView      bool            `json:"canView"`
	CanUpdate    bool            `json:"canUpdate"`
	CanManage    bool            `json:"canManage"`
	CanSensitive bool            `json:"canSensitive"`
}

type u09ResourceView struct {
	UUID       string `json:"uuid"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	StatusType string `json:"statusType"`
	KindLabel  string `json:"kindLabel"`
}

type u09Link struct {
	Label  string `json:"label"`
	Href   string `json:"href"`
	Active bool   `json:"active"`
}

// u09Form is the settings form of the page and the developer view text.
type u09Form struct {
	View             string `json:"view"`
	Variables        string `json:"variables"`
	VariablesPreview string `json:"variablesPreview"`
	SortEnabled      bool   `json:"sortEnabled"`
	BuildSecrets     bool   `json:"buildSecrets"`
	IncludeDefaults  bool   `json:"includeDefaults"`
	RedactAllInLogs  bool   `json:"redactAllInLogs"`
	HasLogSetting    bool   `json:"hasLogSetting"`
	ShowsSorting     bool   `json:"showsSorting"`
	IsApplication    bool   `json:"isApplication"`
	SupportsPreview  bool   `json:"supportsPreview"`
	ShowsHardcoded   bool   `json:"showsHardcoded"`
}

// u09VariableRow is one row of the table: a stored variable or a hardcoded
// Compose assignment.
type u09VariableRow struct {
	ID              string   `json:"id"`
	Kind            string   `json:"kind"`
	Scope           string   `json:"scope"`
	Key             string   `json:"key"`
	Comment         string   `json:"comment"`
	Value           string   `json:"value"`
	RealValue       string   `json:"realValue"`
	Service         string   `json:"service"`
	ComposeType     string   `json:"composeType"`
	References      []string `json:"references"`
	IsMultiline     bool     `json:"isMultiline"`
	IsLiteral       bool     `json:"isLiteral"`
	IsBuildtime     bool     `json:"isBuildtime"`
	IsRuntime       bool     `json:"isRuntime"`
	IsRequired      bool     `json:"isRequired"`
	ReallyRequired  bool     `json:"reallyRequired"`
	IsShownOnce     bool     `json:"isShownOnce"`
	IsShared        bool     `json:"isShared"`
	IsMagic         bool     `json:"isMagic"`
	IsValueHidden   bool     `json:"isValueHidden"`
	UsedByCompose   bool     `json:"usedByCompose"`
	ComposeServices []string `json:"composeServices"`
	ComposeDefault  string   `json:"composeDefault"`
	ComposeRequired bool     `json:"composeRequired"`
	CanEditKey      bool     `json:"canEditKey"`
	CanDelete       bool     `json:"canDelete"`
	LegacyEscaping  bool     `json:"legacyEscaping"`
}

// u09Filter is the toolbar state of the table.
type u09Filter struct {
	Search   string   `json:"search"`
	Scope    string   `json:"scope"`
	Filter   string   `json:"filter"`
	Sort     string   `json:"sort"`
	Services []string `json:"services"`
	Service  string   `json:"service"`
}

// u09Pagination is the page state of the table.
type u09Pagination struct {
	Page     int `json:"page"`
	LastPage int `json:"lastPage"`
	PerPage  int `json:"perPage"`
	Total    int `json:"total"`
	From     int `json:"from"`
	To       int `json:"to"`
}

// u09SecretManagerToken is one token the page offers as a source.
type u09SecretManagerToken struct {
	UUID         string `json:"uuid"`
	Name         string `json:"name"`
	Provider     string `json:"provider"`
	ProviderName string `json:"providerName"`
}

// u09SecretManagerLink is the linked source of the resource.
type u09SecretManagerLink struct {
	Provider     string            `json:"provider"`
	ProviderName string            `json:"providerName"`
	TokenName    string            `json:"tokenName"`
	Summary      string            `json:"summary"`
	Settings     map[string]string `json:"settings"`
	TokenUUID    string            `json:"tokenUuid"`
}

// u09SecretManager is the secret manager card of the page.
type u09SecretManager struct {
	Link             *u09SecretManagerLink   `json:"link"`
	Tokens           []u09SecretManagerToken `json:"tokens"`
	Keys             []string                `json:"keys"`
	KeysLoaded       bool                    `json:"keysLoaded"`
	InvalidKeys      []string                `json:"invalidKeys"`
	CanViewTokens    bool                    `json:"canViewTokens"`
	CanUpdate        bool                    `json:"canUpdate"`
	DopplerTokenType string                  `json:"dopplerTokenType"`
}

// u09Props are the props of the page.
type u09Props struct {
	Screen        u09Screen         `json:"screen"`
	Form          u09Form           `json:"form"`
	Variables     []u09VariableRow  `json:"variables"`
	Hardcoded     []u09VariableRow  `json:"hardcoded"`
	Filter        u09Filter         `json:"filter"`
	Pagination    u09Pagination     `json:"pagination"`
	SecretManager u09SecretManager  `json:"secretManager"`
	Errors        map[string]string `json:"errors,omitempty"`
}

// u09Query is the query state of the page.
type u09Query struct {
	View    string
	Search  string
	Scope   string
	Filter  string
	Sort    string
	Service string
	Page    int
	PerPage int
	Keys    bool
}

func u09ReadQuery(r *web.Request) u09Query {
	query := u09Query{
		View:    r.URL.Query().Get("view"),
		Search:  strings.TrimSpace(r.URL.Query().Get("search")),
		Scope:   r.URL.Query().Get("scope"),
		Filter:  r.URL.Query().Get("filter"),
		Sort:    r.URL.Query().Get("sort"),
		Service: r.URL.Query().Get("service"),
	}
	if query.View != "dev" {
		query.View = "normal"
	}
	if query.Scope != "production" && query.Scope != "preview" {
		query.Scope = "all"
	}
	switch query.Filter {
	case "managed", "user", "buildtime", "runtime", "multiline", "literal":
	default:
		query.Filter = "all"
	}
	switch query.Sort {
	case "name_asc", "name_desc":
	default:
		query.Sort = "default"
	}
	query.Page = u09IntQuery(r, "page", 1)
	if query.Page < 1 {
		query.Page = 1
	}
	query.PerPage = u09IntQuery(r, "per_page", 10)
	if query.PerPage < 1 {
		query.PerPage = 10
	}
	if query.PerPage > 100 {
		query.PerPage = 100
	}
	query.Keys = r.URL.Query().Get("keys") == "1"

	return query
}

func u09IntQuery(r *web.Request, name string, fallback int) int {
	value, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return fallback
	}

	return value
}

// U09EnvironmentVariables answers GET of the environment variable page.
func U09EnvironmentVariables(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), page.Resource.canView); err != nil {
		return web.Fail(err)
	}

	return u09Render(r, page, u09ReadQuery(r), nil)
}

// u09Render builds the page props and renders the Inertia page.
func u09Render(r *web.Request, page *u09Page, query u09Query, keys []string) *web.Response {
	canSensitive, err := auth.Allows(r.Context(), page.User, page.Resource.canSensitive)
	if err != nil {
		return web.Fail(err)
	}
	canUpdate, err := auth.Allows(r.Context(), page.User, page.Resource.canUpdate)
	if err != nil {
		return web.Fail(err)
	}
	canManage, err := auth.Allows(r.Context(), page.User, page.Resource.canManageEnv)
	if err != nil {
		return web.Fail(err)
	}

	base := u09BaseHref(page)
	pageHref := fmt.Sprintf("%s/environment-variables", base)

	props := u09Props{
		Screen: u09Screen{
			Type:        page.Resource.Type,
			Project:     u09Project{UUID: page.Project.UUID, Name: page.Project.Name},
			Environment: u09Environment{UUID: page.Environment.UUID, Name: page.Environment.Name},
			Resource: u09ResourceView{
				UUID:       page.Resource.UUID,
				Name:       page.Resource.Name,
				Status:     page.Resource.Status,
				StatusType: page.Resource.StatusType,
				KindLabel:  page.Resource.KindLabel,
			},
			BaseHref:     base,
			PageHref:     pageHref,
			Links:        u09Links(page, pageHref),
			CanView:      true,
			CanUpdate:    canUpdate,
			CanManage:    canManage,
			CanSensitive: canSensitive,
		},
		Form: u09Form{
			View:            query.View,
			SortEnabled:     page.Resource.SortEnabled,
			BuildSecrets:    page.Resource.BuildSecrets,
			IncludeDefaults: page.Resource.IncludeDefaults,
			RedactAllInLogs: page.Resource.RedactAllInLogs,
			HasLogSetting:   page.Resource.HasLogSetting,
			ShowsSorting:    page.Resource.Type == "application" && page.Resource.BuildPack != "dockercompose",
			IsApplication:   page.Resource.Type == "application",
			SupportsPreview: page.Resource.SupportsPreview,
			ShowsHardcoded:  page.Resource.SupportsHardcoded,
		},
		Filter: u09Filter{Search: query.Search, Scope: query.Scope, Filter: query.Filter, Sort: query.Sort, Service: query.Service},
	}

	variables, hardcoded, services, err := u09Rows(r, page.Resource, query, canSensitive)
	if err != nil {
		return web.Fail(err)
	}
	props.Filter.Services = services

	total := len(variables) + len(hardcoded)
	lastPage := 1
	if total > 0 {
		lastPage = (total + query.PerPage - 1) / query.PerPage
	}
	current := query.Page
	if current > lastPage {
		current = lastPage
	}
	from := 0
	to := 0
	if total > 0 {
		from = (current-1)*query.PerPage + 1
		to = current * query.PerPage
		if to > total {
			to = total
		}
	}
	props.Pagination = u09Pagination{Page: current, LastPage: lastPage, PerPage: query.PerPage, Total: total, From: from, To: to}
	props.Variables, props.Hardcoded = u09Paginate(variables, hardcoded, current, query.PerPage)

	if query.View == "dev" {
		props.Form.Variables, props.Form.VariablesPreview = u09DevView(r, page.Resource, canSensitive)
	}

	secretManager, err := u09SecretManagerProps(r, page, canUpdate, canManage, keys)
	if err != nil {
		return web.Fail(err)
	}
	props.SecretManager = secretManager

	return inertia.Render("Project/Shared/EnvironmentVariables", inertia.Props{
		"screen":        props.Screen,
		"form":          props.Form,
		"variables":     props.Variables,
		"hardcoded":     props.Hardcoded,
		"filter":        props.Filter,
		"pagination":    props.Pagination,
		"secretManager": props.SecretManager,
	})
}

func u09BaseHref(page *u09Page) string {
	return fmt.Sprintf("/project/%s/environment/%s/%s/%s",
		page.Project.UUID, page.Environment.UUID, u09Kind(page.Resource.Type), page.Resource.UUID)
}

func u09Kind(resourceType string) string {
	switch {
	case resourceType == "application":
		return "application"
	case resourceType == "service":
		return "service"
	}

	return "database"
}

// u09Links is the settings sidebar of the resource, in the order of
// ApplicationShell, ServiceShell and DatabaseNav, so the page keeps the frame
// of the resource it belongs to.
func u09Links(page *u09Page, pageHref string) []u09Link {
	base := u09BaseHref(page)
	env := u09Link{Label: "Environment Variables", Href: pageHref, Active: true}

	switch page.Resource.Type {
	case "application":
		links := []u09Link{{Label: "General", Href: base}, {Label: "Advanced", Href: base + "/advanced"}}
		if page.Resource.BuildPack != "dockerimage" {
			links = append(links, u09Link{Label: "Source", Href: base + "/source"})
		}

		links = append(links,
			env,
			u09Link{Label: "Persistent Storage", Href: base + "/persistent-storage"},
			u09Link{Label: "Servers", Href: base + "/servers"},
			u09Link{Label: "Scheduled Tasks", Href: base + "/scheduled-tasks"},
			u09Link{Label: "Webhooks", Href: base + "/webhooks"},
		)
		if page.Resource.BuildPack != "dockercompose" {
			links = append(links,
				u09Link{Label: "Healthcheck", Href: base + "/healthcheck"},
				u09Link{Label: "Resource Limits", Href: base + "/resource-limits"},
			)
		}

		return append(links,
			u09Link{Label: "Resource Operations", Href: base + "/resource-operations"},
			u09Link{Label: "Maintenance", Href: base + "/maintenance"},
			u09Link{Label: "Deployment Logs", Href: base + "/deployment"},
			u09Link{Label: "Preview Deployments", Href: base + "/preview-deployments"},
			u09Link{Label: "Rollback", Href: base + "/rollback"},
			u09Link{Label: "Logs", Href: base + "/logs"},
			u09Link{Label: "Terminal", Href: base + "/terminal"},
			u09Link{Label: "Metrics", Href: base + "/metrics"},
			u09Link{Label: "Traffic", Href: base + "/analytics"},
			u09Link{Label: "Tags", Href: base + "/tags"},
			u09Link{Label: "Danger Zone", Href: base + "/danger"},
		)
	case "service":
		return []u09Link{
			{Label: "General", Href: base},
			{Label: "Domains", Href: base + "/domains"},
			{Label: "Docker Compose", Href: base + "/compose"},
			{Label: "Persistent Storage", Href: base + "/storages"},
			{Label: "Backups", Href: base + "/backups"},
			env,
			{Label: "Scheduled Tasks", Href: base + "/scheduled-tasks"},
			{Label: "Webhooks", Href: base + "/webhooks"},
			{Label: "Resource Operations", Href: base + "/resource-operations"},
			{Label: "Maintenance", Href: base + "/maintenance"},
			{Label: "Logs", Href: base + "/logs"},
			{Label: "Terminal", Href: base + "/terminal"},
			{Label: "Traffic", Href: base + "/analytics"},
			{Label: "Tags", Href: base + "/tags"},
			{Label: "Danger Zone", Href: base + "/danger"},
		}
	default:
		links := []u09Link{{Label: "General", Href: base}}
		switch page.Resource.Morph {
		case models.StandaloneRedisMorphName, models.StandaloneKeydbMorphName, models.StandaloneDragonflyMorphName:
		default:
			links = append(links, u09Link{Label: "Backups", Href: base + "/backups"})
		}

		return append(links,
			u09Link{Label: "Persistent Storage", Href: base + "/persistent-storage"},
			env,
			u09Link{Label: "Logs", Href: base + "/logs"},
			u09Link{Label: "Terminal", Href: base + "/terminal"},
			u09Link{Label: "Metrics", Href: base + "/metrics"},
			u09Link{Label: "Servers", Href: base + "/servers"},
			u09Link{Label: "Webhooks", Href: base + "/webhooks"},
			u09Link{Label: "Resource Limits", Href: base + "/resource-limits"},
			u09Link{Label: "Resource Operations", Href: base + "/resource-operations"},
			u09Link{Label: "Tags", Href: base + "/tags"},
			u09Link{Label: "Danger Zone", Href: base + "/danger"},
		)
	}
}

// u09Rows reads the stored variables and the hardcoded Compose assignments of
// the resource.
func u09Rows(r *web.Request, resource *u09Resource, query u09Query, canSensitive bool) ([]u09VariableRow, []u09VariableRow, []string, error) {
	rows, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", resource.Morph).
		WhereEq("resourceable_id", resource.ID).
		OrderBy("order").
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load the environment variables of %s %d: %w", resource.Type, resource.ID, err)
	}

	services := u09ServiceNames(resource.DockerComposeRaw)
	canUpdate, err := auth.Allows(r.Context(), models.CurrentUser(r.Context()), resource.canUpdate)
	if err != nil {
		return nil, nil, nil, err
	}

	managed := []u09VariableRow{}
	for index := range rows {
		variable := &rows[index]
		if variable.IsPreview && !resource.SupportsPreview {
			continue
		}
		if query.Scope == "production" && variable.IsPreview {
			continue
		}
		if query.Scope == "preview" && !variable.IsPreview {
			continue
		}
		row := u09ManagedRow(resource, variable, query, canSensitive, canUpdate)
		if row == nil {
			continue
		}
		managed = append(managed, *row)
	}

	hardcoded := []u09VariableRow{}
	showsHardcoded := resource.SupportsHardcoded && query.Filter != "user" && !u09FiltersValueColumns(query.Filter)
	if showsHardcoded && (query.Scope == "all" || query.Scope == "production") {
		hardcoded = append(hardcoded, u09HardcodedRows(resource, false, query, canSensitive)...)
	}
	if showsHardcoded && resource.SupportsPreview && (query.Scope == "all" || query.Scope == "preview") {
		hardcoded = append(hardcoded, u09HardcodedRows(resource, true, query, canSensitive)...)
	}

	u09SortManaged(managed, resource.SortEnabled, query.Sort)

	return managed, hardcoded, services, nil
}

func u09SortManaged(rows []u09VariableRow, envSorting bool, tableSort string) {
	sort.SliceStable(rows, func(i, j int) bool {
		left, right := rows[i], rows[j]
		if left.ReallyRequired != right.ReallyRequired {
			return left.ReallyRequired
		}
		if left.IsMagic != right.IsMagic {
			return left.IsMagic
		}
		switch tableSort {
		case "name_asc":
			return strings.ToLower(left.Key) < strings.ToLower(right.Key)
		case "name_desc":
			return strings.ToLower(left.Key) > strings.ToLower(right.Key)
		}
		if envSorting {
			return strings.ToLower(left.Key) < strings.ToLower(right.Key)
		}

		return false
	})
}

func u09FiltersValueColumns(filter string) bool {
	switch filter {
	case "buildtime", "runtime", "multiline", "literal":
		return true
	}

	return false
}

func u09ManagedRow(resource *u09Resource, variable *models.EnvironmentVariable, query u09Query, canSensitive, canUpdate bool) *u09VariableRow {
	magic := u09IsMagicKey(variable.Key)
	if query.Search != "" && !strings.Contains(strings.ToLower(variable.Key), strings.ToLower(query.Search)) {
		return nil
	}
	switch query.Filter {
	case "managed":
		if !magic {
			return nil
		}
	case "user":
		if magic {
			return nil
		}
	case "buildtime":
		if !variable.IsBuildtime {
			return nil
		}
	case "runtime":
		if !variable.IsRuntime {
			return nil
		}
	case "multiline":
		if !variable.IsMultiline {
			return nil
		}
	case "literal":
		if !variable.IsLiteral {
			return nil
		}
	}
	if query.Service != "" {
		return nil
	}

	value := variable.PlainValue()
	realValue := ""
	hidden := !canSensitive || variable.IsShownOnce
	if variable.IsShared && canSensitive {
		realValue = ""
	}
	if hidden {
		value = ""
		realValue = ""
	}

	composeInfo := envvars.VariableInfo(resource.DockerComposeRaw, variable.Key)
	row := &u09VariableRow{
		ID:             fmt.Sprintf("environment-%d", variable.ID),
		Kind:           "managed",
		Scope:          u09Scope(variable.IsPreview),
		Key:            variable.Key,
		Comment:        u09String(variable.Comment),
		Value:          value,
		RealValue:      realValue,
		IsMultiline:    variable.IsMultiline,
		IsLiteral:      variable.IsLiteral,
		IsBuildtime:    variable.IsBuildtime,
		IsRuntime:      variable.IsRuntime,
		IsRequired:     variable.IsRequired,
		ReallyRequired: variable.IsRequired && !variable.IsShownOnce && canSensitive && value == "",
		IsShownOnce:    variable.IsShownOnce,
		IsShared:       variable.IsShared,
		IsMagic:        magic,
		IsValueHidden:  !canSensitive,
		CanEditKey:     canUpdate && !magic && composeInfo == nil,
		CanDelete:      canUpdate && !magic,
		LegacyEscaping: variable.UsesLegacyEscaping,
	}
	if composeInfo != nil {
		row.UsedByCompose = true
		row.ComposeServices = composeInfo.Services
		row.ComposeRequired = composeInfo.Required
		if canUpdate && composeInfo.Default != nil {
			row.ComposeDefault = *composeInfo.Default
		}
	}

	return row
}

// u09HardcodedRows lists the environment assignments of the Docker Compose
// file that Coolify did not create, in YAML order.
func u09HardcodedRows(resource *u09Resource, preview bool, query u09Query, canSensitive bool) []u09VariableRow {
	assignments := envvars.HardcodedVariables(resource.DockerComposeRaw)
	rows := []u09VariableRow{}
	for index, assignment := range assignments {
		if u09SelfReference(assignment) {
			continue
		}
		if u09IsMagicKey(assignment.Key) {
			continue
		}
		if query.Search != "" && !strings.Contains(strings.ToLower(assignment.Key), strings.ToLower(query.Search)) {
			continue
		}
		if query.Service != "" && assignment.Service != query.Service {
			continue
		}

		value := ""
		if text, ok := assignment.Value.(string); ok {
			value = text
		}
		references := envvars.References(value)
		hidden := !canSensitive
		row := u09VariableRow{
			ID:            fmt.Sprintf("hardcoded-%s-%s-%s-%d", u09Scope(preview), assignment.Key, assignment.Service, index),
			Kind:          "hardcoded",
			Scope:         u09Scope(preview),
			Key:           assignment.Key,
			Service:       assignment.Service,
			Value:         u09HideValue(value, hidden),
			IsValueHidden: hidden,
			ComposeType:   u09ComposeType(references),
			References:    references,
		}
		if assignment.Comment != nil {
			row.Comment = *assignment.Comment
		}
		rows = append(rows, row)
	}

	return rows
}

func u09HideValue(value string, hidden bool) string {
	if hidden {
		return ""
	}

	return value
}

func u09ComposeType(references []string) string {
	if len(references) == 0 {
		return "literal"
	}

	return "derived"
}

func u09SelfReference(assignment envvars.Assignment) bool {
	if assignment.Passthrough {
		return true
	}
	value, ok := assignment.Value.(string)
	if !ok {
		return false
	}
	trimmed := strings.TrimSpace(value)

	return trimmed == "$"+assignment.Key || trimmed == "${"+assignment.Key+"}"
}

func u09ServiceNames(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	seen := map[string]bool{}
	names := []string{}
	for _, assignment := range envvars.HardcodedVariables(raw) {
		if assignment.Service == "" || seen[assignment.Service] {
			continue
		}
		seen[assignment.Service] = true
		names = append(names, assignment.Service)
	}
	sort.Strings(names)

	return names
}

func u09Scope(preview bool) string {
	if preview {
		return "preview"
	}

	return "production"
}

func u09IsMagicKey(key string) bool {
	return strings.HasPrefix(key, "SERVICE_FQDN") || strings.HasPrefix(key, "SERVICE_URL") || strings.HasPrefix(key, "SERVICE_NAME")
}

func u09Paginate(managed, hardcoded []u09VariableRow, page, perPage int) ([]u09VariableRow, []u09VariableRow) {
	all := make([]u09VariableRow, 0, len(managed)+len(hardcoded))
	// Production managed, production hardcoded, preview managed, preview
	// hardcoded: the page keeps that segment order.
	for _, scope := range []string{"production", "preview"} {
		for _, row := range managed {
			if row.Scope == scope {
				all = append(all, row)
			}
		}
		for _, row := range hardcoded {
			if row.Scope == scope {
				all = append(all, row)
			}
		}
	}
	start := (page - 1) * perPage
	if start > len(all) {
		start = len(all)
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}

	visibleManaged := []u09VariableRow{}
	visibleHardcoded := []u09VariableRow{}
	for _, row := range all[start:end] {
		if row.Kind == "hardcoded" {
			visibleHardcoded = append(visibleHardcoded, row)

			continue
		}
		visibleManaged = append(visibleManaged, row)
	}

	return visibleManaged, visibleHardcoded
}

// u09DevView formats the production and preview variables as the developer
// view shows them.
func u09DevView(r *web.Request, resource *u09Resource, canSensitive bool) (string, string) {
	format := func(preview bool) string {
		rows, err := model.Query[models.EnvironmentVariable]().
			WhereEq("resourceable_type", resource.Morph).
			WhereEq("resourceable_id", resource.ID).
			WhereEq("is_preview", preview).
			OrderBy("order").
			OrderBy("id").
			Get(r)
		if err != nil {
			return ""
		}
		lines := []string{}
		for index := range rows {
			variable := &rows[index]
			if u09IsMagicKey(variable.Key) {
				continue
			}
			lines = append(lines, u09DevViewLine(variable, canSensitive))
		}

		return strings.Join(lines, "\n")
	}

	return format(false), format(true)
}

func u09DevViewLine(variable *models.EnvironmentVariable, canSensitive bool) string {
	if !canSensitive {
		return variable.Key + "=(Hidden, only admins can view)"
	}
	if variable.IsShownOnce {
		return variable.Key + "=(Locked Secret, delete and add again to change)"
	}
	if variable.IsMultiline {
		return variable.Key + "=(Multiline environment variable, edit in normal view)"
	}
	value, ok := envvars.FormatValue(variable.PlainValue())
	if !ok {
		return variable.Key + "=(Value cannot be shown in this view, edit in normal view)"
	}

	settings := []string{}
	if variable.IsLiteral {
		settings = append(settings, "literal")
	}
	if !variable.IsBuildtime {
		settings = append(settings, "buildtime=false")
	}
	if !variable.IsRuntime {
		settings = append(settings, "runtime=false")
	}
	line := variable.Key + "=" + value
	if len(settings) == 0 {
		return line
	}

	return "# coolify: " + strings.Join(settings, " ") + "\n" + line
}
