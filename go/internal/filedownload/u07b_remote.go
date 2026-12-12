package filedownload

// U-07b: the SFTP, FTPS and WebDAV copies of a database backup. A download
// streams the file through Coolify without holding it in memory, and a deleted
// schedule or execution removes the copy, as HasS3Replicas::streamedDownload()
// and deleteBackupsFromFileStorage() do in PHP. The endpoint of a storage is
// typed by a team admin, so every connection goes through the outbound URL
// policy of the instance: the address is checked and pinned, and a redirect is
// never followed.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"app/internal/remotefs"
	"app/internal/secretmanagers"
	"app/models"
)

const (
	u07bConnectTimeout = 15 * time.Second
	// u07bStallTimeout fails a transfer that moves no data for this long.
	u07bStallTimeout = 60 * time.Second
)

// U07bOpenFilesystem opens the filesystem of an SFTP, FTPS or WebDAV storage.
// A test replaces it, so no test opens a connection. The returned function
// closes the connection.
var U07bOpenFilesystem = openRemoteFilesystem

func openRemoteFilesystem(ctx context.Context, storage *models.S3Storage) (remotefs.Filesystem, func(), error) {
	policy := U23StoragePolicy(ctx, storage)
	pin, err := u23CheckEndpoint(ctx, storage, policy)
	if err != nil {
		return nil, nil, fmt.Errorf("Storage settings are not allowed: %w", err)
	}
	address := ""
	if len(pin.Addresses) > 0 {
		address = pin.Addresses[0].String()
	}
	basePath, err := storage.BasePath()
	if err != nil {
		return nil, nil, err
	}
	host := u23EndpointHost(storage)
	port := storage.EndpointPort()
	if port == 0 {
		port = 22
	}

	switch storage.StorageType() {
	case models.BackupStorageSftp:
		hostKey := strings.TrimSpace(u23Text(storage.SftpHostKey))
		if hostKey == "" {
			return nil, nil, errors.New(models.SftpHostKeyMissingMessage)
		}
		options := remotefs.SFTPOptions{
			Host:           host,
			Address:        address,
			Port:           port,
			Username:       storage.Key.Value,
			Password:       storage.Secret.Value,
			PinnedHostKey:  hostKey,
			Root:           basePath,
			ConnectTimeout: u07bConnectTimeout,
			StallTimeout:   u07bStallTimeout,
		}
		privateKey, err := storage.SftpPrivateKey(ctx)
		if err != nil {
			return nil, nil, err
		}
		if privateKey != nil && privateKey.PrivateKey != nil {
			options.PrivateKey = privateKey.PrivateKey.Value
		}
		filesystem := remotefs.NewSFTP(options)

		return filesystem, func() { _ = filesystem.Close() }, nil
	case models.BackupStorageFtps:
		filesystem, err := remotefs.NewFTPS(remotefs.FTPSOptions{
			Host:           host,
			Port:           port,
			Username:       storage.Key.Value,
			Password:       storage.Secret.Value,
			Root:           basePath,
			PinnedIP:       address,
			ConnectTimeout: u07bConnectTimeout,
			RequestTimeout: u07bConnectTimeout,
			StallTimeout:   u07bStallTimeout,
		})
		if err != nil {
			return nil, nil, err
		}

		return filesystem, func() {}, nil
	case models.BackupStorageWebdav:
		baseURL := u23Text(storage.Endpoint)
		if storage.Key.Value != "" {
			if parsed, err := url.Parse(baseURL); err == nil {
				parsed.User = url.UserPassword(storage.Key.Value, storage.Secret.Value)
				baseURL = parsed.String()
			}
		}
		client := guardedHTTPClient(storage, policy, 0)
		filesystem, err := remotefs.NewWebDAV(remotefs.WebDAVOptions{BaseURL: baseURL, Client: client})
		if err != nil {
			return nil, nil, err
		}

		return filesystem, client.CloseIdleConnections, nil
	default:
		return nil, nil, fmt.Errorf("the storage type %q is not served over a file protocol", storage.StorageType())
	}
}

// U07bBackupPath is the path of a backup below the root of a storage: the
// local backup path without the leading slash.
func U07bBackupPath(filename string) string {
	return strings.TrimLeft(strings.TrimSpace(filename), "/")
}

// U07bFile is an open backup copy on an SFTP, FTPS or WebDAV storage.
type U07bFile struct {
	Size int64

	filesystem remotefs.Filesystem
	path       string
	close      func()
}

// U07bOpenBackup finds the copy and reads its size. It returns nil when the
// storage is unreachable or has no such file, so the caller tries the next
// copy, as streamedDownload() returns null.
func U07bOpenBackup(ctx context.Context, storage *models.S3Storage, filename string) *U07bFile {
	key := U07bBackupPath(filename)
	if key == "" {
		return nil
	}
	filesystem, closeFilesystem, err := U07bOpenFilesystem(ctx, storage)
	if err != nil {
		return nil
	}
	entry, err := filesystem.Stat(ctx, key)
	if err != nil || entry == nil || entry.Type != remotefs.EntryFile {
		closeFilesystem()

		return nil
	}
	size := int64(0)
	if entry.Size != nil {
		size = *entry.Size
	} else if size, err = filesystem.Size(ctx, key); err != nil {
		closeFilesystem()

		return nil
	}

	return &U07bFile{Size: size, filesystem: filesystem, path: key, close: closeFilesystem}
}

// Name is the file name of the download.
func (f *U07bFile) Name() string {
	return path.Base(f.path)
}

// WriteTo streams the file to w and stops at the size the storage reported.
func (f *U07bFile) WriteTo(ctx context.Context, w io.Writer) error {
	return f.filesystem.Download(ctx, f.path, w, f.Size)
}

// Close ends the connection.
func (f *U07bFile) Close() {
	f.close()
}

// U07bDeleteBackup removes the copy from a storage. A file that is gone
// already counts as deleted. Empty directories that the delete leaves are
// removed too, up to the root, and a failure there is not an error.
func U07bDeleteBackup(ctx context.Context, storage *models.S3Storage, filename string) error {
	key := U07bBackupPath(filename)
	if key == "" {
		return nil
	}
	filesystem, closeFilesystem, err := U07bOpenFilesystem(ctx, storage)
	if err != nil {
		return err
	}
	defer closeFilesystem()

	if err := filesystem.Delete(ctx, key); err != nil {
		return fmt.Errorf("%s could not be deleted: %w", key, err)
	}
	if directories, ok := filesystem.(remotefs.DeletesEmptyDirectories); ok {
		directory := path.Dir(key)
		for directory != "." && directory != "" && directory != "/" {
			removed, err := directories.DeleteEmptyDirectory(ctx, directory)
			if err != nil || !removed {
				break
			}
			directory = path.Dir(directory)
		}
	}

	return nil
}

// U07bObjects answers the object lookup of a database import from an SFTP,
// FTPS or WebDAV storage. The helper on the database server downloads the
// file, so no download URL exists.
type U07bObjects struct {
	Storage *models.S3Storage
}

func (o U07bObjects) stat(ctx context.Context, key string) (*remotefs.Entry, func(), error) {
	filesystem, closeFilesystem, err := U07bOpenFilesystem(ctx, o.Storage)
	if err != nil {
		return nil, nil, err
	}
	entry, err := filesystem.Stat(ctx, U07bBackupPath(key))
	if err != nil {
		closeFilesystem()

		return nil, nil, err
	}

	return entry, closeFilesystem, nil
}

// Exists reports whether the file is on the storage.
func (o U07bObjects) Exists(ctx context.Context, key string) (bool, error) {
	entry, closeFilesystem, err := o.stat(ctx, key)
	if err != nil {
		return false, err
	}
	defer closeFilesystem()

	return entry != nil && entry.Type == remotefs.EntryFile, nil
}

// Size is the size of the file in bytes.
func (o U07bObjects) Size(ctx context.Context, key string) (int64, error) {
	entry, closeFilesystem, err := o.stat(ctx, key)
	if err != nil {
		return 0, err
	}
	defer closeFilesystem()
	if entry == nil || entry.Type != remotefs.EntryFile {
		return 0, fmt.Errorf("the file %s is not on the storage", key)
	}
	if entry.Size == nil {
		return 0, fmt.Errorf("the storage did not report the size of %s", key)
	}

	return *entry.Size, nil
}

// DownloadURL is not available: only an S3 storage presigns a download.
func (o U07bObjects) DownloadURL(context.Context, string) (string, error) {
	return "", errors.New("this storage does not presign downloads")
}

// U07bHTTPClient is the client of an S3 request that Coolify makes for an
// import: it dials only checked addresses and never follows a redirect.
func U07bHTTPClient(storage *models.S3Storage, policy secretmanagers.URLPolicy, total time.Duration) *http.Client {
	return guardedHTTPClient(storage, policy, total)
}
