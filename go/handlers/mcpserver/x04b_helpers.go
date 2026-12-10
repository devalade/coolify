package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/containerfiles"
	"app/internal/git"
	"app/internal/mcp"
	"app/internal/sentinel"
	"app/internal/serverops"
	"app/internal/ssh"
	"app/models"
)

// x04bServiceTemplate is the part of a one-click template list_service_templates
// returns.
type x04bServiceTemplate struct {
	Slogan        *string  `json:"slogan"`
	Category      *string  `json:"category"`
	Tags          []string `json:"tags"`
	Documentation *string  `json:"documentation"`
	Port          any      `json:"port"`
}

// x04bServiceTemplateBundle reads templates/service-templates-latest.json.
func x04bServiceTemplateBundle(ctx context.Context) (map[string]x04bServiceTemplate, error) {
	candidates := []string{"../templates/service-templates-latest.json"}
	if working, err := os.Getwd(); err == nil {
		for depth := 0; depth < 5; depth++ {
			candidates = append(candidates, filepath.Join(working, strings.Repeat("../", depth), "templates/service-templates-latest.json"))
		}
	}

	for _, candidate := range candidates {
		raw, err := os.ReadFile(candidate)
		if err != nil {
			continue
		}
		bundle := map[string]x04bServiceTemplate{}
		if err := json.Unmarshal(raw, &bundle); err != nil {
			return nil, fmt.Errorf("decode the service template bundle: %w", err)
		}

		return bundle, nil
	}

	return map[string]x04bServiceTemplate{}, nil
}

// x04bGithubApp loads one GitHub app of the team, or a system-wide one.
func x04bGithubApp(ctx context.Context, teamID int64, uuid string) (*models.GithubApp, error) {
	app, err := model.Query[models.GithubApp]().
		WhereEq("uuid", uuid).
		WhereGroup(func(query *model.Builder[models.GithubApp]) *model.Builder[models.GithubApp] {
			return query.WhereEq("team_id", teamID).OrWhereEq("is_system_wide", true)
		}).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("GitHub app [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load GitHub app %q: %w", uuid, err)
	}

	return &app, nil
}

// x04bGithubToken returns an installation token, or the empty string for a
// public source.
func x04bGithubToken(ctx context.Context, app *models.GithubApp) (string, error) {
	if app.IsPublic {
		return "", nil
	}
	if app.PrivateKeyID == nil {
		return "", fmt.Errorf("This GitHub app has no private key.")
	}
	key, err := model.Query[models.PrivateKey]().WhereEq("id", *app.PrivateKeyID).First(ctx)
	if err != nil {
		return "", fmt.Errorf("load the private key of %s: %w", app.Name, err)
	}

	return git.GithubInstallationToken(ctx, git.NewClient(), app, &key, time.Now(), 20*time.Second)
}

// x04bGithubRepositories lists the installation repositories of a GitHub app.
func x04bGithubRepositories(ctx context.Context, app *models.GithubApp) ([]map[string]any, error) {
	token, err := x04bGithubToken(ctx, app)
	if err != nil {
		return nil, fmt.Errorf("Failed to load repositories: %w", err)
	}
	client := git.NewClient()
	repositories := []any{}
	for page := 1; page <= 20; page++ {
		batch, err := git.LoadGithubRepositoriesPage(ctx, client, app, token, page)
		if err != nil {
			return nil, fmt.Errorf("Failed to load repositories: %w", err)
		}
		if len(batch.Repositories) == 0 {
			break
		}
		repositories = append(repositories, batch.Repositories...)
		if len(batch.Repositories) < 100 {
			break
		}
	}

	rows := make([]map[string]any, 0, len(repositories))
	for _, raw := range repositories {
		repository, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		rows = append(rows, map[string]any{
			"id": repository["id"], "name": repository["name"], "full_name": repository["full_name"],
			"private": repository["private"], "html_url": repository["html_url"],
			"default_branch": repository["default_branch"],
		})
	}

	return rows, nil
}

// x04bGithubBranches lists the branches of one repository.
func x04bGithubBranches(ctx context.Context, app *models.GithubApp, owner, repo string) ([]map[string]any, error) {
	token, err := x04bGithubToken(ctx, app)
	if err != nil {
		return nil, fmt.Errorf("Failed to load branches: %w", err)
	}

	rows := []map[string]any{}
	client := &http.Client{Timeout: 20 * time.Second}
	for page := 1; page <= 20; page++ {
		requestURL := fmt.Sprintf("%s/repos/%s/%s/branches?per_page=100&page=%d",
			strings.TrimRight(app.APIURL, "/"), owner, repo, page)
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
		if err != nil {
			return nil, fmt.Errorf("Failed to load branches: %w", err)
		}
		request.Header.Set("Accept", "application/vnd.github.v3+json")
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := client.Do(request)
		if err != nil {
			return nil, fmt.Errorf("Failed to load branches: %w", err)
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			hint := "GitHub API request failed."
			switch response.StatusCode {
			case http.StatusUnauthorized, http.StatusForbidden:
				hint = "GitHub app credentials/installation invalid or missing permissions."
			case http.StatusNotFound:
				hint = "Repository not found or not accessible to this GitHub app."
			}

			return nil, fmt.Errorf("%s (HTTP %d)", hint, response.StatusCode)
		}

		branches := []map[string]any{}
		if err := json.NewDecoder(response.Body).Decode(&branches); err != nil {
			response.Body.Close()

			return nil, fmt.Errorf("Failed to load branches: %w", err)
		}
		response.Body.Close()
		if len(branches) == 0 {
			break
		}
		for _, branch := range branches {
			commit, _ := branch["commit"].(map[string]any)
			commitSHA := any(nil)
			if commit != nil {
				commitSHA = commit["sha"]
			}
			rows = append(rows, map[string]any{
				"name": branch["name"], "protected": branch["protected"], "commit_sha": commitSHA,
			})
		}
		if len(branches) < 100 {
			break
		}
	}

	return rows, nil
}

// x04bGetServerMetrics answers get_server_metrics with the Sentinel client.
func x04bGetServerMetrics(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "server_uuid")
	if err != nil {
		return nil, err
	}
	minutes, err := args.Int("minutes", 60)
	if err != nil {
		return nil, err
	}
	if minutes < 1 {
		return nil, fmt.Errorf("minutes must be a positive integer.")
	}
	if minutes > 43200 {
		minutes = 43200
	}

	server, err := model.Query[models.Server]().WhereEq("team_id", teamID).WhereEq("uuid", uuid).With("settings").First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Server [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load server %q: %w", uuid, err)
	}
	if !server.IsMetricsEnabled() {
		return nil, fmt.Errorf("Metrics are not enabled for this server. Enable Sentinel metrics in the server settings first.")
	}

	rangeKey := "24h"
	if minutes > 1440 && minutes <= 10080 {
		rangeKey = "7d"
	} else if minutes > 10080 {
		rangeKey = "30d"
	}

	token := ""
	if server.Settings != nil && server.Settings.SentinelToken != nil {
		token = server.Settings.SentinelToken.Value
	}
	target := sentinel.Target{ID: server.ID, UUID: server.UUID, Token: token}
	executor, err := x04bServerExecutor(ctx, &server)
	if err != nil {
		return nil, err
	}
	client := sentinel.NewMetricsClient(target, executor)

	summary := client.Summary(ctx)
	network := client.NetworkHistory(ctx, rangeKey)
	since := time.Now().Add(-time.Duration(minutes) * time.Minute).UnixMilli()

	series := map[string]any{
		"cpu_percent":              x04bRecentPoints(client.History(ctx, "cpu", rangeKey), since),
		"memory_used_bytes":        x04bRecentPoints(client.History(ctx, "memory", rangeKey), since),
		"disk_used_percent":        x04bRecentPoints(client.History(ctx, "disk", rangeKey), since),
		"load1":                    x04bRecentPoints(client.History(ctx, "load", rangeKey), since),
		"network_rx_bytes_per_sec": x04bRecentPoints(network.RX, since),
		"network_tx_bytes_per_sec": x04bRecentPoints(network.TX, since),
	}

	var current any
	if summary != nil {
		current = map[string]any{
			"cpu_percent": summary.CPU, "memory_used_bytes": summary.MemUsed,
			"memory_total_bytes": summary.MemTotal, "disk_used_bytes": summary.DiskUsed,
			"disk_total_bytes": summary.DiskTotal, "disk_used_percent": summary.DiskPercent,
			"load1": summary.Load1, "network_rx_bytes_per_sec": summary.NetRx,
			"network_tx_bytes_per_sec": summary.NetTx,
		}
	}

	return &mcp.Result{Data: map[string]any{
		"server_uuid": server.UUID, "server_name": server.Name, "online": summary != nil,
		"minutes": minutes, "bucket_seconds": client.BucketMs(rangeKey) / 1000,
		"current": current, "series": series,
		"series_format": "[timestamp_ms, value] pairs, averaged per bucket",
	}}, nil
}

func x04bRecentPoints(points []sentinel.SeriesPoint, since int64) []any {
	rows := []any{}
	for _, point := range points {
		if point.Time < since {
			continue
		}
		rows = append(rows, []any{point.Time, point.Value})
	}

	return rows
}

// x04bExecutor runs command batches on one server over SSH.
type x04bExecutor struct {
	target ssh.Target
}

func (e x04bExecutor) Execute(ctx context.Context, commands []string, options serverops.ExecOptions) (string, error) {
	result, err := ssh.NewRunner(ssh.DefaultOptions()).Run(ctx, e.target, commands, ssh.RunOptions{})
	if err != nil {
		return "", err
	}

	return result.Stdout, nil
}

// x04bServerExecutor builds the SSH executor of a server.
func x04bServerExecutor(ctx context.Context, server *models.Server) (x04bExecutor, error) {
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		return x04bExecutor{}, fmt.Errorf("build the SSH target of server %q: %w", server.UUID, err)
	}

	return x04bExecutor{target: target}, nil
}

// x04bPortValue returns the scalar port of a template as a string, or nil.
func x04bPortValue(port any) any {
	switch typed := port.(type) {
	case nil:
		return nil
	case string:
		return typed
	case float64:
		return fmt.Sprintf("%v", typed)
	default:
		return nil
	}
}
