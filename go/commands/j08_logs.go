package commands

// J-08: ViewScheduledLogs is the Go port of logs:scheduled. It reads the JSON
// lines that the scheduled task and backup runners write, filters them, and can
// follow the file as a worker appends to it.

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/date"
)

// j08LogDate matches the --date option.
var j08LogDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// j08FollowInterval is how often the follow mode reads the file again.
const j08FollowInterval = 500 * time.Millisecond

// ViewScheduledLogs prints the normal, error, or both scheduled logs of a day.
type ViewScheduledLogs struct {
	Lines      int
	Follow     bool
	Date       string
	TaskName   string
	TaskID     string
	BackupName string
	BackupID   string
	Errors     bool
	All        bool
	Hourly     bool
	Daily      bool
	Weekly     bool
	Monthly    bool
	Frequency  string
}

func (*ViewScheduledLogs) Name() string { return "logs:scheduled" }

func (*ViewScheduledLogs) Description() string {
	return "View scheduled backups and tasks logs with optional filtering"
}

func (c *ViewScheduledLogs) Flags(flags *flag.FlagSet) {
	flags.IntVar(&c.Lines, "lines", 50, "Number of `lines` to display")
	flags.BoolVar(&c.Follow, "follow", false, "Follow the log file (tail -f)")
	flags.StringVar(&c.Date, "date", "", "Specific `date` (Y-m-d format, defaults to today)")
	flags.StringVar(&c.TaskName, "task-name", "", "Filter by task `name` (partial match)")
	flags.StringVar(&c.TaskID, "task-id", "", "Filter by task `ID`")
	flags.StringVar(&c.BackupName, "backup-name", "", "Filter by backup `name` (partial match)")
	flags.StringVar(&c.BackupID, "backup-id", "", "Filter by backup `ID`")
	flags.BoolVar(&c.Errors, "errors", false, "View error logs only")
	flags.BoolVar(&c.All, "all", false, "View both normal and error logs")
	flags.BoolVar(&c.Hourly, "hourly", false, "Filter hourly jobs")
	flags.BoolVar(&c.Daily, "daily", false, "Filter daily jobs")
	flags.BoolVar(&c.Weekly, "weekly", false, "Filter weekly jobs")
	flags.BoolVar(&c.Monthly, "monthly", false, "Filter monthly jobs")
	flags.StringVar(&c.Frequency, "frequency", "", "Filter by specific cron `expression`")
}

func (c *ViewScheduledLogs) Run(ctx context.Context, con *console.Console) error {
	day := c.Date
	if day == "" {
		day = date.Now(ctx).Format("2006-01-02")
	}
	if !j08LogDate.MatchString(day) {
		con.Error("Invalid date format. Use Y-m-d (e.g. 2025-01-31).")

		return console.Exit(2)
	}

	paths := c.logPaths(ctx, day)
	if len(paths) == 0 {
		c.showAvailableLogFiles(ctx, con, day)

		return nil
	}

	filters, err := c.buildFilters()
	if err != nil {
		return err
	}

	logType := c.logTypeDescription()
	description := c.filterDescription()

	if c.Follow {
		con.Infof("Following %s logs for %s%s (Press Ctrl+C to stop)...", logType, day, description)
		con.NewLine()

		return c.follow(ctx, con, paths, filters)
	}

	con.Infof("Showing last %d lines of %s logs for %s%s:", c.Lines, logType, day, description)
	con.NewLine()

	for _, line := range j08ReadTail(paths, c.Lines, filters) {
		con.Line(line)
	}

	return nil
}

// logPaths lists the files of the day that the options select. With neither
// --errors nor --all the command reads the normal log only.
func (c *ViewScheduledLogs) logPaths(ctx context.Context, day string) []string {
	paths := []string{}
	if c.Errors {
		return appendExisting(paths, c.path(ctx, "scheduled-errors-"+day+".log"))
	}
	if c.All {
		paths = appendExisting(paths, c.path(ctx, "scheduled-"+day+".log"))

		return appendExisting(paths, c.path(ctx, "scheduled-errors-"+day+".log"))
	}

	return appendExisting(paths, c.path(ctx, "scheduled-"+day+".log"))
}

func (c *ViewScheduledLogs) path(ctx context.Context, name string) string {
	return j08StorageLogsPath(ctx, name)
}

func (c *ViewScheduledLogs) showAvailableLogFiles(ctx context.Context, con *console.Console, day string) {
	con.Warnf("No %s logs found for date %s", c.logTypeDescription(), day)

	directory := filepath.Dir(j08StorageLogsPath(ctx, "scheduled.log"))
	normalFiles, _ := filepath.Glob(filepath.Join(directory, "scheduled-*.log"))
	errorFiles, _ := filepath.Glob(filepath.Join(directory, "scheduled-errors-*.log"))

	if len(normalFiles) == 0 && len(errorFiles) == 0 {
		return
	}

	con.Info("Available scheduled log files:")
	if len(normalFiles) > 0 {
		con.Line("  Normal logs:")
		for _, file := range normalFiles {
			con.Line("    - " + filepath.Base(file))
		}
	}
	if len(errorFiles) > 0 {
		con.Line("  Error logs:")
		for _, file := range errorFiles {
			con.Line("    - " + filepath.Base(file))
		}
	}
}

// logTypeDescription is the word that the header and the warning use.
func (c *ViewScheduledLogs) logTypeDescription() string {
	if c.Errors {
		return "error"
	}
	if c.All {
		return "all"
	}

	return "normal"
}

// buildFilters is buildFilters(): one grep expression for the JSON fields of
// the selected task, backup, and frequency.
func (c *ViewScheduledLogs) buildFilters() (*regexp.Regexp, error) {
	filters := []string{}

	if c.TaskName != "" {
		filters = append(filters, `"task_name":"[^"]*`+regexp.QuoteMeta(c.TaskName)+`[^"]*"`)
	}
	if c.TaskID != "" {
		filters = append(filters, `"task_id":`+regexp.QuoteMeta(c.TaskID))
	}
	if c.BackupName != "" {
		filters = append(filters, `"backup_name":"[^"]*`+regexp.QuoteMeta(c.BackupName)+`[^"]*"`)
	}
	if c.BackupID != "" {
		filters = append(filters, `"backup_id":`+regexp.QuoteMeta(c.BackupID))
	}
	if c.Hourly {
		filters = append(filters, j08FrequencyPattern("hourly"))
	}
	if c.Daily {
		filters = append(filters, j08FrequencyPattern("daily"))
	}
	if c.Weekly {
		filters = append(filters, j08FrequencyPattern("weekly"))
	}
	if c.Monthly {
		filters = append(filters, j08FrequencyPattern("monthly"))
	}
	if c.Frequency != "" {
		filters = append(filters, `"frequency":"`+regexp.QuoteMeta(c.Frequency)+`"`)
	}

	if len(filters) == 0 {
		return nil, nil
	}

	compiled, err := regexp.Compile(strings.Join(filters, "|"))
	if err != nil {
		return nil, fmt.Errorf("build the log filter: %w", err)
	}

	return compiled, nil
}

// j08FrequencyPattern matches the frequency field of one human-readable
// frequency name.
func j08FrequencyPattern(kind string) string {
	patterns := map[string][]string{
		"hourly":  {`0 \* \* \* \*`, `@hourly`},
		"daily":   {`0 0 \* \* \*`, `@daily`, `@midnight`},
		"weekly":  {`0 0 \* \* [0-6]`, `@weekly`},
		"monthly": {`0 0 1 \* \*`, `@monthly`},
	}

	return `"frequency":"(` + strings.Join(patterns[kind], "|") + `)"`
}

// filterDescription is getFilterDescription().
func (c *ViewScheduledLogs) filterDescription() string {
	descriptions := []string{}
	if c.TaskName != "" {
		descriptions = append(descriptions, "task name: "+c.TaskName)
	}
	if c.TaskID != "" {
		descriptions = append(descriptions, "task ID: "+c.TaskID)
	}
	if c.BackupName != "" {
		descriptions = append(descriptions, "backup name: "+c.BackupName)
	}
	if c.BackupID != "" {
		descriptions = append(descriptions, "backup ID: "+c.BackupID)
	}
	if c.Hourly {
		descriptions = append(descriptions, "hourly jobs")
	}
	if c.Daily {
		descriptions = append(descriptions, "daily jobs")
	}
	if c.Weekly {
		descriptions = append(descriptions, "weekly jobs")
	}
	if c.Monthly {
		descriptions = append(descriptions, "monthly jobs")
	}
	if c.Frequency != "" {
		descriptions = append(descriptions, "frequency: "+c.Frequency)
	}

	if len(descriptions) == 0 {
		return ""
	}

	return " (filtered by " + strings.Join(descriptions, ", ") + ")"
}

// follow prints the last lines that match and then the lines that the files
// receive until the context ends.
func (c *ViewScheduledLogs) follow(ctx context.Context, con *console.Console, paths []string, filters *regexp.Regexp) error {
	for _, line := range j08ReadTail(paths, 10, filters) {
		con.Line(line)
	}

	offsets := make(map[string]int64, len(paths))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			offsets[path] = 0

			continue
		}
		offsets[path] = info.Size()
	}

	ticker := time.NewTicker(j08FollowInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			for _, path := range paths {
				lines, size, err := j08ReadFrom(path, offsets[path])
				if err != nil {
					continue
				}
				offsets[path] = size
				for _, line := range lines {
					if filters != nil && !filters.MatchString(line) {
						continue
					}
					con.Line(line)
				}
			}
		}
	}
}

// j08ReadTail returns the last count lines of every file, sorted when more
// than one file is read, as `tail -n count file1 file2 | sort` does.
func j08ReadTail(paths []string, count int, filters *regexp.Regexp) []string {
	lines := []string{}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		lines = append(lines, j08LastLines(string(content), count)...)
	}

	if len(paths) > 1 {
		sort.Strings(lines)
	}

	if filters == nil {
		return lines
	}

	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if filters.MatchString(line) {
			kept = append(kept, line)
		}
	}

	return kept
}

// j08LastLines is the last count non-empty lines of a file.
func j08LastLines(content string, count int) []string {
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	if count >= 0 && len(lines) > count {
		lines = lines[len(lines)-count:]
	}

	return lines
}

// j08ReadFrom reads the complete lines that were appended after offset.
func j08ReadFrom(path string, offset int64) ([]string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, offset, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return nil, offset, err
	}
	if info.Size() <= offset {
		return nil, offset, nil
	}

	reader := make([]byte, info.Size()-offset)
	read, err := file.ReadAt(reader, offset)
	if err != nil {
		return nil, offset, err
	}
	reader = reader[:read]

	lastNewline := strings.LastIndexByte(string(reader), '\n')
	if lastNewline < 0 {
		return nil, offset, nil
	}
	complete := string(reader[:lastNewline])
	if complete == "" {
		return nil, offset + int64(lastNewline+1), nil
	}

	return strings.Split(complete, "\n"), offset + int64(lastNewline+1), nil
}

// j08StorageLogsPath is storage_path('logs/<name>').
func j08StorageLogsPath(ctx context.Context, name string) string {
	return config.From(ctx).App.StoragePath("logs", name)
}

// appendExisting appends a path when the file exists.
func appendExisting(paths []string, path string) []string {
	if _, err := os.Stat(path); err == nil {
		return append(paths, path)
	}

	return paths
}
