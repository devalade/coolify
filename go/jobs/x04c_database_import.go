package jobs

// X-04c: the queue job behind the database import REST routes. It resolves the
// database, runs internal/database.ImportDatabase over SSH, and records the
// result on the activity_log row that the route created.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/str"

	backupops "app/internal/backup"
	"app/internal/containerfiles"
	"app/internal/database"
	"app/internal/ssh"
	"app/models"
)

// X04cDatabaseImport restores one backup into a standalone database or a
// service database.
type X04cDatabaseImport struct {
	ResourceKind      string // "database" or "service_database"
	ResourceUUID      string
	ActivityID        int64
	TeamID            int64
	Source            string
	Path              string
	S3StorageUUID     string
	DumpAll           bool
	ReplaceExisting   bool
	KeepOwners        bool
	RestoreMySQLUsers bool
	SQLiteDatabase    string
}

func (X04cDatabaseImport) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 30 * time.Minute}
}

// Handle runs the import and stores its outcome on the activity row.
func (j X04cDatabaseImport) Handle(ctx context.Context) error {
	j.x04cSetStatus(ctx, "in_progress", "")
	err := j.run(ctx)
	if err != nil {
		j.x04cSetStatus(ctx, "error", err.Error())

		return err
	}
	j.x04cSetStatus(ctx, "finished", "")

	return nil
}

func (j X04cDatabaseImport) run(ctx context.Context) error {
	resource, target, err := j.x04cResolveResource(ctx)
	if err != nil {
		return err
	}
	if resource.Server.IP == "" {
		return errors.New("The database server is not available.")
	}
	transport, err := j.x04cTransport(resource.Server)
	if err != nil {
		return err
	}

	source := database.ImportSource{
		Type:              j.Source,
		Path:              j.Path,
		S3StorageUUID:     j.S3StorageUUID,
		DumpAll:           j.DumpAll,
		ReplaceExisting:   j.ReplaceExisting,
		KeepOwners:        j.KeepOwners,
		SQLiteDatabase:    j.SQLiteDatabase,
		RestoreMySQLUsers: j.RestoreMySQLUsers,
	}

	options := database.ImportOptions{
		OperationID:        x04cOperationID(),
		HelperImage:        containerfiles.HelperImage() + ":" + containerfiles.HelperVersion(ctx),
		RcloneImage:        containerfiles.HelperImage() + ":" + containerfiles.HelperVersion(ctx),
		TeamID:             j.TeamID,
		AllowAnySourcePath: true,
		Network:            target.network,
		Now:                date.Now(ctx),
	}
	if j.Source == "s3" {
		storage, failure := x04cImportStorage(ctx, j.TeamID, j.S3StorageUUID)
		if failure != nil {
			return failure
		}
		options.S3Storage = storage
	}

	_, err = database.ImportDatabase(ctx, transport, resource, source, options)

	return err
}

// x04cImportTarget is the network of the database.
type x04cImportTarget struct {
	network string
}

// x04cResolveResource loads the database of the activity.
func (j X04cDatabaseImport) x04cResolveResource(ctx context.Context) (database.ImportResource, x04cImportTarget, error) {
	if j.ResourceKind == "service_database" {
		return j.x04cResolveServiceDatabase(ctx)
	}

	resource, target, err := x04cResolveStandaloneDatabase(ctx, j.ResourceUUID)

	return resource, target, err
}

func x04cResolveStandaloneDatabase(ctx context.Context, uuid string) (database.ImportResource, x04cImportTarget, error) {
	target := x04cImportTarget{network: "coolify"}
	row, found, err := x04cFindStandalone(ctx, uuid)
	if err != nil {
		return database.ImportResource{}, target, err
	}
	if !found {
		return database.ImportResource{}, target, errors.New("Database not found.")
	}

	server, network, err := x04cDestinationServer(ctx, row.destinationType, row.destinationID)
	if err != nil {
		return database.ImportResource{}, target, err
	}
	if network != "" {
		target.network = network
	}

	return database.ImportResource{
		Type:      row.kind,
		UUID:      row.uuid,
		Name:      row.name,
		Image:     row.image,
		Status:    row.status,
		ServerID:  server.ID,
		Server:    x04cImportServer(server),
		Network:   target.network,
		Container: row.uuid,
	}, target, nil
}

func (j X04cDatabaseImport) x04cResolveServiceDatabase(ctx context.Context) (database.ImportResource, x04cImportTarget, error) {
	target := x04cImportTarget{network: "coolify"}
	databaseRow, err := model.Query[models.ServiceDatabase]().WhereEq("uuid", j.ResourceUUID).First(ctx)
	if db.IsNotFound(err) {
		return database.ImportResource{}, target, errors.New("Database not found.")
	}
	if err != nil {
		return database.ImportResource{}, target, fmt.Errorf("load service database %s: %w", j.ResourceUUID, err)
	}
	service, err := model.Query[models.Service]().Find(ctx, databaseRow.ServiceID)
	if err != nil {
		return database.ImportResource{}, target, fmt.Errorf("load service %d: %w", databaseRow.ServiceID, err)
	}
	destinationType := ""
	if service.DestinationType != nil {
		destinationType = *service.DestinationType
	}
	destinationID := int64(0)
	if service.DestinationID != nil {
		destinationID = *service.DestinationID
	}
	server, network, err := x04cDestinationServer(ctx, destinationType, destinationID)
	if err != nil {
		return database.ImportResource{}, target, err
	}
	if network != "" {
		target.network = network
	}
	image := ""
	if databaseRow.Image != nil {
		image = *databaseRow.Image
	}

	return database.ImportResource{
		Type:              models.ServiceDatabaseMorphName,
		DatabaseType:      strings.TrimPrefix(databaseRow.DatabaseType(), "standalone-"),
		IsServiceDatabase: true,
		UUID:              databaseRow.UUID,
		Name:              databaseRow.Name,
		Image:             image,
		Status:            databaseRow.Status,
		ServerID:          server.ID,
		Server:            x04cImportServer(server),
		ServiceUUID:       service.UUID,
		Container:         databaseRow.Name + "-" + service.UUID,
		Network:           target.network,
	}, target, nil
}

// x04cStandalone is the common view of a standalone database row.
type x04cStandalone struct {
	kind            string
	uuid            string
	name            string
	status          string
	image           string
	destinationType string
	destinationID   int64
}

func x04cFindStandalone(ctx context.Context, uuid string) (x04cStandalone, bool, error) {
	candidates := []func() (x04cStandalone, bool, error){
		func() (x04cStandalone, bool, error) {
			row, err := model.Query[models.StandalonePostgresql]().WhereEq("uuid", uuid).First(ctx)
			if db.IsNotFound(err) {
				return x04cStandalone{}, false, nil
			}
			return x04cStandalone{kind: "standalone-postgresql", uuid: row.UUID, name: row.Name, status: row.Status, image: row.Image, destinationType: row.DestinationType, destinationID: row.DestinationID}, err == nil, err
		},
		func() (x04cStandalone, bool, error) {
			row, err := model.Query[models.StandaloneMysql]().WhereEq("uuid", uuid).First(ctx)
			if db.IsNotFound(err) {
				return x04cStandalone{}, false, nil
			}
			return x04cStandalone{kind: "standalone-mysql", uuid: row.UUID, name: row.Name, status: row.Status, image: row.Image, destinationType: row.DestinationType, destinationID: row.DestinationID}, err == nil, err
		},
		func() (x04cStandalone, bool, error) {
			row, err := model.Query[models.StandaloneMariadb]().WhereEq("uuid", uuid).First(ctx)
			if db.IsNotFound(err) {
				return x04cStandalone{}, false, nil
			}
			return x04cStandalone{kind: "standalone-mariadb", uuid: row.UUID, name: row.Name, status: row.Status, image: row.Image, destinationType: row.DestinationType, destinationID: row.DestinationID}, err == nil, err
		},
		func() (x04cStandalone, bool, error) {
			row, err := model.Query[models.StandaloneMongodb]().WhereEq("uuid", uuid).First(ctx)
			if db.IsNotFound(err) {
				return x04cStandalone{}, false, nil
			}
			return x04cStandalone{kind: "standalone-mongodb", uuid: row.UUID, name: row.Name, status: row.Status, image: row.Image, destinationType: row.DestinationType, destinationID: row.DestinationID}, err == nil, err
		},
		func() (x04cStandalone, bool, error) {
			row, err := model.Query[models.StandaloneRedis]().WhereEq("uuid", uuid).First(ctx)
			if db.IsNotFound(err) {
				return x04cStandalone{}, false, nil
			}
			return x04cStandalone{kind: "standalone-redis", uuid: row.UUID, name: row.Name, status: row.Status, image: row.Image, destinationType: row.DestinationType, destinationID: row.DestinationID}, err == nil, err
		},
		func() (x04cStandalone, bool, error) {
			row, err := model.Query[models.StandaloneKeydb]().WhereEq("uuid", uuid).First(ctx)
			if db.IsNotFound(err) {
				return x04cStandalone{}, false, nil
			}
			return x04cStandalone{kind: "standalone-keydb", uuid: row.UUID, name: row.Name, status: row.Status, image: row.Image, destinationType: row.DestinationType, destinationID: row.DestinationID}, err == nil, err
		},
		func() (x04cStandalone, bool, error) {
			row, err := model.Query[models.StandaloneDragonfly]().WhereEq("uuid", uuid).First(ctx)
			if db.IsNotFound(err) {
				return x04cStandalone{}, false, nil
			}
			return x04cStandalone{kind: "standalone-dragonfly", uuid: row.UUID, name: row.Name, status: row.Status, image: row.Image, destinationType: row.DestinationType, destinationID: row.DestinationID}, err == nil, err
		},
		func() (x04cStandalone, bool, error) {
			row, err := model.Query[models.StandaloneClickhouse]().WhereEq("uuid", uuid).First(ctx)
			if db.IsNotFound(err) {
				return x04cStandalone{}, false, nil
			}
			return x04cStandalone{kind: "standalone-clickhouse", uuid: row.UUID, name: row.Name, status: row.Status, image: row.Image, destinationType: row.DestinationType, destinationID: row.DestinationID}, err == nil, err
		},
		func() (x04cStandalone, bool, error) {
			row, err := model.Query[models.StandaloneSqlite]().WhereEq("uuid", uuid).First(ctx)
			if db.IsNotFound(err) {
				return x04cStandalone{}, false, nil
			}
			return x04cStandalone{kind: "standalone-sqlite", uuid: row.UUID, name: row.Name, status: row.Status, image: row.Image, destinationType: row.DestinationType, destinationID: row.DestinationID}, err == nil, err
		},
	}
	for _, query := range candidates {
		row, found, err := query()
		if err != nil {
			return x04cStandalone{}, false, err
		}
		if found {
			return row, true, nil
		}
	}

	return x04cStandalone{}, false, nil
}

// x04cDestinationServer loads the server and network of a destination.
func x04cDestinationServer(ctx context.Context, destinationType string, destinationID int64) (*models.Server, string, error) {
	if destinationType == "" || destinationID == 0 {
		return nil, "", errors.New("The database has no destination.")
	}
	var serverID int64
	network := ""
	switch destinationType {
	case models.StandaloneDockerMorphName:
		destination, err := model.Find[models.StandaloneDocker](ctx, destinationID)
		if err != nil {
			return nil, "", fmt.Errorf("load destination %d: %w", destinationID, err)
		}
		serverID, network = destination.ServerID, destination.Network
	case models.SwarmDockerMorphName:
		destination, err := model.Find[models.SwarmDocker](ctx, destinationID)
		if err != nil {
			return nil, "", fmt.Errorf("load destination %d: %w", destinationID, err)
		}
		serverID, network = destination.ServerID, destination.Network
	default:
		return nil, "", fmt.Errorf("unknown destination type %q", destinationType)
	}

	server, err := model.Query[models.Server]().With("settings").Find(ctx, serverID)
	if err != nil {
		return nil, "", fmt.Errorf("load server %d: %w", serverID, err)
	}

	return &server, network, nil
}

// x04cImportServer describes the SSH target of the import.
func x04cImportServer(server *models.Server) database.Server {
	return database.Server{
		UUID:         server.UUID,
		Name:         server.Name,
		IP:           server.IP,
		User:         server.User,
		IsFunctional: server.IsFunctional(),
	}
}

// x04cImportTransport opens the remote transport of an import.
func (j X04cDatabaseImport) x04cTransport(server database.Server) (database.ImportTransport, error) {
	serverModel, err := model.Query[models.Server]().With("settings").WhereEq("uuid", server.UUID).First(context.Background())
	if err != nil {
		return nil, fmt.Errorf("load the import server: %w", err)
	}
	keyPath, err := e15EnsureKeyFile(&serverModel)
	if err != nil {
		return nil, err
	}

	return x04cImportSSH{backupops.E18SSHTransport{
		Runner:  ssh.NewRunner(ssh.DefaultOptions()),
		Target:  e15SSHTarget(&serverModel, keyPath),
		Timeout: 30 * time.Minute,
	}}, nil
}

// x04cImportSSH adds the upload call of the import engine to the backup
// transport. The REST import routes of this task accept server and S3 sources
// only, so an upload is not expected here.
type x04cImportSSH struct {
	backupops.E18SSHTransport
}

func (t x04cImportSSH) Copy(context.Context, string, string) error {
	return errors.New("Uploads are not supported over this API route yet.")
}

// RunWithInput keeps the S3 credential path of the engine.
func (t x04cImportSSH) RunWithInput(ctx context.Context, lines []string, input string) (string, error) {
	return t.E18SSHTransport.RunWithInput(ctx, lines, input)
}

// x04cImportStorage loads the S3 storage of an import source.
func x04cImportStorage(ctx context.Context, teamID int64, uuid string) (*database.E12bS3Storage, error) {
	storage, err := model.Query[models.S3Storage]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, errors.New("S3 storage was not found or has an invalid bucket.")
	}
	if err != nil {
		return nil, fmt.Errorf("load S3 storage %s: %w", uuid, err)
	}
	if !storage.IsS3() {
		return nil, errors.New("Only S3 storages can be imported over this API route yet.")
	}
	bucket := ""
	if storage.Bucket != nil {
		bucket = *storage.Bucket
	}
	endpoint := ""
	if storage.Endpoint != nil {
		endpoint = *storage.Endpoint
	}
	usePathStyle := storage.UsePathStyleEndpoint

	return &database.E12bS3Storage{
		Name:         storage.Name,
		Type:         string(storage.StorageType()),
		Bucket:       bucket,
		Endpoint:     endpoint,
		Region:       storage.Region,
		Key:          storage.Key.Value,
		Secret:       storage.Secret.Value,
		UsePathStyle: &usePathStyle,
	}, nil
}

// x04cSetStatus updates the import activity row.
func (j X04cDatabaseImport) x04cSetStatus(ctx context.Context, status, message string) {
	row, err := db.Table("activity_log").WhereEq("id", j.ActivityID).First[struct {
		Properties *db.JSON[map[string]any] `db:"properties"`
	}](ctx)
	if err != nil {
		return
	}
	properties := map[string]any{}
	if row.Properties != nil {
		properties = row.Properties.V
	}
	properties["status"] = status
	if message != "" {
		properties["message"] = message
	}
	_, _ = db.Table("activity_log").WhereEq("id", j.ActivityID).Update(ctx, db.Values{
		"properties": &db.JSON[map[string]any]{V: properties},
		"updated_at": date.Now(ctx),
	})
}

// x04cOperationID is the temporary path name of an import.
func x04cOperationID() string {
	return strings.ToLower(str.Random(24))
}
