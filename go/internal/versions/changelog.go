package versions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Entry is one changelog entry as the UI shows it.
type Entry struct {
	TagName     string    `json:"tag_name"`
	Title       string    `json:"title"`
	Content     string    `json:"content"`
	PublishedAt time.Time `json:"published_at"`
	ContentHTML string    `json:"content_html"`
	IsRead      bool      `json:"is_read"`
}

type storedEntry struct {
	TagName     string `json:"tag_name"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	PublishedAt string `json:"published_at"`
}

type storedChangelog struct {
	Entries []storedEntry `json:"entries"`
}

var monthPattern = regexp.MustCompile(`^\d{4}-\d{2}$`)

// AvailableMonths lists the changelog files of the instance, newest first.
func AvailableMonths(basePath string) ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(basePath, "changelogs", "*.json"))
	if err != nil {
		return nil, fmt.Errorf("list changelog files: %w", err)
	}

	months := make([]string, 0, len(paths))
	for _, path := range paths {
		month := strings.TrimSuffix(filepath.Base(path), ".json")
		if monthPattern.MatchString(month) {
			months = append(months, month)
		}
	}

	sort.Strings(months)
	reverseStrings(months)

	return months, nil
}

// EntriesForMonth reads one month of changelog entries, drops the incomplete
// ones and the ones published in the future, and sorts the rest newest first.
func EntriesForMonth(basePath, month string, now time.Time) ([]Entry, error) {
	path := filepath.Join(basePath, "changelogs", month+".json")

	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read changelog %s: %w", path, err)
	}

	var stored storedChangelog
	if err := json.Unmarshal(content, &stored); err != nil {
		return nil, fmt.Errorf("decode changelog %s: %w", path, err)
	}

	entries, err := buildEntries(stored.Entries, now)
	if err != nil {
		return nil, err
	}

	return sortNewest(entries), nil
}

// RecentEntries returns the entries of the most recent months, newest first. A
// legacy changelog.json at the base path wins over the monthly files, as it did
// before the changelog was split by month.
func RecentEntries(basePath string, recentMonths int, now time.Time) ([]Entry, error) {
	if legacy, found, err := legacyEntries(basePath, now); err != nil || found {
		return legacy, err
	}

	months, err := AvailableMonths(basePath)
	if err != nil {
		return nil, err
	}
	if recentMonths <= 0 {
		months = nil
	} else if recentMonths < len(months) {
		months = months[:recentMonths]
	}

	entries := make([]Entry, 0)
	for _, month := range months {
		monthEntries, err := EntriesForMonth(basePath, month, now)
		if err != nil {
			return nil, err
		}
		entries = append(entries, monthEntries...)
	}

	return sortNewest(entries), nil
}

// AllEntries returns every entry of every month, newest first.
func AllEntries(basePath string, now time.Time) ([]Entry, error) {
	if legacy, found, err := legacyEntries(basePath, now); err != nil || found {
		return legacy, err
	}

	months, err := AvailableMonths(basePath)
	if err != nil {
		return nil, err
	}

	entries := make([]Entry, 0)
	for _, month := range months {
		monthEntries, err := EntriesForMonth(basePath, month, now)
		if err != nil {
			return nil, err
		}
		entries = append(entries, monthEntries...)
	}

	return sortNewest(entries), nil
}

func legacyEntries(basePath string, now time.Time) ([]Entry, bool, error) {
	path := filepath.Join(basePath, "changelog.json")

	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, fmt.Errorf("read changelog %s: %w", path, err)
	}

	var stored storedChangelog
	if err := json.Unmarshal(content, &stored); err != nil {
		return nil, true, fmt.Errorf("decode changelog %s: %w", path, err)
	}

	entries, err := buildEntries(stored.Entries, now)
	if err != nil {
		return nil, true, err
	}

	return sortNewest(entries), true, nil
}

func buildEntries(stored []storedEntry, now time.Time) ([]Entry, error) {
	entries := make([]Entry, 0, len(stored))

	for _, raw := range stored {
		if !isFilled(raw.TagName) || !isFilled(raw.Title) || !isFilled(raw.Content) || !isFilled(raw.PublishedAt) {
			continue
		}

		publishedAt, err := parsePublishedAt(raw.PublishedAt)
		if err != nil {
			return nil, fmt.Errorf("parse published_at of changelog %q: %w", raw.TagName, err)
		}
		if publishedAt.After(now) {
			continue
		}

		entries = append(entries, Entry{
			TagName:     raw.TagName,
			Title:       raw.Title,
			Content:     raw.Content,
			PublishedAt: publishedAt,
			ContentHTML: MarkdownToHTML(raw.Content),
		})
	}

	return entries, nil
}

// ForUser marks the entries the user read and puts the unread ones first.
func ForUser(entries []Entry, readIdentifiers []string) []Entry {
	read := make(map[string]struct{}, len(readIdentifiers))
	for _, identifier := range readIdentifiers {
		read[identifier] = struct{}{}
	}

	result := make([]Entry, len(entries))
	for index, entry := range entries {
		_, entry.IsRead = read[entry.TagName]
		result[index] = entry
	}

	sort.SliceStable(result, func(i, j int) bool {
		if result[i].IsRead != result[j].IsRead {
			return !result[i].IsRead
		}

		return result[i].PublishedAt.After(result[j].PublishedAt)
	})

	return result
}

// UnreadCount counts the entries the user has not read.
func UnreadCount(entries []Entry, readIdentifiers []string) int {
	read := make(map[string]struct{}, len(readIdentifiers))
	for _, identifier := range readIdentifiers {
		read[identifier] = struct{}{}
	}

	count := 0
	for _, entry := range entries {
		if _, ok := read[entry.TagName]; !ok {
			count++
		}
	}

	return count
}

// UnreadCountCacheKey is the cache key of a user's unread count, kept for
// UnreadCountCacheTTL outside development.
func UnreadCountCacheKey(userID int64) string {
	return "user_unread_changelog_count_" + fmt.Sprint(userID)
}

// UnreadCountCacheTTL is how long a user's unread count stays cached.
const UnreadCountCacheTTL = time.Hour

func sortNewest(entries []Entry) []Entry {
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].PublishedAt.Before(entries[j].PublishedAt)
	})

	for left, right := 0, len(entries)-1; left < right; left, right = left+1, right-1 {
		entries[left], entries[right] = entries[right], entries[left]
	}

	return entries
}

func reverseStrings(values []string) {
	for left, right := 0, len(values)-1; left < right; left, right = left+1, right-1 {
		values[left], values[right] = values[right], values[left]
	}
}

func isFilled(value string) bool {
	return value != "" && value != "0"
}

func parsePublishedAt(value string) (time.Time, error) {
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}

	var lastErr error
	for _, layout := range layouts {
		parsed, err := time.Parse(layout, value)
		if err == nil {
			return parsed, nil
		}
		lastErr = err
	}

	return time.Time{}, lastErr
}
