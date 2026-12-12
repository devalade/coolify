package database

// U-07b: the storage of a database import. The form and the REST routes give a
// storage uuid or id; the storage must belong to the team and be usable, and its
// endpoint goes through the outbound URL policy of the instance before the
// helper on the database server or Coolify reaches it.

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/filedownload"
	"app/models"
)

// U07bImportStorageMissing is the refusal for a storage that the team does not
// have, that is not usable, or that has no valid bucket.
const U07bImportStorageMissing = "S3 storage was not found or has an invalid bucket."

// U07bFindImportStorage loads the usable storage of the team that a source
// names by uuid or by numeric id, as StartDatabaseImport does.
func U07bFindImportStorage(ctx context.Context, teamID int64, reference string) (*models.S3Storage, error) {
	reference = strings.TrimSpace(reference)
	query := func() *model.Builder[models.S3Storage] {
		return model.Query[models.S3Storage]().WhereEq("team_id", teamID).WhereEq("is_usable", true)
	}
	storage, err := query().WhereEq("uuid", reference).First(ctx)
	if db.IsNotFound(err) {
		if id, parseErr := strconv.ParseInt(reference, 10, 64); parseErr == nil && id > 0 {
			storage, err = query().WhereEq("id", id).First(ctx)
		}
	}
	if db.IsNotFound(err) {
		return nil, NewImportError(U07bImportStorageMissing, 422)
	}
	if err != nil {
		return nil, fmt.Errorf("load the import storage %s: %w", reference, err)
	}
	if storage.IsS3() && !e12bValidS3BucketName(u07bText(storage.Bucket)) {
		return nil, NewImportError(U07bImportStorageMissing, 422)
	}

	return &storage, nil
}

// U07bPrepareImportStorage builds what the import engine needs from a storage:
// the credentials and pinned addresses for the helper, and the object lookup
// that Coolify itself runs over a checked connection. An endpoint that the
// policy refuses is an import error, and nothing is sent to it.
func U07bPrepareImportStorage(ctx context.Context, storage *models.S3Storage) (*E12bS3Storage, E12bS3Objects, error) {
	policy := filedownload.U23StoragePolicy(ctx, storage)
	pin, err := filedownload.U23CheckEndpoint(ctx, storage)
	if err != nil {
		return nil, nil, NewImportError("The storage endpoint is not allowed: "+err.Error(), 422)
	}

	usePathStyle := storage.UsePathStyleEndpoint
	prepared := &E12bS3Storage{
		Name:                storage.Name,
		Type:                string(storage.StorageType()),
		Bucket:              u07bText(storage.Bucket),
		Endpoint:            strings.TrimSpace(u07bText(storage.Endpoint)),
		Region:              storage.Region,
		Key:                 storage.Key.Value,
		Secret:              storage.Secret.Value,
		SkipTLSVerification: storage.SkipTLSVerification,
		UsePathStyle:        &usePathStyle,
		ResolveEntries:      u07bResolveEntries(u07bEndpoint(storage), pin.Addresses),
	}
	if !storage.IsS3() {
		if storage.StorageType() == models.BackupStorageSftp {
			hostKey := strings.TrimSpace(u07bText(storage.SftpHostKey))
			if hostKey == "" {
				return nil, nil, NewImportError(models.SftpHostKeyMissingMessage, 422)
			}
			prepared.HostKey = &hostKey
			privateKey, err := storage.SftpPrivateKey(ctx)
			if err != nil {
				return nil, nil, err
			}
			if privateKey != nil && privateKey.PrivateKey != nil {
				pem := privateKey.PrivateKey.Value
				prepared.PrivateKeyPEM = &pem
			}
		}

		return prepared, filedownload.U07bObjects{Storage: storage}, nil
	}

	client := filedownload.U07bHTTPClient(storage, policy, E12bS3ImportHTTPSizeTimeout)
	objects, err := E12bNewS3Objects(*prepared, time.Now().UTC(), client)
	if err != nil {
		return nil, nil, err
	}

	return prepared, objects, nil
}

func u07bEndpoint(storage *models.S3Storage) *url.URL {
	parsed, err := url.Parse(strings.TrimSpace(u07bText(storage.Endpoint)))
	if err != nil {
		return &url.URL{}
	}

	return parsed
}

// u07bResolveEntries are the "host:port=ip" pins of mc --resolve, IPv4 first.
// An endpoint that names an address needs none.
func u07bResolveEntries(endpoint *url.URL, addresses []netip.Addr) []string {
	host := strings.Trim(endpoint.Hostname(), "[]")
	if host == "" || len(addresses) == 0 {
		return nil
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return nil
	}
	port := endpoint.Port()
	if port == "" {
		port = "443"
		if endpoint.Scheme == "http" {
			port = "80"
		}
	}
	sorted := slices.Clone(addresses)
	slices.SortStableFunc(sorted, func(a, b netip.Addr) int {
		switch {
		case a.Is4() == b.Is4():
			return 0
		case a.Is4():
			return -1
		default:
			return 1
		}
	})
	entries := make([]string, 0, len(sorted))
	for _, address := range sorted {
		entries = append(entries, host+":"+port+"="+address.String())
	}

	return entries
}

func u07bText(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// U07bCheckImportFile is checkS3File(): the path is safe and one of the
// database's own backups, and the file is on the storage within the size
// limit. It returns the size in bytes.
func U07bCheckImportFile(ctx context.Context, resource ImportResource, path string, teamID int64, allowAnyPath bool, objects E12bS3Objects) (int64, error) {
	key := strings.TrimLeft(path, "/")
	if err := e12bAssertS3Path(key); err != nil {
		return 0, err
	}
	if !allowAnyPath && !e12bAllowsSourcePath(resource, key, teamID) {
		return 0, NewImportError(DatabaseImportOwnBackupsOnly, 403)
	}
	exists, err := objects.Exists(ctx, key)
	if err != nil {
		return 0, fmt.Errorf("read the backup %s: %w", key, err)
	}
	if !exists {
		return 0, NewImportError("File not found in the storage. Please check the path.", 422)
	}
	size, err := objects.Size(ctx, key)
	if err != nil {
		return 0, fmt.Errorf("read the size of the backup %s: %w", key, err)
	}
	if size > DatabaseImportMaxBytes {
		return 0, NewImportError("The S3 backup was not found or exceeds the 10 GiB limit.", 422)
	}

	return size, nil
}
