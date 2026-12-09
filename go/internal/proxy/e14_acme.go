package proxy

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// E14ACMEBackupKeep is the number of acme.json backups Coolify keeps.
const E14ACMEBackupKeep = 10

var (
	e14ACMEBackupName = regexp.MustCompile(`^acme\.json\.backup-(\d{8}T\d{6}Z)-[0-9a-f]{8}$`)
	e14ACMEShellName  = `^acme\.json\.backup-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`
	e14ACMEListLine   = regexp.MustCompile(`^(\S+) +(\d+)$`)
)

// E14ACMEBackup is one backup of acme.json, as the proxy page lists it.
type E14ACMEBackup struct {
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	Size      int    `json:"size"`
}

// E14ValidACMEBackupName reports a backup name Coolify created itself.
func E14ValidACMEBackupName(name string) bool {
	return e14ACMEBackupName.MatchString(name)
}

// E14ACMEDirectory is the proxy directory without its trailing slash.
func E14ACMEDirectory(proxyPath string) string {
	return strings.TrimSuffix(proxyPath, "/")
}

// E14ACMEListCommand reads the backups with their sizes.
func E14ACMEListCommand(proxyPath string) string {
	pattern := ShellQuote(E14ACMEDirectory(proxyPath)) + "/acme.json.backup-*"
	script := "for file in " + pattern + "; do if [ -f \"$file\" ]; then printf '%s %s\\n' \"${file##*/}\" \"$(wc -c < \"$file\")\"; fi; done"

	return "sh -c " + ShellQuote(script)
}

// E14ACMEBackups parses the output of E14ACMEListCommand, newest first.
func E14ACMEBackups(output string) []E14ACMEBackup {
	backups := []E14ACMEBackup{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		matches := e14ACMEListLine.FindStringSubmatch(strings.TrimSpace(line))
		if matches == nil || !E14ValidACMEBackupName(matches[1]) {
			continue
		}
		name := e14ACMEBackupName.FindStringSubmatch(matches[1])
		created, err := time.Parse("20060102T150405Z", name[1])
		if err != nil {
			continue
		}
		size, err := strconv.Atoi(matches[2])
		if err != nil {
			continue
		}
		backups = append(backups, E14ACMEBackup{
			Name:      matches[1],
			CreatedAt: created.UTC().Format("2006-01-02 15:04:05") + " UTC",
			Size:      size,
		})
	}
	sort.SliceStable(backups, func(i, j int) bool { return backups[i].Name > backups[j].Name })

	return backups
}

// E14ACMEBackupCommands copy the current acme.json to a new backup with mode 600. suffix is
// the random part of the name.
func E14ACMEBackupCommands(proxyPath string, now time.Time, suffix string) (script, temporaryPath string) {
	directory := E14ACMEDirectory(proxyPath)
	acmePath := ShellQuote(directory + "/acme.json")
	temporaryPath = directory + "/.acme.json.backup-" + suffix + ".tmp"
	temporary := ShellQuote(temporaryPath)
	backupPath := ShellQuote(directory + "/acme.json.backup-" + now.UTC().Format("20060102T150405Z") + "-" + suffix)

	script = "if [ -f " + acmePath + " ]; then cp -- " + acmePath + " " + temporary + "; chmod 600 " + temporary + "; mv -- " + temporary + " " + backupPath + "; fi"

	return script, temporaryPath
}

// E14ACMEPruneCommand deletes all but the newest backups.
func E14ACMEPruneCommand(proxyPath string) string {
	directory := ShellQuote(E14ACMEDirectory(proxyPath))

	return fmt.Sprintf(
		"ls -1 -- %s | grep -E %s | sort -r | tail -n +%d | while IFS= read -r name; do rm -f -- %s/\"$name\"; done",
		directory,
		ShellQuote(e14ACMEShellName),
		E14ACMEBackupKeep+1,
		directory,
	)
}

// E14ACMERestoreScript replaces acme.json with a backup and keeps the current file as a new
// backup first. backupSuffix and restoreSuffix are the random parts of the temporary names.
func E14ACMERestoreScript(proxyPath, backupName string, now time.Time, backupSuffix, restoreSuffix string) (script, restorePath string) {
	directory := E14ACMEDirectory(proxyPath)
	backupScript, backupTemporary := E14ACMEBackupCommands(proxyPath, now, backupSuffix)
	restorePath = directory + "/.acme.json.restore-" + restoreSuffix + ".tmp"

	source := ShellQuote(directory + "/" + backupName)
	temporary := ShellQuote(restorePath)
	trap := ShellQuote("rm -f -- " + ShellQuote(restorePath) + " " + ShellQuote(backupTemporary))
	script = strings.Join([]string{
		"set -e",
		"trap " + trap + " EXIT",
		"umask 077",
		"[ -f " + source + " ]",
		"cp -- " + source + " " + temporary,
		"chmod 600 " + temporary,
		backupScript,
		"mv -- " + temporary + " " + ShellQuote(directory+"/acme.json"),
		E14ACMEPruneCommand(proxyPath),
	}, "; ")

	return script, restorePath
}

// E14ACMESaveScript writes an uploaded acme.json and keeps the current file as a backup.
// backupSuffix and saveSuffix are the random parts of the temporary names.
func E14ACMESaveScript(proxyPath, uploadPath string, now time.Time, backupSuffix, saveSuffix string) (script, temporaryPath string) {
	directory := E14ACMEDirectory(proxyPath)
	backupScript, backupTemporary := E14ACMEBackupCommands(proxyPath, now, backupSuffix)
	temporaryPath = directory + "/acme.json.coolify-" + saveSuffix
	temporary := ShellQuote(temporaryPath)
	trap := ShellQuote("rm -f -- " + ShellQuote(uploadPath) + " " + ShellQuote(temporaryPath) + " " + ShellQuote(backupTemporary))
	script = strings.Join([]string{
		"set -e",
		"trap " + trap + " EXIT",
		"umask 077",
		"cat -- " + ShellQuote(uploadPath) + " > " + temporary,
		"chmod 600 " + temporary,
		backupScript,
		"mv -- " + temporary + " " + ShellQuote(directory+"/acme.json"),
		E14ACMEPruneCommand(proxyPath),
	}, "; ")

	return script, temporaryPath
}

// E14ACMEDeleteCommand deletes one backup.
func E14ACMEDeleteCommand(proxyPath, backupName string) string {
	path := ShellQuote(E14ACMEDirectory(proxyPath) + "/" + backupName)

	return "sh -c " + ShellQuote("rm -f -- "+path)
}
