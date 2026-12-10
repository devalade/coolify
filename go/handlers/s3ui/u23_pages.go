package s3ui

import (
	"context"
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/remotefs"
	"app/models"
	"app/policies"
)

// u23PrivateKey is a key of the team that an SFTP storage can log in with, with
// the public key to add to authorized_keys.
type u23PrivateKey struct {
	UUID      string `json:"uuid"`
	Name      string `json:"name"`
	PublicKey string `json:"publicKey"`
}

// u23ListItem is one row of the storage list.
type u23ListItem struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Description string `json:"description"`
	TypeLabel   string `json:"typeLabel"`
	IsUsable    bool   `json:"isUsable"`
}

func u23Describe(storage *models.S3Storage) string {
	if storage.Description != nil && *storage.Description != "" {
		return *storage.Description
	}
	if storage.IsS3() {
		return "S3-compatible storage"
	}

	return storage.StorageType().Label() + " storage"
}

// u23PrivateKeys lists the team keys that a storage can use, by name.
func u23PrivateKeys(ctx context.Context, teamID int64) ([]u23PrivateKey, error) {
	keys, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("is_git_related", false).
		OrderBy("name").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the private keys of team %d: %w", teamID, err)
	}
	rows := make([]u23PrivateKey, 0, len(keys))
	for index := range keys {
		rows = append(rows, u23PrivateKey{UUID: keys[index].UUID, Name: keys[index].Name, PublicKey: keys[index].PublicKey()})
	}

	return rows, nil
}

// Index answers GET /storages.
func Index(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u23Authorize(r, policies.ViewAnyS3Storage()); failure != nil {
		return failure
	}

	storages, err := model.Query[models.S3Storage]().WhereEq("team_id", teamID).OrderBy("name").Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the storages of team %d: %w", teamID, err))
	}
	items := make([]u23ListItem, 0, len(storages))
	for index := range storages {
		storage := &storages[index]
		items = append(items, u23ListItem{
			UUID:        storage.UUID,
			Name:        storage.Name,
			Description: u23Describe(storage),
			TypeLabel:   storage.StorageType().Label(),
			IsUsable:    storage.IsUsable,
		})
	}

	canCreate, err := auth.Can(r, policies.CreateS3Storage(teamID))
	if err != nil {
		return web.Fail(err)
	}
	keys := []u23PrivateKey{}
	if canCreate {
		keys, err = u23PrivateKeys(r, teamID)
		if err != nil {
			return web.Fail(err)
		}
	}

	return inertia.Render("Storage/Index", inertia.Props{
		"storages":    items,
		"canCreate":   canCreate,
		"types":       models.BackupStorageTypeOptions(),
		"privateKeys": keys,
	})
}

// U23StorageView is a storage as its settings page shows it. The secret never
// leaves the server: the page only learns that one is saved, and a member who
// may not update the storage sees no credentials at all.
type U23StorageView struct {
	UUID                string      `json:"uuid"`
	Name                string      `json:"name"`
	Description         string      `json:"description"`
	Type                string      `json:"type"`
	TypeLabel           string      `json:"typeLabel"`
	IsS3                bool        `json:"isS3"`
	IsUsable            bool        `json:"isUsable"`
	Endpoint            string      `json:"endpoint"`
	EndpointParts       u23Endpoint `json:"endpointParts"`
	ServerParts         u23Endpoint `json:"serverParts"`
	Bucket              string      `json:"bucket"`
	Region              string      `json:"region"`
	UsePathStyle        bool        `json:"usePathStyleEndpoint"`
	SkipTLSVerification bool        `json:"skipTlsVerification"`
	Key                 string      `json:"key"`
	HasSavedSecret      bool        `json:"hasSavedSecret"`
	CredentialsHidden   bool        `json:"credentialsHidden"`
	SftpAuth            string      `json:"sftpAuth"`
	PrivateKeyUUID      string      `json:"privateKeyUuid"`
	HostKeyFingerprint  *string     `json:"hostKeyFingerprint"`
	CanUpdate           bool        `json:"canUpdate"`
	CanValidate         bool        `json:"canValidate"`
	CanDelete           bool        `json:"canDelete"`
}

func u23View(r *web.Request, storage *models.S3Storage) (U23StorageView, error) {
	canUpdate, err := auth.Can(r, policies.UpdateS3Storage(storage))
	if err != nil {
		return U23StorageView{}, err
	}
	canValidate, err := auth.Can(r, policies.ValidateS3StorageConnection(storage))
	if err != nil {
		return U23StorageView{}, err
	}
	canDelete, err := auth.Can(r, policies.DeleteS3Storage(storage))
	if err != nil {
		return U23StorageView{}, err
	}

	endpoint := u23Text(storage.Endpoint)
	server := models.SplitServerEndpoint(storage.Endpoint)
	view := U23StorageView{
		UUID:                storage.UUID,
		Name:                storage.Name,
		Description:         u23Text(storage.Description),
		Type:                string(storage.StorageType()),
		TypeLabel:           storage.StorageType().Label(),
		IsS3:                storage.IsS3(),
		IsUsable:            storage.IsUsable,
		Endpoint:            endpoint,
		EndpointParts:       u23Split(endpoint),
		ServerParts:         u23Endpoint{Host: server["host"], Port: server["port"], Path: server["path"]},
		Bucket:              u23Text(storage.Bucket),
		Region:              storage.Region,
		UsePathStyle:        storage.UsesPathStyleEndpoint(),
		SkipTLSVerification: storage.SkipTLSVerification,
		SftpAuth:            "password",
		CanUpdate:           canUpdate,
		CanValidate:         canValidate,
		CanDelete:           canDelete,
		CredentialsHidden:   !canUpdate,
	}
	if canUpdate {
		view.Key = storage.Key.Value
		view.HasSavedSecret = storage.Secret.Value != ""
	}
	if storage.PrivateKeyID != nil {
		view.SftpAuth = "key"
		key, err := model.Find[models.PrivateKey](r, *storage.PrivateKeyID)
		if err == nil {
			view.PrivateKeyUUID = key.UUID
		}
	}
	if storage.SftpHostKey != nil && *storage.SftpHostKey != "" {
		fingerprint := remotefs.HostKeyFingerprint(*storage.SftpHostKey)
		view.HostKeyFingerprint = &fingerprint
	}

	return view, nil
}

// Show answers GET /storages/{storage_uuid}.
func Show(r *web.Request) *web.Response { return u23Show(r, "general") }

// Resources answers GET /storages/{storage_uuid}/resources.
func Resources(r *web.Request) *web.Response { return u23Show(r, "resources") }

// Danger answers GET /storages/{storage_uuid}/danger.
func Danger(r *web.Request) *web.Response { return u23Show(r, "danger") }

// u23Show renders one tab of a storage. A member who may not view the storage
// goes back to the list, as Show::mount does.
func u23Show(r *web.Request, tab string) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	storage, failure := u23Find(r, teamID, r.PathValue("storage_uuid"))
	if failure != nil {
		return failure
	}
	allowed, err := auth.Can(r, policies.ViewS3Storage(storage))
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.RedirectRoute("storage.index")
	}

	view, err := u23View(r, storage)
	if err != nil {
		return web.Fail(err)
	}
	props := inertia.Props{"storage": view, "tab": tab}

	switch tab {
	case "general":
		keys := []u23PrivateKey{}
		if storage.StorageType() == models.BackupStorageSftp {
			keys, err = u23PrivateKeys(r, storage.TeamID)
			if err != nil {
				return web.Fail(err)
			}
		}
		props["privateKeys"] = keys
	case "resources":
		resources, err := u23ScheduleRows(r, storage)
		if err != nil {
			return web.Fail(err)
		}
		props["resources"] = resources
	case "danger":
		count, err := u23BackupCount(r, storage.ID)
		if err != nil {
			return web.Fail(err)
		}
		props["backupCount"] = count
	}

	return inertia.Render("Storage/Show", props)
}
