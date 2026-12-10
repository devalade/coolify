// Package chunkupload receives a file that a browser sends in chunks, as
// Pion\Laravel\ChunkUpload does for the PHP application: every chunk is kept as
// a part file, and the request that completes the set merges the parts in
// order. Unlike the PHP package, the directory of an upload is named by a hash
// of its owner, so no client value ever reaches a path, and one owner cannot
// reach the parts of another.
package chunkupload

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	partSuffix = ".part"
	totalFile  = "total"
	mergedFile = "merged.tmp"
	tempPrefix = "chunk-"
)

var (
	// ErrInvalidChunk means the index or the chunk count is out of range, or
	// the chunk count differs from the one the first chunk announced.
	ErrInvalidChunk = errors.New("the chunk index or count is not valid")
	// ErrChunkTooLarge means one chunk is over the chunk limit.
	ErrChunkTooLarge = errors.New("the chunk is too large")
	// ErrUploadTooLarge means the upload is over the total limit.
	ErrUploadTooLarge = errors.New("the upload is too large")
)

// Limits bound what one upload may use on the disk.
type Limits struct {
	// MaxChunkBytes is the largest single chunk.
	MaxChunkBytes int64
	// MaxTotalBytes is the largest sum of all chunks of one upload.
	MaxTotalBytes int64
	// MaxChunks is the largest chunk count of one upload.
	MaxChunks int
}

// Upload identifies one upload. The three values are only hashed, never used
// as a path, so any bytes are safe in them.
type Upload struct {
	// Owner is the scope of the upload: who sends it and for what.
	Owner string
	// ID is the identifier that the browser chose for the file.
	ID string
	// Name is the file name that the browser sent.
	Name string
}

// directory is the name of the upload directory.
func (u Upload) directory() string {
	hash := sha256.New()
	for _, value := range []string{u.Owner, u.ID, u.Name} {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(value)))
		_, _ = hash.Write(length[:])
		_, _ = io.WriteString(hash, value)
	}

	return hex.EncodeToString(hash.Sum(nil))
}

// Result says what a received chunk did.
type Result struct {
	// Finished is true when this chunk completed the upload and Complete ran.
	Finished bool
	// Gone is true when the upload completed or was cleared while this chunk
	// was in flight. The chunk was dropped.
	Gone bool
	// Received is the number of distinct chunks that are stored now.
	Received int
	// Total is the announced chunk count.
	Total int
}

// Percent is the share of the chunks that arrived, rounded down.
func (r Result) Percent() int {
	if r.Total <= 0 {
		return 0
	}
	if r.Finished {
		return 100
	}

	return r.Received * 100 / r.Total
}

// Store keeps the chunks of unfinished uploads below Root.
type Store struct {
	Root string
}

var locks = struct {
	sync.Mutex
	entries map[string]*lockEntry
}{entries: map[string]*lockEntry{}}

type lockEntry struct {
	sync.Mutex
	references int
}

// lock serializes the work on one upload directory, within this process.
func lock(directory string) func() {
	locks.Lock()
	entry := locks.entries[directory]
	if entry == nil {
		entry = &lockEntry{}
		locks.entries[directory] = entry
	}
	entry.references++
	locks.Unlock()

	entry.Lock()

	return func() {
		entry.Unlock()
		locks.Lock()
		entry.references--
		if entry.references == 0 {
			delete(locks.entries, directory)
		}
		locks.Unlock()
	}
}

// Receive stores chunk number index (counted from zero) of total. The body is
// read once and never held in memory. When the chunk completes the set, the
// parts are merged into one file and complete runs with its path and size; the
// upload directory is removed afterwards, whether complete succeeded or not,
// so a failed upload leaves nothing behind. complete must move the file away
// if it wants to keep it.
func (s *Store) Receive(upload Upload, index, total int, body io.Reader, limits Limits, complete func(path string, size int64) error) (Result, error) {
	if total < 1 || total > limits.MaxChunks || index < 0 || index >= total {
		return Result{}, ErrInvalidChunk
	}

	directory := filepath.Join(s.Root, upload.directory())
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return Result{}, fmt.Errorf("create the upload directory: %w", err)
	}

	temporary, err := os.CreateTemp(directory, tempPrefix+"*.tmp")
	if err != nil {
		return Result{Total: total}, fmt.Errorf("create the chunk file: %w", err)
	}
	written, copyErr := io.Copy(temporary, io.LimitReader(body, limits.MaxChunkBytes+1))
	closeErr := temporary.Close()
	if copyErr != nil || closeErr != nil || written > limits.MaxChunkBytes {
		_ = os.Remove(temporary.Name())
		switch {
		case written > limits.MaxChunkBytes:
			return Result{}, ErrChunkTooLarge
		case copyErr != nil:
			return Result{}, fmt.Errorf("write the chunk: %w", copyErr)
		default:
			return Result{}, fmt.Errorf("write the chunk: %w", closeErr)
		}
	}

	unlock := lock(directory)
	defer unlock()

	if _, err := os.Stat(directory); err != nil {
		_ = os.Remove(temporary.Name())
		if errors.Is(err, os.ErrNotExist) {
			return Result{Gone: true, Total: total}, nil
		}

		return Result{}, fmt.Errorf("check the upload directory: %w", err)
	}

	if err := agreeOnTotal(directory, total); err != nil {
		_ = os.Remove(temporary.Name())

		return Result{}, err
	}

	partPath := filepath.Join(directory, strconv.Itoa(index)+partSuffix)
	stored, err := storedBytes(directory, partPath)
	if err != nil {
		_ = os.Remove(temporary.Name())

		return Result{}, err
	}
	if stored+written > limits.MaxTotalBytes {
		_ = os.Remove(temporary.Name())

		return Result{}, ErrUploadTooLarge
	}
	if err := os.Rename(temporary.Name(), partPath); err != nil {
		_ = os.Remove(temporary.Name())

		return Result{}, fmt.Errorf("store the chunk: %w", err)
	}

	present := countParts(directory, total)
	result := Result{Received: present, Total: total}
	if present < total {
		return result, nil
	}

	size, mergeErr := merge(directory, total)
	if mergeErr != nil {
		_ = os.RemoveAll(directory)

		return result, mergeErr
	}
	err = complete(filepath.Join(directory, mergedFile), size)
	if removeErr := os.RemoveAll(directory); err == nil && removeErr != nil {
		err = fmt.Errorf("remove the upload directory: %w", removeErr)
	}
	result.Finished = true

	return result, err
}

// agreeOnTotal records the announced chunk count with the first chunk and
// refuses a later chunk that announces another one.
func agreeOnTotal(directory string, total int) error {
	path := filepath.Join(directory, totalFile)
	contents, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(path, []byte(strconv.Itoa(total)), 0o600); err != nil {
			return fmt.Errorf("record the chunk count: %w", err)
		}

		return nil
	}
	if err != nil {
		return fmt.Errorf("read the chunk count: %w", err)
	}
	announced, err := strconv.Atoi(strings.TrimSpace(string(contents)))
	if err != nil || announced != total {
		return ErrInvalidChunk
	}

	return nil
}

// storedBytes is the size of all stored parts except the one at replacing,
// which the new chunk takes the place of.
func storedBytes(directory, replacing string) (int64, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return 0, fmt.Errorf("list the chunks: %w", err)
	}
	var sum int64
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), partSuffix) || filepath.Join(directory, entry.Name()) == replacing {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}

			return 0, fmt.Errorf("read the size of a chunk: %w", err)
		}
		sum += info.Size()
	}

	return sum, nil
}

func countParts(directory string, total int) int {
	present := 0
	for index := range total {
		if info, err := os.Stat(filepath.Join(directory, strconv.Itoa(index)+partSuffix)); err == nil && info.Mode().IsRegular() {
			present++
		}
	}

	return present
}

// merge joins the parts in index order into the merged file and removes each
// part once it is copied, so the disk holds the upload about once.
func merge(directory string, total int) (int64, error) {
	target, err := os.OpenFile(filepath.Join(directory, mergedFile), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, fmt.Errorf("create the merged file: %w", err)
	}
	var size int64
	for index := range total {
		partPath := filepath.Join(directory, strconv.Itoa(index)+partSuffix)
		part, err := os.Open(partPath)
		if err != nil {
			_ = target.Close()

			return 0, fmt.Errorf("open chunk %d: %w", index, err)
		}
		copied, err := io.Copy(target, part)
		_ = part.Close()
		if err != nil {
			_ = target.Close()

			return 0, fmt.Errorf("merge chunk %d: %w", index, err)
		}
		size += copied
		_ = os.Remove(partPath)
	}
	if err := target.Close(); err != nil {
		return 0, fmt.Errorf("close the merged file: %w", err)
	}

	return size, nil
}

// Clear removes the uploads that no chunk reached for the given age, as
// uploads:clear does with its "-1 HOURS" cutoff. It returns how many it removed.
func (s *Store) Clear(now time.Time, age time.Duration) (int, error) {
	entries, err := os.ReadDir(s.Root)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("list the uploads: %w", err)
	}

	removed := 0
	cutoff := now.Add(-age)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		directory := filepath.Join(s.Root, entry.Name())
		unlock := lock(directory)
		old, err := isOld(directory, cutoff)
		if err == nil && old {
			err = os.RemoveAll(directory)
			if err == nil {
				removed++
			}
		}
		unlock()
		if err != nil {
			return removed, fmt.Errorf("clear %s: %w", entry.Name(), err)
		}
	}

	return removed, nil
}

// isOld reports whether nothing in the directory, nor the directory itself,
// changed after the cutoff.
func isOld(directory string, cutoff time.Time) (bool, error) {
	info, err := os.Stat(directory)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}

		return false, err
	}
	if info.ModTime().After(cutoff) {
		return false, nil
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		entryInfo, err := entry.Info()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}

			return false, err
		}
		if entryInfo.ModTime().After(cutoff) {
			return false, nil
		}
	}

	return true, nil
}
