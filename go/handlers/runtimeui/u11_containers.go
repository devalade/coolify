package runtimeui

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"app/internal/docker"
	"app/internal/serverops"
	"app/models"
)

// U11Container is one container of the subject on one server, as
// `docker ps --format '{{json .}}'` reports it.
type U11Container struct {
	Server     string `json:"server"`
	ServerName string `json:"serverName"`
	Name       string `json:"name"`
	State      string `json:"state"`
	Service    string `json:"service"`
	Deployment string `json:"deployment"`

	labels map[string]string
	index  int
}

// containersOn lists the containers of the subject on one server: the
// getCurrentApplicationContainerStatus, getCurrentServiceContainerStatus and
// getCurrentDatabaseContainerStatus helpers.
func (s *U11Subject) containersOn(ctx context.Context, server *models.Server, index int) ([]U11Container, error) {
	if server.IsSwarm() {
		return []U11Container{{
			Server: server.UUID, ServerName: server.Name, Name: s.UUID + "_" + s.UUID,
			State: "running", Deployment: "0", index: index, labels: map[string]string{},
		}}, nil
	}
	remote, err := U11RemoteFor(ctx, server)
	if err != nil {
		return nil, err
	}
	commands := docker.DockerPsByOwnerCommands(s.Kind, s.UUID, nil, "{{json .}}", true, nil)
	output, err := remote.Execute(ctx, commands, serverops.ExecOptions{})
	if err != nil {
		return nil, fmt.Errorf("list the containers of %s %s on server %s: %w", s.Kind, s.UUID, server.UUID, err)
	}

	seen := map[string]bool{}
	containers := []U11Container{}
	for _, row := range docker.ParseContainerJSONLines(output) {
		id := u11String(row["ID"])
		if seen[id] {
			continue
		}
		seen[id] = true
		labels := u11Labels(row["Labels"])
		name := u11String(row["Names"])
		containers = append(containers, U11Container{
			Server:     server.UUID,
			ServerName: server.Name,
			Name:       name,
			State:      strings.ToLower(strings.TrimSpace(u11String(row["State"]))),
			Service:    u11ServiceKey(name, labels),
			Deployment: u11Deployment(labels, s.Kind == U11KindApplication),
			labels:     labels,
			index:      index,
		})
	}
	sort.SliceStable(containers, func(left, right int) bool { return containers[left].Name < containers[right].Name })

	return containers, nil
}

// U11ServerContainers are the containers of every functional server, and the
// error of each server that could not be read.
type U11ServerContainers struct {
	Containers []U11Container
	Errors     map[string]string
}

// LoadContainers reads the containers of every functional server.
func (s *U11Subject) LoadContainers(ctx context.Context) U11ServerContainers {
	result := U11ServerContainers{Containers: []U11Container{}, Errors: map[string]string{}}
	for index, server := range s.functionalServers() {
		containers, err := s.containersOn(ctx, server, index)
		if err != nil {
			result.Errors[server.UUID] = u11cPublicError(ctx, server, err)

			continue
		}
		result.Containers = append(result.Containers, containers...)
	}

	return result
}

func u11String(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case nil:
		return ""
	default:
		return fmt.Sprint(typed)
	}
}

func u11Labels(value any) map[string]string {
	switch typed := value.(type) {
	case string:
		labels := docker.ParseLabels(typed)
		if labels == nil {
			return map[string]string{}
		}

		return labels
	case map[string]any:
		labels := map[string]string{}
		for key, item := range typed {
			labels[key] = u11String(item)
		}

		return labels
	}

	return map[string]string{}
}

// u11ServiceKey is RuntimeLogTargets::serviceKey().
func u11ServiceKey(name string, labels map[string]string) string {
	if compose := strings.TrimSpace(labels["com.docker.compose.service"]); compose != "" {
		return compose
	}
	if coolify := strings.TrimSpace(labels["coolify.name"]); coolify != "" {
		return coolify
	}
	base := name
	if cut := strings.LastIndex(name, "-"); cut >= 0 {
		base = name[:cut]
	}
	if headline := u11Headline(base); headline != "" {
		return headline
	}

	return name
}

// u11Headline is Str::headline(): words split on dashes, underscores, spaces
// and case changes, each with a capital first letter.
func u11Headline(value string) string {
	words := []string{}
	current := []rune{}
	flush := func() {
		if len(current) > 0 {
			words = append(words, string(current))
			current = current[:0]
		}
	}
	var previous rune
	for _, char := range value {
		switch {
		case char == '-' || char == '_' || char == ' ' || char == '.':
			flush()
		case unicode.IsUpper(char) && unicode.IsLower(previous):
			flush()
			current = append(current, char)
		default:
			current = append(current, char)
		}
		previous = char
	}
	flush()
	for index, word := range words {
		runes := []rune(word)
		runes[0] = unicode.ToUpper(runes[0])
		words[index] = string(runes)
	}

	return strings.Join(words, " ")
}

// u11Deployment is RuntimeLogTargets::deploymentId().
func u11Deployment(labels map[string]string, group bool) string {
	if !group {
		return "0"
	}

	return u11NormalizeDeployment(labels["coolify.pullRequestId"])
}

func u11NormalizeDeployment(value string) string {
	for _, char := range value {
		if char < '0' || char > '9' {
			return "0"
		}
	}
	number, err := strconv.Atoi(value)
	if value == "" || err != nil || number == 0 {
		return "0"
	}

	return strconv.Itoa(number)
}

// U11Option is one entry of the deployment or service picker.
type U11Option struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Dot         string `json:"dot"`
	State       string `json:"state,omitempty"`
	Description string `json:"description,omitempty"`
}

// U11Source is one container whose logs make up the stream.
type U11Source struct {
	Server    string `json:"server"`
	Container string `json:"container"`
	Label     string `json:"label"`
}

// U11Selection is RuntimeLogTargets::select().
type U11Selection struct {
	Deployments []U11Option `json:"deployments"`
	Services    []U11Option `json:"services"`
	Deployment  string      `json:"deployment"`
	Service     string      `json:"service"`
	Sources     []U11Source `json:"sources"`
	StreamKey   string      `json:"streamKey"`
}

func u11EmptySelection() U11Selection {
	return U11Selection{
		Deployments: []U11Option{}, Services: []U11Option{}, Deployment: "0",
		Sources: []U11Source{}, StreamKey: "",
	}
}

// U11SelectTargets groups the containers into the deployments, the services,
// and the sources of the chosen service.
func U11SelectTargets(all []U11Container, deployment, service string, group bool) U11Selection {
	containers := make([]U11Container, 0, len(all))
	for _, container := range all {
		if U11ValidContainerName(container.Name) {
			if container.State == "" {
				container.State = "running"
			}
			containers = append(containers, container)
		}
	}
	if len(containers) == 0 {
		return u11EmptySelection()
	}

	var ids []string
	chosen := "0"
	if group {
		ids = u11DeploymentIDs(containers)
		chosen = u11PickDeployment(ids, u11NormalizeDeployment(deployment))
	}
	visible := []U11Container{}
	for _, container := range containers {
		if container.Deployment == chosen {
			visible = append(visible, container)
		}
	}
	if len(visible) == 0 {
		return u11EmptySelection()
	}

	keys, groups := u11GroupByService(visible)
	key := u11PickServiceKey(keys, groups, service)
	sources := u11Sources(groups[key])

	selection := U11Selection{
		Deployments: []U11Option{},
		Services:    u11ServiceOptions(keys, groups),
		Deployment:  chosen,
		Sources:     sources,
	}
	if group {
		selection.Deployments = u11DeploymentOptions(ids, containers)
	}
	if len(keys) > 1 {
		selection.Service = key
	}
	identifiers := make([]string, 0, len(sources))
	for _, source := range sources {
		identifiers = append(identifiers, source.Server+":"+source.Container)
	}
	selection.StreamKey = strings.Join(identifiers, "|")

	return selection
}

func u11DeploymentIDs(containers []U11Container) []string {
	seen := map[string]bool{}
	ids := []string{}
	for _, container := range containers {
		if !seen[container.Deployment] {
			seen[container.Deployment] = true
			ids = append(ids, container.Deployment)
		}
	}
	sort.SliceStable(ids, func(left, right int) bool {
		if ids[left] == "0" {
			return ids[right] != "0"
		}
		if ids[right] == "0" {
			return false
		}
		leftNumber, _ := strconv.Atoi(ids[left])
		rightNumber, _ := strconv.Atoi(ids[right])

		return leftNumber > rightNumber
	})

	return ids
}

func u11PickDeployment(ids []string, preferred string) string {
	for _, id := range ids {
		if id == preferred {
			return preferred
		}
	}
	for _, id := range ids {
		if id == "0" {
			return "0"
		}
	}
	if len(ids) > 0 {
		return ids[0]
	}

	return "0"
}

func u11DeploymentOptions(ids []string, containers []U11Container) []U11Option {
	options := make([]U11Option, 0, len(ids))
	for _, id := range ids {
		states := []string{}
		for _, container := range containers {
			if container.Deployment == id {
				states = append(states, container.State)
			}
		}
		label := "PR #" + id
		if id == "0" {
			label = "Production"
		}
		options = append(options, u11StatusOption(id, label, states))
	}

	return options
}

func u11StatusOption(value, label string, states []string) U11Option {
	return U11Option{Value: value, Label: label, Dot: u11ServiceDot(states), State: u11ServiceStateLabel(states)}
}

func u11GroupByService(containers []U11Container) ([]string, map[string][]U11Container) {
	groups := map[string][]U11Container{}
	keys := []string{}
	for _, container := range containers {
		if _, ok := groups[container.Service]; !ok {
			keys = append(keys, container.Service)
		}
		groups[container.Service] = append(groups[container.Service], container)
	}
	sort.SliceStable(keys, func(left, right int) bool {
		return strings.ToLower(keys[left]) < strings.ToLower(keys[right])
	})

	return keys, groups
}

func u11PickServiceKey(keys []string, groups map[string][]U11Container, service string) string {
	if _, ok := groups[service]; service != "" && ok {
		return service
	}
	for _, key := range keys {
		for _, container := range groups[key] {
			if container.State == "running" {
				return key
			}
		}
	}

	return keys[0]
}

func u11ServiceOptions(keys []string, groups map[string][]U11Container) []U11Option {
	options := make([]U11Option, 0, len(keys))
	for _, key := range keys {
		states := make([]string, 0, len(groups[key]))
		for _, container := range groups[key] {
			states = append(states, container.State)
		}
		option := u11StatusOption(key, key, states)
		if len(groups[key]) > 1 {
			option.Description = fmt.Sprintf("%d containers", len(groups[key]))
		}
		options = append(options, option)
	}

	return options
}

func u11IsLive(state string) bool {
	switch state {
	case "running", "starting", "restarting", "degraded":
		return true
	}

	return false
}

func u11ServiceDot(states []string) string {
	allRunning := true
	anyLive := false
	for _, state := range states {
		if state != "running" {
			allRunning = false
		}
		if u11IsLive(state) {
			anyLive = true
		}
	}
	switch {
	case allRunning:
		return "success"
	case !anyLive:
		return "error"
	default:
		return "warning"
	}
}

// u11ServiceStateLabel names what is wrong with a group, and is empty for a
// running one.
func u11ServiceStateLabel(states []string) string {
	problems := []string{}
	anyLive := false
	for _, state := range states {
		state = strings.ToLower(state)
		if u11IsLive(state) {
			anyLive = true
		}
		if state != "running" {
			found := false
			for _, problem := range problems {
				found = found || problem == state
			}
			if !found {
				problems = append(problems, state)
			}
		}
	}
	if len(problems) == 0 {
		return ""
	}
	if len(problems) == 1 {
		switch problems[0] {
		case "starting":
			return "Starting"
		case "restarting":
			return "Restarting"
		case "degraded":
			return "Degraded"
		}
	}
	if !anyLive {
		return "Stopped"
	}

	return "Degraded"
}

func u11Sources(containers []U11Container) []U11Source {
	sorted := append([]U11Container(nil), containers...)
	sort.SliceStable(sorted, func(left, right int) bool {
		if sorted[left].index != sorted[right].index {
			return sorted[left].index < sorted[right].index
		}

		return sorted[left].Name < sorted[right].Name
	})
	counts := map[string]int{}
	for _, container := range sorted {
		counts[container.Server]++
	}
	multiple := len(counts) > 1

	sources := make([]U11Source, 0, len(sorted))
	for _, container := range sorted {
		sources = append(sources, U11Source{
			Server:    container.Server,
			Container: container.Name,
			Label:     u11SourceLabel(container, multiple, counts[container.Server], len(sorted)),
		})
	}

	return u11UniqueLabels(sources)
}

func u11SourceLabel(container U11Container, multiple bool, onServer, total int) string {
	if total < 2 {
		return container.Name
	}
	parts := []string{}
	if multiple {
		name := strings.TrimSpace(container.ServerName)
		if name == "" {
			name = container.Server
		}
		parts = append(parts, name)
	}
	if onServer > 1 || !multiple {
		parts = append(parts, container.Name)
	}

	return strings.Join(parts, " ")
}

func u11UniqueLabels(sources []U11Source) []U11Source {
	counts := map[string]int{}
	for _, source := range sources {
		counts[source.Label]++
	}
	for index, source := range sources {
		if counts[source.Label] >= 2 && !strings.Contains(source.Label, source.Container) {
			sources[index].Label = strings.TrimSpace(source.Label + " " + source.Container)
		}
	}
	counts = map[string]int{}
	for _, source := range sources {
		counts[source.Label]++
	}
	for index, source := range sources {
		if counts[source.Label] >= 2 {
			short := source.Server
			if len(short) > 8 {
				short = short[:8]
			}
			sources[index].Label = source.Label + " " + short
		}
	}

	return sources
}
