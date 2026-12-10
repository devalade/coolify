package chunkupload

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var testLimits = Limits{MaxChunkBytes: 16, MaxTotalBytes: 40, MaxChunks: 8}

func receive(t *testing.T, store *Store, upload Upload, index, total int, data string) (Result, string, error) {
	t.Helper()

	merged := ""
	result, err := store.Receive(upload, index, total, strings.NewReader(data), testLimits, func(path string, size int64) error {
		contents, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if int64(len(contents)) != size {
			t.Fatalf("size = %d, file has %d bytes", size, len(contents))
		}
		merged = string(contents)

		return nil
	})

	return result, merged, err
}

func TestChunksAreMergedInOrderAndTheDirectoryIsRemoved(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	upload := Upload{Owner: "user-1", ID: "abc", Name: "backup.sql"}

	for _, step := range []struct {
		index int
		data  string
	}{{2, "cc"}, {0, "aa"}, {1, "bb"}} {
		result, merged, err := receive(t, store, upload, step.index, 3, step.data)
		if err != nil {
			t.Fatalf("chunk %d: %v", step.index, err)
		}
		if step.index == 1 {
			if !result.Finished || merged != "aabbcc" || result.Percent() != 100 {
				t.Fatalf("last chunk: finished %v, merged %q", result.Finished, merged)
			}
		} else if result.Finished {
			t.Fatalf("chunk %d finished the upload early", step.index)
		}
	}

	entries, _ := os.ReadDir(store.Root)
	if len(entries) != 0 {
		t.Fatalf("the store still holds %d entries after completion", len(entries))
	}
}

func TestAResentChunkReplacesTheEarlierOne(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	upload := Upload{Owner: "user-1", ID: "abc", Name: "backup.sql"}

	if _, _, err := receive(t, store, upload, 0, 2, "xx"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := receive(t, store, upload, 0, 2, "aa"); err != nil {
		t.Fatal(err)
	}
	result, merged, err := receive(t, store, upload, 1, 2, "bb")
	if err != nil || !result.Finished || merged != "aabb" {
		t.Fatalf("merged %q, finished %v, err %v", merged, result.Finished, err)
	}
}

func TestChunkNumbersAreValidated(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	upload := Upload{Owner: "user-1", ID: "abc", Name: "backup.sql"}

	for _, test := range []struct{ index, total int }{{-1, 2}, {2, 2}, {0, 0}, {0, 9}, {5, 3}} {
		if _, _, err := receive(t, store, upload, test.index, test.total, "a"); !errors.Is(err, ErrInvalidChunk) {
			t.Fatalf("index %d of %d: err = %v, want ErrInvalidChunk", test.index, test.total, err)
		}
	}

	if _, _, err := receive(t, store, upload, 0, 3, "a"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := receive(t, store, upload, 1, 4, "a"); !errors.Is(err, ErrInvalidChunk) {
		t.Fatalf("a changed chunk count: err = %v, want ErrInvalidChunk", err)
	}
}

func TestChunkAndTotalSizeAreLimited(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	upload := Upload{Owner: "user-1", ID: "abc", Name: "backup.sql"}

	if _, _, err := receive(t, store, upload, 0, 5, strings.Repeat("a", 17)); !errors.Is(err, ErrChunkTooLarge) {
		t.Fatalf("a long chunk: err = %v, want ErrChunkTooLarge", err)
	}
	for index := range 2 {
		if _, _, err := receive(t, store, upload, index, 5, strings.Repeat("a", 16)); err != nil {
			t.Fatalf("chunk %d: %v", index, err)
		}
	}
	if _, _, err := receive(t, store, upload, 2, 5, strings.Repeat("a", 16)); !errors.Is(err, ErrUploadTooLarge) {
		t.Fatalf("over the total: err = %v, want ErrUploadTooLarge", err)
	}
	// The refused chunk leaves no file behind.
	var files int
	_ = filepath.WalkDir(store.Root, func(path string, entry os.DirEntry, _ error) error {
		if !entry.IsDir() && strings.HasSuffix(path, ".tmp") && entry.Name() != mergedFile {
			files++
		}
		return nil
	})
	if files != 0 {
		t.Fatalf("%d temporary chunk files remain", files)
	}
}

func TestOwnersCannotReachEachOthersChunks(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	jane := Upload{Owner: "user-1", ID: "abc", Name: "backup.sql"}
	other := Upload{Owner: "user-2", ID: "abc", Name: "backup.sql"}

	if _, _, err := receive(t, store, jane, 0, 2, "aa"); err != nil {
		t.Fatal(err)
	}
	result, _, err := receive(t, store, other, 1, 2, "zz")
	if err != nil || result.Finished || result.Received != 1 {
		t.Fatalf("another owner finished or joined the upload: %+v %v", result, err)
	}
	result, merged, err := receive(t, store, jane, 1, 2, "bb")
	if err != nil || !result.Finished || merged != "aabb" {
		t.Fatalf("merged %q, finished %v, err %v", merged, result.Finished, err)
	}
}

func TestClientValuesNeverReachAPath(t *testing.T) {
	root := t.TempDir()
	store := &Store{Root: filepath.Join(root, "chunks")}
	upload := Upload{Owner: "../../owner", ID: "../../../etc/passwd", Name: "../../../evil.sql"}

	if _, _, err := receive(t, store, upload, 0, 2, "aa"); err != nil {
		t.Fatal(err)
	}
	err := filepath.WalkDir(root, func(path string, _ os.DirEntry, _ error) error {
		if strings.Contains(path, "..") || strings.Contains(path, "etc") || strings.Contains(path, "evil") {
			t.Fatalf("a client value reached the path %s", path)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "evil.sql")); err == nil {
		t.Fatal("a file was written outside the store")
	}
}

func TestAFailedCompletionLeavesNothing(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	upload := Upload{Owner: "user-1", ID: "abc", Name: "backup.sql"}
	refusal := errors.New("refused")

	if _, _, err := receive(t, store, upload, 0, 2, "aa"); err != nil {
		t.Fatal(err)
	}
	result, err := store.Receive(upload, 1, 2, strings.NewReader("bb"), testLimits, func(string, int64) error { return refusal })
	if !errors.Is(err, refusal) || !result.Finished {
		t.Fatalf("result %+v, err %v", result, err)
	}
	entries, _ := os.ReadDir(store.Root)
	if len(entries) != 0 {
		t.Fatalf("the store holds %d entries after a refused upload", len(entries))
	}
}

func TestConcurrentChunksFinishTheUploadOnce(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	upload := Upload{Owner: "user-1", ID: "abc", Name: "backup.sql"}
	limits := Limits{MaxChunkBytes: 16, MaxTotalBytes: 1000, MaxChunks: 64}

	var finished sync.WaitGroup
	var mutex sync.Mutex
	completions := 0
	var merged string
	for index := range 32 {
		finished.Add(1)
		go func() {
			defer finished.Done()
			result, err := store.Receive(upload, index, 32, bytes.NewReader([]byte{byte('a' + index%26)}), limits, func(path string, _ int64) error {
				mutex.Lock()
				defer mutex.Unlock()
				completions++
				contents, _ := os.ReadFile(path)
				merged = string(contents)

				return nil
			})
			if err != nil {
				t.Errorf("chunk %d: %v", index, err)
			}
			_ = result
		}()
	}
	finished.Wait()

	if completions != 1 {
		t.Fatalf("complete ran %d times, want once", completions)
	}
	want := ""
	for index := range 32 {
		want += string(rune('a' + index%26))
	}
	if merged != want {
		t.Fatalf("merged %q, want %q", merged, want)
	}
}

func TestClearRemovesOnlyOldUploads(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	old := Upload{Owner: "user-1", ID: "old", Name: "a.sql"}
	fresh := Upload{Owner: "user-1", ID: "fresh", Name: "a.sql"}
	for _, upload := range []Upload{old, fresh} {
		if _, _, err := receive(t, store, upload, 0, 2, "aa"); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * time.Hour)
	oldDirectory := filepath.Join(store.Root, old.directory())
	entries, _ := os.ReadDir(oldDirectory)
	for _, entry := range entries {
		if err := os.Chtimes(filepath.Join(oldDirectory, entry.Name()), past, past); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(oldDirectory, past, past); err != nil {
		t.Fatal(err)
	}

	removed, err := store.Clear(time.Now(), time.Hour)
	if err != nil || removed != 1 {
		t.Fatalf("removed %d, err %v, want 1", removed, err)
	}
	if _, err := os.Stat(oldDirectory); err == nil {
		t.Fatal("the old upload is still there")
	}
	if _, err := os.Stat(filepath.Join(store.Root, fresh.directory())); err != nil {
		t.Fatal("the fresh upload was removed")
	}
}

func TestStagedFileRefusesAnUnsafeUUID(t *testing.T) {
	for _, uuid := range []string{"", "..", "a/b", "../x", "a\x00b", "a b"} {
		if _, ok := StagedFile("/app", uuid); ok {
			t.Fatalf("StagedFile accepted %q", uuid)
		}
	}
	path, ok := StagedFile("/app", "abc-123_X")
	if !ok || path != "/app/upload/abc-123_X/restore" {
		t.Fatalf("StagedFile = %q, %v", path, ok)
	}
}
