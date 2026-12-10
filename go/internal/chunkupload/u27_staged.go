package chunkupload

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

var safeName = regexp.MustCompile(`\A[a-zA-Z0-9_-]+\z`)

// StagedFile is where a completed upload waits for its import:
// storage/app/upload/{resource uuid}/restore. It is false for a uuid that could
// leave the upload directory.
func StagedFile(appRoot, resourceUUID string) (string, bool) {
	if !safeName.MatchString(resourceUUID) {
		return "", false
	}

	return filepath.Join(appRoot, "upload", resourceUUID, "restore"), true
}

// Stage moves a merged file to its staged place, replacing an earlier upload
// of the same resource, as UploadedFile::move() does.
func Stage(appRoot, resourceUUID, mergedPath string) error {
	target, ok := StagedFile(appRoot, resourceUUID)
	if !ok {
		return fmt.Errorf("the resource uuid %q is not a safe directory name", resourceUUID)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return fmt.Errorf("create the upload directory: %w", err)
	}
	if err := os.Rename(mergedPath, target); err == nil {
		return nil
	}

	// A rename does not cross disks; copy beside the target and rename that.
	source, err := os.Open(mergedPath)
	if err != nil {
		return fmt.Errorf("open the uploaded file: %w", err)
	}
	defer func() { _ = source.Close() }()
	temporary, err := os.CreateTemp(filepath.Dir(target), ".restore-*")
	if err != nil {
		return fmt.Errorf("create the staged file: %w", err)
	}
	defer func() { _ = os.Remove(temporary.Name()) }()
	if _, err := io.Copy(temporary, source); err != nil {
		_ = temporary.Close()

		return fmt.Errorf("copy the uploaded file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close the staged file: %w", err)
	}

	return os.Rename(temporary.Name(), target)
}
