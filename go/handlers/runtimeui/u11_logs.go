package runtimeui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/web"

	"app/internal/docker"
	"app/internal/serverops"
	"app/models"
)

// The limits of GetLogs.
const (
	U11MaxLogLines          = 50000
	u11MaxDisplayBytes      = 5 * 1024 * 1024
	u11MaxDownloadBytes     = 50 * 1024 * 1024
	u11LogsLocalTimeout     = 45 * time.Second
	u11DefaultLogLines      = 100
	u11TruncatedLabelView   = "5MB"
	u11TruncatedLabelExport = "50MB"
)

var (
	u11DockerTimestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?Z$`)
	u11TimestampPrefix = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z (?s:(.*))$`)
	u11ANSIPattern     = regexp.MustCompile("\x1b(?:[@-Z\\\\-_]|\\[[0-?]*[ -/]*[@-~])")
)

// U11LogsState is the answer of the container list of the logs page.
type U11LogsState struct {
	Loaded         bool              `json:"loaded"`
	CanReadLogs    bool              `json:"canReadLogs"`
	CanUpdate      bool              `json:"canUpdate"`
	HasServers     bool              `json:"hasServers"`
	ShowTimestamps bool              `json:"showTimestamps"`
	ServerErrors   map[string]string `json:"serverErrors"`
	Selection      U11Selection      `json:"selection"`
}

// U11LogsContainers answers GET /logs/containers: Logs::loadAllContainers().
func U11LogsContainers(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		subject, failure := load(r)
		if failure != nil {
			return failure
		}
		state := U11LogsState{
			Loaded:       true,
			CanReadLogs:  subject.canReadLogs(),
			CanUpdate:    subject.CanUpdate,
			HasServers:   len(subject.functionalServers()) > 0,
			ServerErrors: map[string]string{},
			Selection:    u11EmptySelection(),
		}
		if !state.HasServers || !state.CanReadLogs {
			return web.JSON(state)
		}

		loaded := subject.LoadContainers(r.Context())
		state.ServerErrors = loaded.Errors
		query := r.URL.Query()
		state.Selection = U11SelectTargets(loaded.Containers, query.Get("pull_request_id"), query.Get("service"), subject.Kind == U11KindApplication)
		first := ""
		if len(state.Selection.Sources) > 0 {
			first = state.Selection.Sources[0].Container
		}
		state.ShowTimestamps = subject.timestampsFor(first)

		return web.JSON(state)
	}
}

// timestampsFor is the stored "show timestamps" flag of a container.
func (s *U11Subject) timestampsFor(container string) bool {
	if s.Kind != U11KindService {
		return s.IncludeTimestamps
	}
	name := s.servicePartName(container)
	for _, part := range s.Parts {
		if part.Name == name {
			return part.IncludeTimestamps
		}
	}

	return s.IncludeTimestamps
}

// servicePartName strips the service uuid from a "name-uuid" container name.
func (s *U11Subject) servicePartName(container string) string {
	if trimmed := strings.TrimSuffix(container, "-"+s.UUID); trimmed != container {
		return trimmed
	}

	return u11BeforeLast(container, "-")
}

func u11BeforeLast(value, separator string) string {
	if cut := strings.LastIndex(value, separator); cut >= 0 {
		return value[:cut]
	}

	return value
}

// U11LogsTimestamps answers POST /logs/timestamps: GetLogs::toggleTimestamps().
func U11LogsTimestamps(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		subject, failure := load(r)
		if failure != nil {
			return failure
		}
		if !subject.CanUpdate {
			return U11Deny()
		}
		var form struct {
			Container string `json:"container"`
			Value     bool   `json:"value"`
		}
		if err := r.BindInto(&form); err != nil {
			return web.Fail(err)
		}
		if subject.Kind == U11KindService && !u11ServicePart(subject, form.Container) {
			return u11Error(422, "Unknown container.")
		}
		if subject.SaveTimestamps != nil {
			if err := subject.SaveTimestamps(r.Context(), form.Container, form.Value); err != nil {
				return web.Fail(err)
			}
		}

		return web.JSON(map[string]any{"showTimestamps": form.Value})
	}
}

func u11ServicePart(subject *U11Subject, container string) bool {
	name := subject.servicePartName(container)
	for _, part := range subject.Parts {
		if part.Name == name {
			return true
		}
	}

	return false
}

// u11LogRequest is one read of the log endpoint.
type u11LogRequest struct {
	mode       string
	sources    []U11Source
	lines      int
	since      map[string]string
	timestamps bool
	preview    bool
}

// U11LogsData answers GET /logs/data: GetLogs::getLogs(), copyLogs() and
// downloadAllLogs(), told apart by the mode of the query.
func U11LogsData(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		subject, failure := load(r)
		if failure != nil {
			return failure
		}
		request, message := parseLogRequest(r)
		if message != "" {
			return u11Error(422, message)
		}
		exporting := request.mode != "view"
		if !subject.canReadLogs() {
			if exporting {
				return U11Deny()
			}

			return web.JSON(map[string]any{"logs": "Unauthorized."})
		}
		servers, ok := subject.authorizedSources(request.sources)
		if !ok {
			if exporting {
				return U11Deny()
			}

			return web.JSON(map[string]any{"logs": "Unauthorized."})
		}

		maxBytes, label := u11MaxDisplayBytes, u11TruncatedLabelView
		if request.mode == "download" {
			maxBytes, label = u11MaxDownloadBytes, u11TruncatedLabelExport
		}
		logs, err := subject.readLogs(r.Context(), request, servers, maxBytes, label)
		if err != nil {
			return u11Error(502, err.Error())
		}
		if !exporting {
			return web.JSON(map[string]any{"logs": logs})
		}

		secrets, err := subject.Secrets(r.Context(), request.preview)
		if err != nil {
			return web.Fail(err)
		}
		logs = secrets.Redact(logs)
		if request.mode == "copy" {
			return web.JSON(map[string]any{"logs": logs})
		}

		return web.Text(logs).
			WithHeader("Content-Disposition", `attachment; filename="`+u11DownloadName(subject, request)+`"`)
	}
}

func parseLogRequest(r *web.Request) (u11LogRequest, string) {
	query := r.URL.Query()
	request := u11LogRequest{
		mode:       query.Get("mode"),
		lines:      docker.NormalizeLogLines(query.Get("lines"), u11DefaultLogLines, U11MaxLogLines),
		timestamps: docker.ParseLogTimestampFlag(query.Get("timestamps")),
		preview:    u11NormalizeDeployment(query.Get("pull_request_id")) != "0",
		since:      map[string]string{},
	}
	switch request.mode {
	case "", "view":
		request.mode = "view"
	case "copy", "download":
	default:
		return request, "The mode is invalid."
	}
	if request.lines == 0 {
		request.lines = 1000
	}

	if raw := query.Get("sources"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &request.sources); err != nil {
			return request, "The sources are invalid."
		}
	}
	if len(request.sources) == 0 {
		return request, "Pick a container."
	}
	if raw := query.Get("since"); raw != "" {
		if strings.HasPrefix(raw, "{") {
			if err := json.Unmarshal([]byte(raw), &request.since); err != nil {
				return request, "The since value is invalid."
			}
		} else if len(request.sources) > 0 {
			request.since[request.sources[0].Label] = raw
		}
	}

	return request, ""
}

// authorizedSources is GetLogs::authorizedSources(): every source must be on a
// server of the resource and carry a safe container name of the resource. One
// bad source rejects the whole read before any command runs.
func (s *U11Subject) authorizedSources(sources []U11Source) (map[string]*models.Server, bool) {
	resolved := map[string]*models.Server{}
	labels := map[string]bool{}
	for _, source := range sources {
		if source.Label == "" || strings.ContainsAny(source.Label, "\t\n") || labels[source.Label] {
			return nil, false
		}
		server := s.serverByUUID(source.Server)
		if server == nil {
			return nil, false
		}
		if !U11ValidContainerName(source.Container) || !strings.Contains(source.Container, s.UUID) {
			return nil, false
		}
		labels[source.Label] = true
		resolved[source.Server] = server
	}

	return resolved, true
}

// readLogs runs the log commands of every functional source and returns one
// stream.
func (s *U11Subject) readLogs(ctx context.Context, request u11LogRequest, servers map[string]*models.Server, maxBytes int, limitLabel string) (string, error) {
	type group struct {
		label string
		logs  string
	}
	groups := []group{}
	truncated := false
	single := len(request.sources) == 1
	for _, source := range request.sources {
		server := servers[source.Server]
		if !server.IsFunctional() {
			continue
		}
		options := u11LogOptions(request, request.since[source.Label])
		fetched, wasTruncated, err := u11FetchLogs(ctx, server, u11LogCommand(server, source.Container, options), maxBytes)
		if err != nil {
			return "", err
		}
		truncated = truncated || wasTruncated
		groups = append(groups, group{label: source.Label, logs: fetched})
	}
	if len(groups) == 0 {
		return "", nil
	}

	var merged string
	switch {
	case single:
		merged = u11SortTimestamped(groups[0].logs, request.mode == "view" || request.timestamps)
	default:
		strip := request.mode != "view" && !request.timestamps
		rows := make([]u11Row, 0)
		for _, item := range groups {
			for _, line := range strings.Split(item.logs, "\n") {
				if strings.TrimSpace(line) == "" {
					continue
				}
				rows = append(rows, u11Row{timestamp: strings.SplitN(line, " ", 2)[0], label: item.label, line: line})
			}
		}
		sort.SliceStable(rows, func(left, right int) bool {
			if rows[left].timestamp != rows[right].timestamp {
				return rows[left].timestamp < rows[right].timestamp
			}

			return rows[left].label < rows[right].label
		})
		lines := make([]string, 0, len(rows))
		for _, row := range rows {
			text := row.line
			if strip {
				text = u11StripTimestamp(text)
			}
			if request.mode == "view" {
				lines = append(lines, row.label+"\t"+text)
			} else {
				lines = append(lines, row.label+" | "+text)
			}
		}
		merged = strings.Join(lines, "\n")
		if len(merged) > maxBytes {
			merged = strings.TrimRight(strings.ToValidUTF8(merged[:maxBytes], ""), "\n")
			truncated = true
		}
	}
	if truncated && merged != "" {
		merged += "\n\n[... Output truncated at " + limitLabel + " limit ...]"
	}

	return merged, nil
}

type u11Row struct {
	timestamp string
	label     string
	line      string
}

// u11LogOptions are the docker logs flags of one read.
func u11LogOptions(request u11LogRequest, since string) string {
	switch request.mode {
	case "download":
		if request.timestamps {
			return "-t"
		}

		return ""
	case "copy":
		options := "-n " + u11Tail(request.lines)
		if request.timestamps {
			options += " -t"
		}

		return options
	}
	if u11DockerTimestamp.MatchString(since) {
		// --since without -n makes dockerd decode the whole log file on every
		// tick; with -n it reads from the end.
		return "--since " + since + " -n " + strconv.Itoa(U11MaxLogLines) + " -t"
	}

	return "-n " + u11Tail(request.lines) + " -t"
}

func u11Tail(lines int) string {
	if lines == docker.AllLogLines {
		return "all"
	}
	if lines > U11MaxLogLines {
		return strconv.Itoa(U11MaxLogLines)
	}

	return strconv.Itoa(lines)
}

// u11LogCommand is GetLogs::logCommand().
func u11LogCommand(server *models.Server, container, options string) string {
	options = strings.TrimSpace(options)
	if options != "" {
		options += " "
	}
	command := "docker logs " + options + container
	if server.IsSwarm() {
		command = "docker service logs " + options + container
	}

	return docker.RemoteCommandWithTimeout(command, 30)
}

// u11FetchLogs is executeLogCommand(): the output is cut at maxBytes inside the
// shell, so a huge log is never transferred whole.
func u11FetchLogs(ctx context.Context, server *models.Server, command string, maxBytes int) (string, bool, error) {
	remote, err := U11RemoteFor(ctx, server)
	if err != nil {
		return "", false, errors.New(u11cPublicError(ctx, server, err))
	}
	callCtx, cancel := context.WithTimeout(ctx, u11LogsLocalTimeout)
	defer cancel()
	bounded := "(" + command + ") 2>&1 | head -c " + strconv.Itoa(maxBytes+1)
	output, err := remote.Execute(callCtx, []string{bounded}, serverops.ExecOptions{})
	if err != nil && output == "" {
		u11cLogError(ctx, "logs could not be read", server, err)

		return "", false, fmt.Errorf("Could not read the logs on server %s.", server.Name)
	}
	truncated := len(output) > maxBytes
	if truncated {
		output = output[:maxBytes]
	}
	output = strings.ToValidUTF8(output, "�")
	output = u11ANSIPattern.ReplaceAllString(output, "")

	return strings.TrimRight(output, "\n"), truncated, nil
}

// u11SortTimestamped puts the timestamped lines back into order, as Docker
// writes stdout and stderr separately.
func u11SortTimestamped(logs string, timestamped bool) string {
	if !timestamped {
		return logs
	}
	lines := strings.Split(logs, "\n")
	sort.SliceStable(lines, func(left, right int) bool {
		return strings.SplitN(lines[left], " ", 2)[0] < strings.SplitN(lines[right], " ", 2)[0]
	})

	return strings.Join(lines, "\n")
}

func u11StripTimestamp(line string) string {
	if match := u11TimestampPrefix.FindStringSubmatch(line); match != nil {
		return match[1]
	}

	return line
}

func u11DownloadName(subject *U11Subject, request u11LogRequest) string {
	name := subject.UUID
	if len(request.sources) == 1 {
		name = request.sources[0].Container
	}

	return name + "-logs.txt"
}
