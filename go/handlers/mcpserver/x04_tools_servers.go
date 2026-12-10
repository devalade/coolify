package mcpserver

import (
	"context"
	"fmt"
	"sort"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/mcp"
	"app/models"
)

// x04ListServers answers list_servers: the servers the token may see, with
// their reachability.
func x04ListServers(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	reachable, hasReachable, reachableErr := x04ReachableFilter(args)
	if reachableErr != nil {
		return nil, reachableErr
	}

	query := models.ServersNotDeleted(models.ServersOwnedByTeam(teamID)(model.Query[models.Server]())).With("settings")
	if hasReachable {
		query = query.WhereRelationEq("settings", "is_reachable", reachable)
	}

	servers, err := query.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the servers of team %d: %w", teamID, err)
	}

	start, end := x04PageStart(paged, len(servers)), x04PageEnd(paged, len(servers))
	summaries := make([]map[string]any, 0, end-start)
	for _, server := range servers[start:end] {
		summary := map[string]any{
			"uuid": server.UUID,
			"name": server.Name,
			"ip":   server.IP,
		}
		if server.Settings != nil {
			summary["is_reachable"] = server.Settings.IsReachable
			summary["is_usable"] = server.Settings.IsUsable
		}
		summaries = append(summaries, summary)
	}

	extra := mcp.Filter(map[string]any{})
	if hasReachable {
		extra["reachable"] = fmt.Sprintf("%t", reachable)
	}

	return &mcp.Result{
		Data:       summaries,
		Pagination: paged.Meta("list_servers", len(servers), extra),
	}, nil
}

// x04ReachableFilter reads the reachable argument. A string that spells true
// or false is what an agent sends when it has no boolean type, so it is
// accepted too.
func x04ReachableFilter(args mcp.Args) (bool, bool, error) {
	value, present := args.Lookup("reachable")
	if !present || value == nil {
		return false, false, nil
	}

	switch typed := value.(type) {
	case bool:
		return typed, true, nil
	case string:
		switch typed {
		case "true", "1":
			return true, true, nil
		case "false", "0":
			return false, true, nil
		}
	}

	return false, false, fmt.Errorf("reachable must be true or false.")
}

// x04GetServer answers get_server: one server with its settings summary.
func x04GetServer(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}

	uuid, ok, _ := args.String("uuid")
	if !ok {
		return nil, fmt.Errorf("uuid argument is required.")
	}

	server, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		With("settings").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Server [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load server %q: %w", uuid, err)
	}

	settings := server.Settings
	server.Settings = nil

	data, err := mcp.StructMap(server)
	if err != nil {
		return nil, fmt.Errorf("encode server %q: %w", uuid, err)
	}
	scrubbed, _ := mcp.ScrubSensitive(data).(map[string]any)
	if settings != nil {
		scrubbed["is_reachable"] = settings.IsReachable
		scrubbed["is_usable"] = settings.IsUsable
		scrubbed["connection_timeout"] = settings.ConnectionTimeout
	}

	return &mcp.Result{
		Data:    mcp.RemoveNeverReturned(scrubbed),
		Actions: x04ActionsForServer(uuid),
	}, nil
}

// x04ListDestinations answers list_destinations: the Docker destinations of the
// team's servers, with an optional server filter.
func x04ListDestinations(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	serverUUID, hasServer, isString := args.String("server_uuid")
	if !isString {
		return nil, fmt.Errorf("server_uuid must be a non-empty string.")
	}

	var serverIDs []int64
	if hasServer {
		server, err := model.Query[models.Server]().
			WhereEq("team_id", teamID).
			WhereEq("uuid", serverUUID).
			First(ctx)
		if db.IsNotFound(err) {
			return nil, fmt.Errorf("Server [%s] not found.", serverUUID)
		}
		if err != nil {
			return nil, fmt.Errorf("load server %q: %w", serverUUID, err)
		}
		serverIDs = []int64{server.ID}
	} else {
		servers, err := models.ServersNotDeleted(models.ServersOwnedByTeam(teamID)(model.Query[models.Server]())).Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("list the servers of team %d: %w", teamID, err)
		}
		serverIDs = make([]int64, 0, len(servers))
		for _, server := range servers {
			serverIDs = append(serverIDs, server.ID)
		}
	}

	destinations := []map[string]any{}

	standalone, err := model.Query[models.StandaloneDocker]().WhereIn("server_id", serverIDs).With("server").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the destinations of team %d: %w", teamID, err)
	}
	for _, destination := range standalone {
		destinations = append(destinations, map[string]any{
			"uuid":        destination.UUID,
			"name":        destination.Name,
			"network":     destination.Network,
			"type":        "standalone",
			"server_uuid": x04ServerUUID(destination.Server),
		})
	}

	swarm, err := model.Query[models.SwarmDocker]().WhereIn("server_id", serverIDs).With("server").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the swarm destinations of team %d: %w", teamID, err)
	}
	for _, destination := range swarm {
		destinations = append(destinations, map[string]any{
			"uuid":        destination.UUID,
			"name":        destination.Name,
			"network":     destination.Network,
			"type":        "swarm",
			"server_uuid": x04ServerUUID(destination.Server),
		})
	}

	sort.SliceStable(destinations, func(i, j int) bool {
		return fmt.Sprint(destinations[i]["name"]) < fmt.Sprint(destinations[j]["name"])
	})

	start, end := x04PageStart(paged, len(destinations)), x04PageEnd(paged, len(destinations))
	extra := mcp.Filter(map[string]any{})
	if hasServer {
		extra["server_uuid"] = serverUUID
	}

	return &mcp.Result{
		Data:       destinations[start:end],
		Pagination: paged.Meta("list_destinations", len(destinations), extra),
	}, nil
}

func x04ServerUUID(server *models.Server) string {
	if server == nil {
		return ""
	}

	return server.UUID
}
