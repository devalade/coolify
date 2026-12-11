package jobs

// A-11b: the start, stop, and restart jobs behind the database API actions. The
// engines live in internal/database; this job loads the rows an engine needs,
// runs it, and stores the resulting status.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/database"
	"app/internal/imagescan"
	"app/internal/status"
	"app/models"
)

// DatabaseLifecycle runs one action of a standalone database.
type DatabaseLifecycle struct {
	// Kind is the PHP type(), for example "standalone-postgresql".
	Kind   string
	ID     int64
	Action string // start, restart, or stop
	// DockerCleanup dispatches the server cleanup after a stop.
	DockerCleanup bool
	// Restore puts the old image back when the restart of an image update
	// does not start, as the inline restart of PHP does. Nil for every other
	// action.
	Restore *imagescan.ImageRestore `json:",omitempty"`
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec database.Transport `json:"-"`
}

// JobOptions matches DatabaseStartJob: one try and ten minutes.
func (DatabaseLifecycle) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 10 * time.Minute}
}

// Handle runs the action. When the restart of an image update fails before the
// container is running, the old image is put back.
func (j DatabaseLifecycle) Handle(ctx context.Context) error {
	err := j.handle(ctx)
	if err != nil && !isStartedError(err) {
		j.Restore.Apply(ctx)
	}

	return err
}

func (j DatabaseLifecycle) handle(ctx context.Context) error {
	row, err := a11bJobDatabaseRow(ctx, j.Kind, j.ID)
	if err != nil {
		return err
	}
	server, err := e26DestinationServer(ctx, row.DestinationType, row.DestinationID)
	if err != nil {
		return err
	}

	transport := j.Exec
	if transport == nil && server != nil {
		transport, err = e26SSHTransportFor(server)
		if err != nil {
			return err
		}
	}

	switch j.Action {
	case "stop":
		return j.stop(ctx, row, server, transport)
	case "start", "restart":
		return j.start(ctx, row, server, transport)
	}

	return fmt.Errorf("database action %q of %s is unknown", j.Action, j.Kind)
}

// a11bJobRow is the base row of a database that an action needs.
type a11bJobRow struct {
	UUID            string `db:"uuid"`
	Name            string `db:"name"`
	Status          string `db:"status"`
	IsPublic        bool   `db:"is_public"`
	DestinationType string `db:"destination_type"`
	DestinationID   int64  `db:"destination_id"`
	EnvironmentID   *int64 `db:"environment_id"`
}

// a11bJobTable is the table of a database type.
var a11bJobTables = map[string]string{
	"standalone-postgresql": "standalone_postgresqls",
	"standalone-mysql":      "standalone_mysqls",
	"standalone-mariadb":    "standalone_mariadbs",
	"standalone-mongodb":    "standalone_mongodbs",
	"standalone-redis":      "standalone_redis",
	"standalone-keydb":      "standalone_keydbs",
	"standalone-dragonfly":  "standalone_dragonflies",
	"standalone-clickhouse": "standalone_clickhouses",
	"standalone-sqlite":     "standalone_sqlites",
}

func a11bJobDatabaseRow(ctx context.Context, kind string, id int64) (a11bJobRow, error) {
	table, ok := a11bJobTables[kind]
	if !ok {
		return a11bJobRow{}, fmt.Errorf("database type %q is unknown", kind)
	}
	rows, err := db.Select[a11bJobRow](ctx,
		"select uuid, name, status, is_public, destination_type, destination_id, environment_id from "+table+" where id = ?", id)
	if err != nil {
		return a11bJobRow{}, fmt.Errorf("load %s %d: %w", kind, id, err)
	}
	if len(rows) == 0 {
		return a11bJobRow{}, &db.NotFoundError{Table: table}
	}

	return rows[0], nil
}

// stop stops the database and stores the stopped status, as StopDatabase does.
func (j DatabaseLifecycle) stop(ctx context.Context, row a11bJobRow, server *models.Server, transport database.Transport) error {
	if server == nil {
		return errors.New("Server is not functional")
	}
	target := database.LifecycleTarget{
		Type:     j.Kind,
		UUID:     row.UUID,
		Name:     row.Name,
		Server:   e26DatabaseServer(server),
		IsPublic: row.IsPublic,
	}
	result, err := database.StopDatabase(ctx, transport, target, database.StopOptions{
		DockerCleanup:           j.DockerCleanup,
		ResetRestartCount:       true,
		RemoveContainer:         true,
		KeepAnonymousDataVolume: true,
	})
	if err != nil {
		return err
	}

	values := db.Values{
		"status":            result.Status,
		"restart_count":     0,
		"last_restart_at":   nil,
		"last_restart_type": nil,
	}
	if _, err := db.Table(a11bJobTables[j.Kind]).WhereEq("id", j.ID).Update(ctx, values); err != nil {
		return fmt.Errorf("store the stopped status of database %s: %w", row.UUID, err)
	}
	if j.DockerCleanup {
		if _, err := queue.Dispatch(ctx, DockerCleanup{Server: *server}); err != nil {
			return fmt.Errorf("queue the docker cleanup of server %d: %w", server.ID, err)
		}
	}

	return nil
}

// start runs the engine start of the database and stores its status.
func (j DatabaseLifecycle) start(ctx context.Context, row a11bJobRow, server *models.Server, transport database.Transport) error {
	if server == nil {
		return errors.New("Server is not functional")
	}
	start, err := a11bStartFunc(ctx, j.Kind, j.ID, row, server, transport)
	if err != nil {
		return err
	}
	result, err := start(ctx)
	if err != nil {
		return err
	}

	if result.ContainerInspect != "" {
		containers := status.ParseInspectOutput(result.ContainerInspect)
		if len(containers) > 0 {
			if _, err := db.Table(a11bJobTables[j.Kind]).WhereEq("id", j.ID).Update(ctx, db.Values{
				"status":         status.ContainerStatus(containers[0]),
				"last_online_at": date.Now(ctx),
			}); err != nil {
				return startedError{fmt.Errorf("store the started status of database %s: %w", row.UUID, err)}
			}
		}
	}

	return nil
}

// a11bStartFunc builds the start call of one engine.
func a11bStartFunc(ctx context.Context, kind string, id int64, row a11bJobRow, server *models.Server, transport database.Transport) (func(context.Context) (database.StartResult, error), error) {
	environment, err := a11bJobEnvironment(ctx, row.EnvironmentID)
	if err != nil {
		return nil, err
	}
	network, err := a11bJobNetwork(ctx, server, row.DestinationType, row.DestinationID)
	if err != nil {
		return nil, err
	}
	morph := a11bJobMorph[kind]
	storages, err := a11bJobStorages(ctx, morph, id)
	if err != nil {
		return nil, err
	}
	files, err := a11bJobFiles(ctx, morph, id)
	if err != nil {
		return nil, err
	}
	certificates, err := a11bJobCertificates(ctx, server.ID, morph, id)
	if err != nil {
		return nil, err
	}
	variables, err := a11bJobVariables(ctx, morph, id)
	if err != nil {
		return nil, err
	}
	now := date.Now(ctx)

	switch kind {
	case "standalone-postgresql":
		databaseModel, err := model.Find[models.StandalonePostgresql](ctx, id)
		if err != nil {
			return nil, err
		}
		resource := database.PostgresResource(&databaseModel, server, environment, network, storages, files, certificates, variables, now)

		return func(ctx context.Context) (database.StartResult, error) {
			return database.StartPostgres(ctx, transport, resource)
		}, nil
	case "standalone-mysql":
		databaseModel, err := model.Find[models.StandaloneMysql](ctx, id)
		if err != nil {
			return nil, err
		}
		resource := database.MysqlResourceFromModels(&databaseModel, server, environment, network, storages, files, certificates, variables, now)

		return func(ctx context.Context) (database.StartResult, error) {
			return database.StartMysql(ctx, transport, resource)
		}, nil
	case "standalone-mariadb":
		databaseModel, err := model.Find[models.StandaloneMariadb](ctx, id)
		if err != nil {
			return nil, err
		}
		resource := database.MariadbResourceFromModels(&databaseModel, server, environment, network, storages, files, certificates, variables, now)

		return func(ctx context.Context) (database.StartResult, error) {
			return database.StartMariadb(ctx, transport, resource)
		}, nil
	case "standalone-mongodb":
		databaseModel, err := model.Find[models.StandaloneMongodb](ctx, id)
		if err != nil {
			return nil, err
		}
		resource := database.NewMongoResource(&databaseModel, server, environment, network, storages, files, certificates, variables, now)

		return func(ctx context.Context) (database.StartResult, error) {
			return database.StartMongo(ctx, transport, resource)
		}, nil
	case "standalone-clickhouse":
		databaseModel, err := model.Find[models.StandaloneClickhouse](ctx, id)
		if err != nil {
			return nil, err
		}
		resource := database.NewClickhouseResource(&databaseModel, server, environment, network, storages, files, certificates, variables, now)

		return func(ctx context.Context) (database.StartResult, error) {
			return database.StartClickhouse(ctx, transport, resource)
		}, nil
	case "standalone-redis":
		databaseModel, err := model.Find[models.StandaloneRedis](ctx, id)
		if err != nil {
			return nil, err
		}
		resource := database.RedisResource(&databaseModel, server, environment, network, storages, files, certificates, variables, now)

		return func(ctx context.Context) (database.StartResult, error) {
			return database.StartRedis(ctx, transport, resource)
		}, nil
	case "standalone-keydb":
		databaseModel, err := model.Find[models.StandaloneKeydb](ctx, id)
		if err != nil {
			return nil, err
		}
		resource := database.KeydbResource(&databaseModel, server, environment, network, storages, files, certificates, variables, now)

		return func(ctx context.Context) (database.StartResult, error) {
			return database.StartKeydb(ctx, transport, resource)
		}, nil
	case "standalone-dragonfly":
		databaseModel, err := model.Find[models.StandaloneDragonfly](ctx, id)
		if err != nil {
			return nil, err
		}
		resource := database.DragonflyResource(&databaseModel, server, environment, network, storages, files, certificates, variables, now)

		return func(ctx context.Context) (database.StartResult, error) {
			return database.StartDragonfly(ctx, transport, resource)
		}, nil
	}

	return nil, fmt.Errorf("the start of %s is not ported yet", kind)
}

// a11bJobMorph is the resource_type column of each database kind.
var a11bJobMorph = map[string]string{
	"standalone-postgresql": models.StandalonePostgresqlMorphName,
	"standalone-mysql":      models.StandaloneMysqlMorphName,
	"standalone-mariadb":    models.StandaloneMariadbMorphName,
	"standalone-mongodb":    models.StandaloneMongodbMorphName,
	"standalone-redis":      models.StandaloneRedisMorphName,
	"standalone-keydb":      models.StandaloneKeydbMorphName,
	"standalone-dragonfly":  models.StandaloneDragonflyMorphName,
	"standalone-clickhouse": models.StandaloneClickhouseMorphName,
	"standalone-sqlite":     models.StandaloneSqliteMorphName,
}

func a11bJobEnvironment(ctx context.Context, environmentID *int64) (*models.Environment, error) {
	if environmentID == nil {
		return nil, nil
	}
	environment, err := model.Query[models.Environment]().With("project").Find(ctx, *environmentID)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load environment %d: %w", *environmentID, err)
	}

	return &environment, nil
}

// a11bJobNetwork is the Docker network of the destination.
func a11bJobNetwork(ctx context.Context, server *models.Server, destinationType string, destinationID int64) (string, error) {
	if destinationType == models.StandaloneDockerMorphName {
		destination, err := model.Find[models.StandaloneDocker](ctx, destinationID)
		if err == nil && destination.Network != "" {
			return destination.Network, nil
		}
		if err != nil && !db.IsNotFound(err) {
			return "", fmt.Errorf("load destination %d: %w", destinationID, err)
		}
	}

	return "coolify", nil
}

func a11bJobStorages(ctx context.Context, morphName string, id int64) ([]models.LocalPersistentVolume, error) {
	storages, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", morphName).
		WhereEq("resource_id", id).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the storages of %s %d: %w", morphName, id, err)
	}

	return storages, nil
}

func a11bJobFiles(ctx context.Context, morphName string, id int64) ([]models.LocalFileVolume, error) {
	files, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", morphName).
		WhereEq("resource_id", id).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the file storages of %s %d: %w", morphName, id, err)
	}

	return files, nil
}

// a11bJobCertificates is the CA certificate of the server and the certificates
// of the database, as the start builders expect them.
func a11bJobCertificates(ctx context.Context, serverID int64, morphName string, id int64) ([]models.SslCertificate, error) {
	ca, err := model.Query[models.SslCertificate]().
		WhereEq("server_id", serverID).
		WhereEq("is_ca_certificate", true).
		First(ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, fmt.Errorf("load the CA certificate of server %d: %w", serverID, err)
	}
	certificates := make([]models.SslCertificate, 0, 2)
	if err == nil {
		certificates = append(certificates, ca)
	}
	own, err := model.Query[models.SslCertificate]().
		WhereEq("resource_type", morphName).
		WhereEq("resource_id", id).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the certificates of %s %d: %w", morphName, id, err)
	}

	return append(certificates, own...), nil
}

func a11bJobVariables(ctx context.Context, morphName string, id int64) ([]models.EnvironmentVariable, error) {
	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", morphName).
		WhereEq("resourceable_id", id).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the variables of %s %d: %w", morphName, id, err)
	}

	return variables, nil
}

// startedError marks a failure after the start went through, so the old image
// of an image update stays gone: the new one runs.
type startedError struct{ error }

func (e startedError) Unwrap() error { return e.error }

func isStartedError(err error) bool {
	var started startedError

	return errors.As(err, &started)
}
