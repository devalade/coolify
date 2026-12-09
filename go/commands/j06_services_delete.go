package commands

// J-06: ServicesDelete is the Go port of services:delete, the interactive
// command that deletes one kind of resource from the instance.

import (
	"context"
	"fmt"
	"sort"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// ServicesDelete deletes applications, databases, services, or servers that
// the operator picks.
type ServicesDelete struct{}

func (*ServicesDelete) Name() string        { return "services:delete" }
func (*ServicesDelete) Description() string { return "Delete a service from the database" }

func (c *ServicesDelete) Run(ctx context.Context, con *console.Console) error {
	resource, err := con.Choice(ctx, "What service do you want to delete?",
		[]string{"Application", "Database", "Service", "Server"})
	if err != nil {
		return err
	}

	switch resource {
	case "Application":
		return c.deleteApplication(ctx, con)
	case "Database":
		return c.deleteDatabase(ctx, con)
	case "Service":
		return c.deleteService(ctx, con)
	case "Server":
		return c.deleteServer(ctx, con)
	}

	return nil
}

func (c *ServicesDelete) deleteServer(ctx context.Context, con *console.Console) error {
	servers, err := model.Query[models.Server]().Get(ctx)
	if err != nil {
		return fmt.Errorf("list the servers: %w", err)
	}
	if len(servers) == 0 {
		con.Error("There are no applications to delete.")

		return nil
	}

	items := make([]console.Item[int64], 0, len(servers))
	names := make(map[int64]string, len(servers))
	for index := range servers {
		items = append(items, console.Item[int64]{Value: servers[index].ID, Label: servers[index].Name})
		names[servers[index].ID] = servers[index].Name
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Value < items[j].Value })

	selected, err := con.MultiSelect(ctx, "What server do you want to delete?", items)
	if err != nil {
		return err
	}

	for _, id := range selected {
		confirmed, err := con.Confirm(ctx, "Are you sure you want to delete all selected resources?", false)
		if err != nil {
			return err
		}
		if !confirmed {
			return nil
		}

		con.Info(names[id])

		// Server::delete() soft-deletes. The queued job that removes the
		// resources finishes the work; cleanup:stucked-resources retries it.
		if _, err := db.Table("servers").WhereEq("id", id).WhereNull("deleted_at").Update(ctx, db.Values{"deleted_at": time.Now()}); err != nil {
			return fmt.Errorf("delete server %d: %w", id, err)
		}
	}

	return nil
}

func (c *ServicesDelete) deleteApplication(ctx context.Context, con *console.Console) error {
	applications, err := model.Query[models.Application]().Get(ctx)
	if err != nil {
		return fmt.Errorf("list the applications: %w", err)
	}
	if len(applications) == 0 {
		con.Error("There are no applications to delete.")

		return nil
	}

	items := make([]console.Item[int64], 0, len(applications))
	names := make(map[int64]string, len(applications))
	for index := range applications {
		items = append(items, console.Item[int64]{Value: applications[index].ID, Label: applications[index].Name})
		names[applications[index].ID] = applications[index].Name
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Value < items[j].Value })

	selected, err := con.MultiSelect(ctx, "What application do you want to delete?", items)
	if err != nil {
		return err
	}

	for _, id := range selected {
		confirmed, err := con.Confirm(ctx, "Are you sure you want to delete all selected resources?", false)
		if err != nil {
			return err
		}
		if !confirmed {
			return nil
		}

		con.Info(names[id])

		if err := j06DeleteResource(ctx, "application", id); err != nil {
			return err
		}
	}

	return nil
}

func (c *ServicesDelete) deleteDatabase(ctx context.Context, con *console.Console) error {
	databases, err := j06DatabaseLabels(ctx)
	if err != nil {
		return err
	}
	if len(databases) == 0 {
		con.Error("There are no databases to delete.")

		return nil
	}

	keys := make([]string, 0, len(databases))
	for key := range databases {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	items := make([]console.Item[string], 0, len(keys))
	for _, key := range keys {
		items = append(items, console.Item[string]{Value: key, Label: databases[key].Label})
	}

	selected, err := con.MultiSelect(ctx, "What database do you want to delete?", items)
	if err != nil {
		return err
	}

	for _, key := range selected {
		confirmed, err := con.Confirm(ctx, "Are you sure you want to delete all selected resources?", false)
		if err != nil {
			return err
		}
		if !confirmed {
			return nil
		}

		con.Info(databases[key].Label)

		if err := j06DeleteResource(ctx, databases[key].Kind, databases[key].ID); err != nil {
			return err
		}
	}

	return nil
}

func (c *ServicesDelete) deleteService(ctx context.Context, con *console.Console) error {
	services, err := model.Query[models.Service]().Get(ctx)
	if err != nil {
		return fmt.Errorf("list the services: %w", err)
	}
	if len(services) == 0 {
		con.Error("There are no services to delete.")

		return nil
	}

	items := make([]console.Item[int64], 0, len(services))
	names := make(map[int64]string, len(services))
	for index := range services {
		items = append(items, console.Item[int64]{Value: services[index].ID, Label: services[index].Name})
		names[services[index].ID] = services[index].Name
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Value < items[j].Value })

	selected, err := con.MultiSelect(ctx, "What service do you want to delete?", items)
	if err != nil {
		return err
	}

	for _, id := range selected {
		confirmed, err := con.Confirm(ctx, "Are you sure you want to delete all selected resources?", false)
		if err != nil {
			return err
		}
		if !confirmed {
			return nil
		}

		con.Info(names[id])

		if err := j06DeleteResource(ctx, "service", id); err != nil {
			return err
		}
	}

	return nil
}

// j06DatabaseEntry is one selectable database, with the morph name that its
// deletion uses.
type j06DatabaseEntry struct {
	ID    int64
	Kind  string
	Label string
}

// j06DatabaseLabels lists every database type the command offers, keyed by
// "<engine>_<id>" as PHP does.
func j06DatabaseLabels(ctx context.Context) (map[string]j06DatabaseEntry, error) {
	entries := map[string]j06DatabaseEntry{}

	types := []struct {
		key   string
		kind  string
		label string
		table string
	}{
		{key: "postgresql", kind: "standalone-postgresql", label: "PostgreSQL", table: "standalone_postgresqls"},
		{key: "mysql", kind: "standalone-mysql", label: "MySQL", table: "standalone_mysqls"},
		{key: "mariadb", kind: "standalone-mariadb", label: "MariaDB", table: "standalone_mariadbs"},
		{key: "mongodb", kind: "standalone-mongodb", label: "MongoDB", table: "standalone_mongodbs"},
		{key: "redis", kind: "standalone-redis", label: "Redis", table: "standalone_redis"},
		{key: "keydb", kind: "standalone-keydb", label: "KeyDB", table: "standalone_keydbs"},
		{key: "dragonfly", kind: "standalone-dragonfly", label: "Dragonfly", table: "standalone_dragonflies"},
		{key: "clickhouse", kind: "standalone-clickhouse", label: "ClickHouse", table: "standalone_clickhouses"},
		{key: "sqlite", kind: "standalone-sqlite", label: "SQLite", table: "standalone_sqlites"},
	}

	for _, entry := range types {
		type row struct {
			ID   int64  `db:"id"`
			Name string `db:"name"`
		}

		rows, err := db.Table(entry.table).Select("id", "name").Get[row](ctx)
		if err != nil {
			return nil, fmt.Errorf("list the %s databases: %w", entry.label, err)
		}
		for _, database := range rows {
			key := fmt.Sprintf("%s_%d", entry.key, database.ID)
			entries[key] = j06DatabaseEntry{
				ID:    database.ID,
				Kind:  entry.kind,
				Label: fmt.Sprintf("%s (%s)", database.Name, entry.label),
			}
		}
	}

	return entries, nil
}
