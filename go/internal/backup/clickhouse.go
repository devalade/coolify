package backup

import (
	"fmt"
	"strings"

	"app/internal/docker"
)

// p15DangerousShellCharacters are the characters that let a value escape its
// shell argument, in the order the validation reports them.
var p15DangerousShellCharacters = []struct {
	value       string
	description string
}{
	{"`", "backtick (command substitution)"},
	{"$(", "command substitution"},
	{"${", "variable substitution with potential command injection"},
	{"|", "pipe operator"},
	{"&", "background/AND operator"},
	{";", "command separator"},
	{"\n", "newline (command separator)"},
	{"\r", "carriage return"},
	{"\t", "tab (token separator)"},
	{">", "output redirection"},
	{"<", "input redirection"},
}

// p15ForbiddenFilenameCharacters are the characters that would split a file
// name into more shell arguments if it were ever used unquoted.
var p15ForbiddenFilenameCharacters = []struct {
	value       string
	description string
}{
	{" ", "whitespace"},
	{"*", "glob wildcard"},
	{"?", "glob wildcard"},
	{"[", "glob character class"},
	{"]", "glob character class"},
	{"~", "tilde expansion"},
	{"\"", "double quote"},
	{"'", "single quote"},
}

// ValidateShellSafePath rejects a value that carries a shell metacharacter.
func ValidateShellSafePath(input, context string) error {
	for _, character := range p15DangerousShellCharacters {
		if strings.Contains(input, character.value) {
			return fmt.Errorf(
				"Invalid %s: contains forbidden character '%s' (%s). Shell metacharacters are not allowed for security reasons.",
				context, character.value, character.description,
			)
		}
	}

	return nil
}

// ValidateFilenameSafe rejects a value that is not a plain file name: it must
// not carry a shell metacharacter, a null byte, a directory separator, a
// parent directory sequence, or a shell expansion character.
func ValidateFilenameSafe(input, context string) error {
	if err := ValidateShellSafePath(input, context); err != nil {
		return err
	}

	if strings.Contains(input, "\x00") {
		return fmt.Errorf("Invalid %s: contains null byte. Null bytes are not allowed in filenames for security reasons.", context)
	}

	if strings.Contains(input, "/") || strings.Contains(input, "\\") {
		return fmt.Errorf("Invalid %s: directory separators ('/' or '\\') are not allowed. Provide a plain filename without path components.", context)
	}

	if strings.Contains(input, "..") {
		return fmt.Errorf("Invalid %s: parent directory sequence ('..') is not allowed.", context)
	}

	for _, character := range p15ForbiddenFilenameCharacters {
		if strings.Contains(input, character.value) {
			return fmt.Errorf("Invalid %s: contains forbidden character '%s' (%s).", context, character.value, character.description)
		}
	}

	return nil
}

// ClickhouseBackupCommands builds the commands that back up one database of a
// ClickHouse container: create the backup inside the container, then copy the
// archive to the backup directory of the host.
func ClickhouseBackupCommands(containerName, database, archiveName, backupDirectory string) ([]string, error) {
	if err := ValidateShellSafePath(database, "database name"); err != nil {
		return nil, err
	}
	if err := ValidateFilenameSafe(archiveName, "ClickHouse backup archive"); err != nil {
		return nil, err
	}

	backupDirectory = strings.TrimRight(backupDirectory, "/")
	containerBackupPath := "/var/lib/clickhouse/backups/" + archiveName
	backupLocation := backupDirectory + "/" + archiveName
	query := "BACKUP DATABASE `" + database + "` TO File('" + archiveName + "')"

	return []string{
		"mkdir -p " + docker.EscapeShellValue(backupDirectory),
		"docker exec " + docker.EscapeShellValue(containerName) + " clickhouse-client --query " + docker.EscapeShellValue(query),
		"docker cp " + docker.EscapeShellValue(containerName+":"+containerBackupPath) + " " + docker.EscapeShellValue(backupLocation),
	}, nil
}

// ClickhouseBackupCleanupCommand builds the command that removes the temporary
// archive inside the container after it was copied.
func ClickhouseBackupCleanupCommand(containerName, archiveName string) (string, error) {
	if err := ValidateFilenameSafe(archiveName, "ClickHouse backup archive"); err != nil {
		return "", err
	}

	containerBackupPath := "/var/lib/clickhouse/backups/" + archiveName

	return "docker exec " + docker.EscapeShellValue(containerName) + " rm -f " + docker.EscapeShellValue(containerBackupPath), nil
}
