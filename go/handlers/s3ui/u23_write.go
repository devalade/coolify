package s3ui

import (
	"context"
	"errors"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

// u23ConnectionError is a failed connection test, which the handlers show as a
// message and not as a server error.
type u23ConnectionError struct{ cause error }

func (e *u23ConnectionError) Error() string { return e.cause.Error() }

func (e *u23ConnectionError) Unwrap() error { return e.cause }

func u23Connect(ctx context.Context, storage *models.S3Storage) error {
	if err := U23ConnectionTest(ctx, storage); err != nil {
		return &u23ConnectionError{cause: err}
	}

	return nil
}

// Store answers POST /storages. The new storage is saved only when its
// connection test passes.
func Store(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u23Authorize(r, policies.CreateS3Storage(teamID)); failure != nil {
		return failure
	}
	form, err := r.Validate[U23StorageForm]()
	if err != nil {
		return web.Fail(err)
	}
	storageType, known := u23StorageType(form.Type)
	if !known {
		return web.Invalid("type", "The selected Type is invalid.")
	}
	resolved, invalid, err := u23Resolve(r, teamID, &form, storageType, nil)
	if err != nil {
		return web.Fail(err)
	}
	if invalid != nil {
		return invalid
	}

	storage := resolved.storage(teamID)
	err = db.Transaction(r, func(ctx context.Context) error {
		if err := model.Create(ctx, &storage); err != nil {
			return fmt.Errorf("create a storage in team %d: %w", teamID, err)
		}

		return u23Connect(ctx, &storage)
	})
	var connectionErr *u23ConnectionError
	if errors.As(err, &connectionErr) {
		u23Toast(r, u23ToastError, "Failed to create storage. "+connectionErr.Error())

		return web.Back()
	}
	if err != nil {
		return web.Fail(err)
	}

	return web.Redirect("/storages/" + storage.UUID)
}

// Update answers PATCH /storages/{storage_uuid}. The changes are saved only
// when the connection test passes with them.
func Update(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	storage, failure := u23Find(r, teamID, r.PathValue("storage_uuid"))
	if failure != nil {
		return failure
	}
	if failure := u23Authorize(r, policies.UpdateS3Storage(storage)); failure != nil {
		return failure
	}
	form, err := r.Validate[U23StorageForm]()
	if err != nil {
		return web.Fail(err)
	}
	resolved, invalid, err := u23Resolve(r, teamID, &form, storage.StorageType(), storage)
	if err != nil {
		return web.Fail(err)
	}
	if invalid != nil {
		return invalid
	}

	err = db.Transaction(r, func(ctx context.Context) error {
		if err := model.Update(ctx, storage, resolved.values()); err != nil {
			return fmt.Errorf("update storage %s: %w", storage.UUID, err)
		}
		if err := u23Connect(ctx, storage); err != nil {
			return err
		}

		return model.Update(ctx, storage, db.Values{"is_usable": true, "unusable_email_sent": false})
	})
	var connectionErr *u23ConnectionError
	if errors.As(err, &connectionErr) {
		u23Toast(r, u23ToastError, connectionErr.Error())

		return web.Back()
	}
	if err != nil {
		return web.Fail(err)
	}
	u23Toast(r, u23ToastSuccess, "Storage settings updated and connection verified.")

	return web.Back()
}

// Test answers POST /storages/{storage_uuid}/test. It tests the values of the
// form and saves only whether the storage is usable.
func Test(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	storage, failure := u23Find(r, teamID, r.PathValue("storage_uuid"))
	if failure != nil {
		return failure
	}
	if failure := u23Authorize(r, policies.ValidateS3StorageConnection(storage)); failure != nil {
		return failure
	}
	form, err := r.Validate[U23StorageForm]()
	if err != nil {
		return web.Fail(err)
	}
	resolved, invalid, err := u23Resolve(r, teamID, &form, storage.StorageType(), storage)
	if err != nil {
		return web.Fail(err)
	}
	if invalid != nil {
		return invalid
	}

	candidate := *storage
	resolved.applyTo(&candidate)
	if u23Text(candidate.Endpoint) != u23Text(storage.Endpoint) {
		// A test of another endpoint never saves the host key it sees: a
		// storage without an ID is only tested.
		candidate.ID = 0
	}
	testErr := u23Connect(r, &candidate)

	values := db.Values{"is_usable": testErr == nil}
	if testErr == nil {
		values["unusable_email_sent"] = false
	}
	if err := model.Update(r, storage, values); err != nil {
		return web.Fail(fmt.Errorf("save the connection test of storage %s: %w", storage.UUID, err))
	}
	if testErr != nil {
		u23Toast(r, u23ToastError, "Failed to test connection. "+testErr.Error())

		return web.Back()
	}
	message := "Connection is working. Tested by listing the backup directory."
	if storage.IsS3() {
		message = "Connection is working. Tested with \"ListObjectsV2\" action."
	}
	u23Toast(r, u23ToastSuccess, message)

	return web.Back()
}

// applyTo gives a copy of the storage the values of the form, as
// Form::testConnection builds the storage that it tests.
func (r *u23Resolved) applyTo(storage *models.S3Storage) {
	oldServer := models.SplitServerEndpoint(storage.Endpoint)
	endpoint := r.endpoint
	storage.Endpoint = &endpoint
	newServer := models.SplitServerEndpoint(storage.Endpoint)
	if oldServer["host"] != newServer["host"] || oldServer["port"] != newServer["port"] {
		storage.SftpHostKey = nil
	}
	storage.Name = r.name
	storage.Description = r.description
	storage.Key.Value = r.key
	storage.Secret.Value = r.secret
	storage.PrivateKeyID = r.privateKeyID
	if r.storageType == models.BackupStorageS3 {
		bucket := r.bucket
		storage.Bucket = &bucket
		storage.Region = r.region
		storage.UsePathStyleEndpoint = r.usePathStyle
		storage.SkipTLSVerification = r.skipTLS
	}
}

// ResetHostKey answers POST /storages/{storage_uuid}/reset-host-key. It
// removes the saved SFTP host key, so the next connection test saves the key
// that the server presents.
func ResetHostKey(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	storage, failure := u23Find(r, teamID, r.PathValue("storage_uuid"))
	if failure != nil {
		return failure
	}
	if failure := u23Authorize(r, policies.UpdateS3Storage(storage)); failure != nil {
		return failure
	}
	if err := model.Update(r, storage, db.Values{"sftp_host_key": nil, "is_usable": false}); err != nil {
		return web.Fail(fmt.Errorf("remove the host key of storage %s: %w", storage.UUID, err))
	}
	u23Toast(r, u23ToastSuccess, "Host key removed. Validate the connection to save the current host key of the server.")

	return web.Back()
}

// Destroy answers DELETE /storages/{storage_uuid}.
func Destroy(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	storage, failure := u23Find(r, teamID, r.PathValue("storage_uuid"))
	if failure != nil {
		return failure
	}
	if failure := u23Authorize(r, policies.DeleteS3Storage(storage)); failure != nil {
		return failure
	}
	if err := model.Delete(r, storage); err != nil {
		return web.Fail(fmt.Errorf("delete storage %s: %w", storage.UUID, err))
	}

	return web.RedirectRoute("storage.index")
}
