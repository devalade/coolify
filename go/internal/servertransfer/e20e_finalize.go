package servertransfer

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// E20eDestination is the docker destination a resource moves to.
type E20eDestination struct {
	// Type is the PHP morph class of the destination row.
	Type string
	ID   int64
	// ServerID is the server of the destination, which a service stores.
	ServerID int64
}

// E20eFinalizeOptions are the collaborators of the final migration step. Nil
// callbacks skip the work that the port has not reached yet: regenerating the
// container labels and saving the file storage of the resource.
type E20eFinalizeOptions struct {
	// RegenerateLabels rewrites the read-only container labels of an
	// application after it moved. Nil leaves the labels of the old server.
	RegenerateLabels func(ctx context.Context, applicationID int64) error
	// ResaveStorage saves one file storage on its new server. Nil leaves the
	// storage row as it is.
	ResaveStorage func(ctx context.Context, fileVolumeID int64) error
}

// E20eApplyDestination is the last step of a resource migration: it points the
// resource at its new destination after its volume data moved.
func E20eApplyDestination(ctx context.Context, kind string, id int64, destination E20eDestination, options E20eFinalizeOptions) error {
	if kind == "service" {
		if err := e20eMoveService(ctx, id, destination, options); err != nil {
			return err
		}

		return nil
	}
	table := e20eResourceTable(kind)
	if table == "" {
		return fmt.Errorf("migrate resource %d: unknown kind %q", id, kind)
	}

	values := db.Values{
		"destination_id":   destination.ID,
		"destination_type": destination.Type,
		"status":           "exited",
	}
	// The application table has no started_at; the database tables do.
	if kind != "application" {
		values["started_at"] = nil
	}
	if _, err := db.Table(table).Where("id", "=", id).Update(ctx, values); err != nil {
		return fmt.Errorf("move %s %d to destination %d: %w", kind, id, destination.ID, err)
	}

	if kind == "application" {
		// The added networks belong to the old server.
		if _, err := db.Table("additional_destinations").Where("application_id", "=", id).Delete(ctx); err != nil {
			return fmt.Errorf("detach the added networks of application %d: %w", id, err)
		}
		if options.RegenerateLabels != nil {
			if err := options.RegenerateLabels(ctx, id); err != nil {
				return err
			}
		}
	}

	return e20eResaveFileStorages(ctx, e20eFileStorageOwnersOf(kind, id), options)
}

func e20eMoveService(ctx context.Context, id int64, destination E20eDestination, options E20eFinalizeOptions) error {
	values := db.Values{
		"destination_id":   destination.ID,
		"destination_type": destination.Type,
		"server_id":        destination.ServerID,
	}
	if _, err := db.Table("services").Where("id", "=", id).Update(ctx, values); err != nil {
		return fmt.Errorf("move service %d to destination %d: %w", id, destination.ID, err)
	}

	// Service status is computed from its child containers, so only the
	// children change.
	for _, table := range []string{"service_applications", "service_databases"} {
		if _, err := db.Table(table).Where("service_id", "=", id).Update(ctx, db.Values{"status": "exited"}); err != nil {
			return fmt.Errorf("stop the children of service %d: %w", id, err)
		}
	}

	owners, err := e20eServiceFileStorageOwners(ctx, id)
	if err != nil {
		return err
	}

	return e20eResaveFileStorages(ctx, owners, options)
}

// e20eFileStorageOwner is the morph reference whose file storages move with the
// resource.
type e20eFileStorageOwner struct {
	morph string
	id    int64
}

func e20eFileStorageOwnersOf(kind string, id int64) []e20eFileStorageOwner {
	morph := e20eDatabaseMorph(kind)
	switch kind {
	case "application":
		morph = models.ApplicationMorphName
	case "service":
		morph = models.ServiceMorphName
	}
	if morph == "" {
		return nil
	}

	return []e20eFileStorageOwner{{morph: morph, id: id}}
}

func e20eServiceFileStorageOwners(ctx context.Context, serviceID int64) ([]e20eFileStorageOwner, error) {
	owners := make([]e20eFileStorageOwner, 0)
	applications, err := model.Query[models.ServiceApplication]().WhereEq("service_id", serviceID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the applications of service %d: %w", serviceID, err)
	}
	for index := range applications {
		owners = append(owners, e20eFileStorageOwner{applications[index].MorphName(), applications[index].ID})
	}
	databases, err := model.Query[models.ServiceDatabase]().WhereEq("service_id", serviceID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the databases of service %d: %w", serviceID, err)
	}
	for index := range databases {
		owners = append(owners, e20eFileStorageOwner{databases[index].MorphName(), databases[index].ID})
	}

	return owners, nil
}

func e20eResaveFileStorages(ctx context.Context, owners []e20eFileStorageOwner, options E20eFinalizeOptions) error {
	if options.ResaveStorage == nil {
		return nil
	}
	for _, owner := range owners {
		storages, err := model.Query[models.LocalFileVolume]().
			WhereEq("resource_type", owner.morph).
			WhereEq("resource_id", owner.id).
			OrderBy("id").
			Get(ctx)
		if err != nil {
			return fmt.Errorf("load the file storages of %s %d: %w", owner.morph, owner.id, err)
		}
		for index := range storages {
			storage := &storages[index]
			if storage.IsHostFile {
				continue
			}
			if err := options.ResaveStorage(ctx, storage.ID); err != nil {
				return err
			}
		}
	}

	return nil
}
