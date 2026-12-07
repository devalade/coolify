package versions_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"app/internal/versions"
)

var changelogNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func writeFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestAvailableMonths(t *testing.T) {
	base := t.TempDir()
	for _, name := range []string{"2026-01.json", "2026-02.json", "notes.json", "2026-1.json"} {
		writeFile(t, filepath.Join(base, "changelogs", name), "{}")
	}

	months, err := versions.AvailableMonths(base)
	if err != nil {
		t.Fatalf("available months: %v", err)
	}

	if len(months) != 2 || months[0] != "2026-02" || months[1] != "2026-01" {
		t.Fatalf("months = %v, want [2026-02 2026-01]", months)
	}
}

func TestEntriesForMonthFiltersAndOrders(t *testing.T) {
	base := t.TempDir()
	writeFile(t, filepath.Join(base, "changelogs", "2026-12.json"), `{
		"entries": [
			{"tag_name": "v1", "title": "Older", "content": "## Older", "published_at": "2026-12-01T10:00:00+00:00"},
			{"tag_name": "v3", "title": "Future", "content": "Future", "published_at": "2026-12-31T10:00:00+00:00"},
			{"tag_name": "v2", "title": "Newer", "content": "## Newer", "published_at": "2026-12-05T10:00:00+00:00"},
			{"tag_name": "", "title": "No tag", "content": "x", "published_at": "2026-12-02T10:00:00+00:00"},
			{"tag_name": "v4", "title": "No date", "content": "x"}
		]
	}`)

	entries, err := versions.EntriesForMonth(base, "2026-12", changelogNow)
	if err != nil {
		t.Fatalf("entries for month: %v", err)
	}

	if len(entries) != 2 || entries[0].TagName != "v2" || entries[1].TagName != "v1" {
		t.Fatalf("entries = %+v, want v2 then v1", entries)
	}
	if entries[0].ContentHTML == "" {
		t.Fatal("content html was not rendered")
	}
}

func TestEntriesForMonthInvalidJSON(t *testing.T) {
	base := t.TempDir()
	writeFile(t, filepath.Join(base, "changelogs", "2026-12.json"), "{")

	if _, err := versions.EntriesForMonth(base, "2026-12", changelogNow); err == nil {
		t.Fatal("invalid JSON must return an error")
	}
}

func TestEntriesForMonthMissingFile(t *testing.T) {
	entries, err := versions.EntriesForMonth(t.TempDir(), "2026-12", changelogNow)
	if err != nil {
		t.Fatalf("missing month: %v", err)
	}
	if entries != nil {
		t.Fatalf("entries = %+v, want nil", entries)
	}
}

func TestRecentEntriesUsesLegacyChangelogWhenPresent(t *testing.T) {
	base := t.TempDir()
	writeFile(t, filepath.Join(base, "changelog.json"), `{
		"entries": [
			{"tag_name": "legacy", "title": "Legacy", "content": "Legacy", "published_at": "2026-11-01T10:00:00+00:00"}
		]
	}`)
	writeFile(t, filepath.Join(base, "changelogs", "2026-12.json"), `{
		"entries": [
			{"tag_name": "monthly", "title": "Monthly", "content": "Monthly", "published_at": "2026-12-01T10:00:00+00:00"}
		]
	}`)

	entries, err := versions.RecentEntries(base, 3, changelogNow)
	if err != nil {
		t.Fatalf("recent entries: %v", err)
	}

	if len(entries) != 1 || entries[0].TagName != "legacy" {
		t.Fatalf("entries = %+v, want only the legacy entry", entries)
	}
}

func TestRecentEntriesTakesTheNewestMonths(t *testing.T) {
	base := t.TempDir()
	months := map[string]string{
		"2026-09": "v9",
		"2026-10": "v10",
		"2026-11": "v11",
		"2026-12": "v12",
	}
	for month, tag := range months {
		writeFile(t, filepath.Join(base, "changelogs", month+".json"), `{"entries": [
			{"tag_name": "`+tag+`", "title": "T", "content": "C", "published_at": "`+month+`-01T10:00:00+00:00"}
		]}`)
	}

	entries, err := versions.RecentEntries(base, 2, changelogNow)
	if err != nil {
		t.Fatalf("recent entries: %v", err)
	}

	if len(entries) != 2 || entries[0].TagName != "v12" || entries[1].TagName != "v11" {
		t.Fatalf("entries = %+v, want v12 then v11", entries)
	}

	none, err := versions.RecentEntries(base, 0, changelogNow)
	if err != nil {
		t.Fatalf("recent entries without months: %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("entries = %+v, want none", none)
	}
}

func TestAllEntriesReadsEveryMonth(t *testing.T) {
	base := t.TempDir()
	writeFile(t, filepath.Join(base, "changelogs", "2026-11.json"), `{"entries": [
		{"tag_name": "v11", "title": "T", "content": "C", "published_at": "2026-11-01T10:00:00+00:00"}
	]}`)
	writeFile(t, filepath.Join(base, "changelogs", "2026-12.json"), `{"entries": [
		{"tag_name": "v12", "title": "T", "content": "C", "published_at": "2026-12-01T10:00:00+00:00"}
	]}`)

	entries, err := versions.AllEntries(base, changelogNow)
	if err != nil {
		t.Fatalf("all entries: %v", err)
	}

	if len(entries) != 2 || entries[0].TagName != "v12" {
		t.Fatalf("entries = %+v, want both months newest first", entries)
	}
}

func TestForUserPutsUnreadFirst(t *testing.T) {
	entries := []versions.Entry{
		{TagName: "read-new", PublishedAt: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)},
		{TagName: "unread-old", PublishedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		{TagName: "read-old", PublishedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)},
		{TagName: "unread-new", PublishedAt: time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)},
	}

	result := versions.ForUser(entries, []string{"read-new", "read-old"})

	want := []string{"unread-new", "unread-old", "read-new", "read-old"}
	for index, tag := range want {
		if result[index].TagName != tag {
			t.Fatalf("result[%d] = %q, want %q", index, result[index].TagName, tag)
		}
	}
	if !result[2].IsRead || result[0].IsRead {
		t.Fatalf("read flags = %+v", result)
	}

	if got := versions.UnreadCount(entries, []string{"read-new", "read-old"}); got != 2 {
		t.Fatalf("unread count = %d, want 2", got)
	}
	if got := versions.UnreadCountCacheKey(42); got != "user_unread_changelog_count_42" {
		t.Fatalf("cache key = %q", got)
	}
}
