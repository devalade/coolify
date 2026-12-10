package storageui

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/db"
)

// U10Slug is the PHP str()->slug() that the default volume name uses: lower
// case ASCII words joined by dashes.
func U10Slug(value string) string {
	var builder strings.Builder
	pendingSeparator := false
	for _, char := range strings.ToLower(strings.TrimSpace(value)) {
		switch {
		case (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9'):
			if pendingSeparator && builder.Len() > 0 {
				builder.WriteByte('-')
			}
			pendingSeparator = false
			builder.WriteRune(char)
		default:
			pendingSeparator = true
		}
	}

	return builder.String()
}

// U10DefaultVolumeName is Storage::generateDefaultVolumeName().
func U10DefaultVolumeName(resourceName string) string {
	slug := U10Slug(resourceName)
	if slug == "" {
		slug = "volume"
	}

	return slug + "-data"
}

// U10StorageBackupsExist reports whether a volume backup schedule still points
// at the storage, which must be deleted first.
func U10StorageBackupsExist(ctx context.Context, morph string, id int64) (bool, error) {
	exists, err := db.Table("scheduled_volume_backups").
		WhereEq("backupable_type", morph).
		WhereEq("backupable_id", id).
		Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("check the backups of storage %d: %w", id, err)
	}

	return exists, nil
}

// U10ValidateShellSafePath is validateShellSafePath for a path that reaches a
// shell command on the server.
func U10ValidateShellSafePath(path, context string) error {
	forbidden := []struct{ char, description string }{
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
	for _, item := range forbidden {
		if strings.Contains(path, item.char) {
			return fmt.Errorf("Invalid %s: contains forbidden character '%s' (%s). Shell metacharacters are not allowed for security reasons.", context, item.char, item.description)
		}
	}

	return nil
}

func u10NotRelative(path, context string) error {
	if strings.Contains(path, "\x00") {
		return fmt.Errorf("Invalid %s: contains null byte.", context)
	}
	if strings.Contains(path, `\`) {
		return fmt.Errorf("Invalid %s: backslash directory separators are not allowed.", context)
	}
	for _, segment := range strings.Split(strings.Trim(path, "/"), "/") {
		if segment == "." || segment == ".." {
			return fmt.Errorf("Invalid %s: relative path segments ('.' or '..') are not allowed.", context)
		}
	}

	return nil
}

// U10ValidateFileMountPath is validateFileMountPath: the path inside the
// container, starting at /, without relative segments.
func U10ValidateFileMountPath(value, context string) (string, error) {
	if err := U10ValidateShellSafePath(value, context); err != nil {
		return "", err
	}
	if err := u10NotRelative(value, context); err != nil {
		return "", err
	}
	path := "/" + strings.TrimPrefix(strings.TrimSpace(value), "/")
	for strings.Contains(path, "//") {
		path = strings.ReplaceAll(path, "//", "/")
	}
	if len([]rune(path)) > 255 {
		return "", fmt.Errorf("Invalid %s: longer than 255 characters.", context)
	}

	return path, nil
}

// U10ValidateHostFileMountPath is validateHostFileMountPath: an absolute host
// path that points at a file, not a directory.
func U10ValidateHostFileMountPath(value, context string) (string, error) {
	if err := U10ValidateShellSafePath(value, context); err != nil {
		return "", err
	}
	if err := u10NotRelative(value, context); err != nil {
		return "", err
	}
	path := strings.TrimSpace(value)
	for strings.Contains(path, "//") {
		path = strings.ReplaceAll(path, "//", "/")
	}
	if path == "" || !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("Invalid %s: must be an absolute path.", context)
	}
	if path == "/" || strings.HasSuffix(path, "/") {
		return "", fmt.Errorf("Invalid %s: must point to a file, not a directory.", context)
	}

	return path, nil
}

// U10ValidVolumeName is ValidationPatterns::volumeNameRules().
func U10ValidVolumeName(value string) bool {
	if value == "" || len([]rune(value)) > 255 {
		return false
	}
	for index, char := range value {
		allowed := char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' ||
			char == '.' || char == '_' || char == '-'
		if !allowed {
			return false
		}
		if index == 0 && (char == '.' || char == '_' || char == '-') {
			return false
		}
	}

	return true
}
