package remotefs

import (
	"context"
	"io"
	"time"
)

// EntryType is what a path on a storage is.
type EntryType string

const (
	EntryFile      EntryType = "file"
	EntryDirectory EntryType = "directory"
	EntryOther     EntryType = "other"
)

// Entry is a file or a directory of a storage. Size, Modified, and MimeType
// are empty when the protocol does not return them.
type Entry struct {
	Path     string
	Type     EntryType
	Size     *int64
	Modified *time.Time
	MimeType string
}

// Filesystem is the part of a backup storage that Coolify uses. Paths are
// relative to the root of the storage and use "/".
type Filesystem interface {
	// Stat returns nil when the path does not exist.
	Stat(ctx context.Context, path string) (*Entry, error)
	// List returns the entries of a directory. A directory that does not
	// exist yet has no entries.
	List(ctx context.Context, path string, deep bool) ([]Entry, error)
	Read(ctx context.Context, path string) ([]byte, error)
	// Download writes the file to dst and stops at maxBytes. A maxBytes of
	// zero or less reads the whole file.
	Download(ctx context.Context, path string, dst io.Writer, maxBytes int64) error
	Write(ctx context.Context, path string, contents []byte) error
	WriteStream(ctx context.Context, path string, src io.Reader) error
	// Delete removes a file. A file that is gone already counts as deleted.
	Delete(ctx context.Context, path string) error
	// DeleteDirectory removes a directory with its content.
	DeleteDirectory(ctx context.Context, path string) error
	CreateDirectory(ctx context.Context, path string) error
	// Move renames a file and replaces the destination.
	Move(ctx context.Context, source, destination string) error
	Copy(ctx context.Context, source, destination string) error
	LastModified(ctx context.Context, path string) (time.Time, error)
	Size(ctx context.Context, path string) (int64, error)
	MimeType(ctx context.Context, path string) (string, error)
}

// DeletesEmptyDirectories is a storage that deletes a directory only when it is
// empty, in one request, so a file that another upload writes at the same time
// is never deleted.
type DeletesEmptyDirectories interface {
	Filesystem
	// DeleteEmptyDirectory returns false when the directory is not empty or
	// could not be deleted.
	DeleteEmptyDirectory(ctx context.Context, path string) (bool, error)
}

var (
	_ Filesystem              = (*SFTP)(nil)
	_ DeletesEmptyDirectories = (*SFTP)(nil)
	_ Filesystem              = (*FTPS)(nil)
	_ DeletesEmptyDirectories = (*FTPS)(nil)
	_ Filesystem              = (*WebDAV)(nil)
)
