package jobs

// J-04: PullChangelog writes the changelog of the recent releases, which the
// release notes screen reads. It is App\Jobs\PullChangelog.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	"go.laravel.com/queue"
)

// PullChangelog downloads releases.json from the CDN and writes one file per
// month under changelogs/.
type PullChangelog struct {
	// URL is constants.coolify.releases_url. Empty reads the environment.
	URL string `json:"url"`
	// BasePath is base_path(). Empty reads it from the application.
	BasePath string `json:"base_path"`
	// Client is the HTTP client. Nil gets the 30 s client of the job.
	Client *http.Client `json:"-"`
	// Now is the clock of last_updated. Nil uses time.Now.
	Now func() time.Time `json:"-"`
}

func (PullChangelog) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 60 * time.Second}
}

func (j PullChangelog) Handle(ctx context.Context) error {
	url := j.URL
	if url == "" {
		url = j04Env("RELEASES_URL", "https://cdn.coollabs.io/coolify/releases.json")
	}

	response, err := j04HTTPGet(ctx, j.Client, url, 30*time.Second, 3)
	if err != nil {
		slog.ErrorContext(ctx, "PullChangelogFromGitHub: could not fetch the releases", "error", err, "url", url)

		return nil
	}
	if response.status >= 300 {
		slog.ErrorContext(ctx, "PullChangelogFromGitHub: the releases request failed", "status", response.status, "url", url)

		return nil
	}

	var releases []j04Release
	if err := json.Unmarshal(response.body, &releases); err != nil {
		slog.ErrorContext(ctx, "PullChangelogFromGitHub: the releases response is not a list", "error", err, "url", url)

		return nil
	}

	now := time.Now()
	if j.Now != nil {
		now = j.Now()
	}

	basePath := j.BasePath
	if basePath == "" {
		basePath = j04BasePath(ctx)
	}

	entries, err := j04ReleasesToChangelog(releases)
	if err != nil {
		slog.ErrorContext(ctx, "PullChangelogFromGitHub: a release has no readable date", "error", err)

		return nil
	}

	if err := j04WriteChangelog(basePath, entries, now); err != nil {
		slog.ErrorContext(ctx, "PullChangelogFromGitHub: could not store the changelog", "error", err)

		return nil
	}

	return nil
}

// j04Release is one entry of releases.json.
type j04Release struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
}

// j04ChangelogEntry is one entry of a changelogs/<month>.json file.
type j04ChangelogEntry struct {
	TagName     string `json:"tag_name"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	PublishedAt string `json:"published_at"`
}

// j04ChangelogMonth is the body of a changelogs/<month>.json file.
type j04ChangelogMonth struct {
	Entries     []j04ChangelogEntry `json:"entries"`
	LastUpdated string              `json:"last_updated"`
}

// j04ReleasesToChangelog takes the ten newest releases, drops the drafts, and
// fills the title and content fallbacks of the PHP transformer.
func j04ReleasesToChangelog(releases []j04Release) ([]j04ChangelogEntry, error) {
	if len(releases) > 10 {
		releases = releases[:10]
	}

	entries := make([]j04ChangelogEntry, 0, len(releases))
	for _, release := range releases {
		if release.Draft {
			continue
		}

		publishedAt, err := j04ParsePublishedAt(release.PublishedAt)
		if err != nil {
			return nil, fmt.Errorf("parse published_at of %s: %w", release.TagName, err)
		}

		title := release.Name
		if title == "" || title == "0" {
			title = release.TagName
		}
		content := release.Body
		if content == "" || content == "0" {
			content = "No release notes available."
		}

		entries = append(entries, j04ChangelogEntry{
			TagName:     release.TagName,
			Title:       title,
			Content:     content,
			PublishedAt: j04ISOString(publishedAt),
		})
	}

	return entries, nil
}

// j04WriteChangelog groups the entries by year-month and writes one file per
// group, newest first inside each file.
func j04WriteChangelog(basePath string, entries []j04ChangelogEntry, now time.Time) error {
	directory := filepath.Join(basePath, "changelogs")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return fmt.Errorf("create the changelog directory: %w", err)
	}

	grouped := map[string][]j04ChangelogEntry{}
	order := make([]string, 0)
	for _, entry := range entries {
		publishedAt, err := j04ParsePublishedAt(entry.PublishedAt)
		if err != nil {
			continue
		}
		month := publishedAt.Format("2006-01")
		if _, seen := grouped[month]; !seen {
			order = append(order, month)
		}
		grouped[month] = append(grouped[month], entry)
	}

	for _, month := range order {
		monthEntries := grouped[month]
		sort.SliceStable(monthEntries, func(left, right int) bool {
			leftTime, _ := j04ParsePublishedAt(monthEntries[left].PublishedAt)
			rightTime, _ := j04ParsePublishedAt(monthEntries[right].PublishedAt)

			return leftTime.After(rightTime)
		})

		body, err := j04MarshalPHPJSON(j04ChangelogMonth{
			Entries:     monthEntries,
			LastUpdated: j04ISOString(now),
		})
		if err != nil {
			return fmt.Errorf("encode changelog %s: %w", month, err)
		}

		path := filepath.Join(directory, month+".json")
		if err := os.WriteFile(path, body, 0o644); err != nil {
			return fmt.Errorf("write changelog %s: %w", path, err)
		}
	}

	return nil
}

// j04ParsePublishedAt reads the ISO date of a release.
func j04ParsePublishedAt(value string) (time.Time, error) {
	layouts := []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"}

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

// j04ISOString is Carbon::toISOString(): UTC with six fraction digits.
func j04ISOString(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000000Z")
}

// j04MarshalPHPJSON encodes with the flags of the PHP job: four-space indent
// and no escaped slashes or HTML.
func j04MarshalPHPJSON(value any) ([]byte, error) {
	buffer := &bytes.Buffer{}
	encoder := json.NewEncoder(buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "    ")
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}

	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}

// j04HTTPResponse is the status and body of one GET.
type j04HTTPResponse struct {
	status int
	body   []byte
}

// j04HTTPGet retries like Http::retry: the same attempt count, one second
// apart, and a response is returned as is when the last attempt failed.
func j04HTTPGet(ctx context.Context, client *http.Client, url string, timeout time.Duration, tries int) (j04HTTPResponse, error) {
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	if tries <= 0 {
		tries = 1
	}

	var lastErr error
	var lastResponse *j04HTTPResponse
	for attempt := 1; attempt <= tries; attempt++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return j04HTTPResponse{}, fmt.Errorf("build the request: %w", err)
		}

		response, err := client.Do(request)
		if err != nil {
			lastErr = err
		} else {
			body, readErr := io.ReadAll(io.LimitReader(response.Body, 16<<20))
			_ = response.Body.Close()
			if readErr == nil {
				last := j04HTTPResponse{status: response.StatusCode, body: body}
				if response.StatusCode < 400 || attempt == tries {
					return last, nil
				}
				lastResponse = &last
			} else {
				lastErr = readErr
			}
		}

		if attempt < tries {
			timer := time.NewTimer(time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()

				return j04HTTPResponse{}, ctx.Err()
			case <-timer.C:
			}
		}
	}

	if lastResponse != nil {
		return *lastResponse, nil
	}

	return j04HTTPResponse{}, lastErr
}
