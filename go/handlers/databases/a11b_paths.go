package databases

// A-11b: the path checks of the storage endpoints. They are the
// bootstrap/helpers/shared.php helpers that the PHP controller calls before it
// stores a mount path.

import (
	"errors"
	"regexp"
	"strings"
)

// a11bShellUnsafe are the shell metacharacters that validateShellSafePath
// refuses, with the reason it prints.
var a11bShellUnsafe = []struct {
	token  string
	reason string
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

// a11bValidateShellSafePath is validateShellSafePath().
func a11bValidateShellSafePath(input, contextName string) error {
	for _, unsafe := range a11bShellUnsafe {
		if strings.Contains(input, unsafe.token) {
			return errors.New("Invalid " + contextName + ": contains forbidden character '" + unsafe.token +
				"' (" + unsafe.reason + "). Shell metacharacters are not allowed for security reasons.")
		}
	}

	return nil
}

// a11bNormalizeUnixPath is normalizeUnixPath(): a lexical normalization that
// refuses a path that escapes a relative base.
func a11bNormalizeUnixPath(path string) (string, error) {
	if err := a11bValidateShellSafePath(path, "path"); err != nil {
		return "", err
	}
	if strings.Contains(path, "\x00") {
		return "", errors.New("Invalid path: contains null byte.")
	}
	if strings.Contains(path, "\\") {
		return "", errors.New("Invalid path: backslash directory separators are not allowed.")
	}

	isAbsolute := strings.HasPrefix(path, "/")
	segments := make([]string, 0, 8)
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." {
			continue
		}
		if segment == ".." {
			if len(segments) == 0 || segments[len(segments)-1] == ".." {
				if isAbsolute {
					return "", errors.New("Invalid path: resolved path escapes the base directory.")
				}
				segments = append(segments, segment)

				continue
			}
			segments = segments[:len(segments)-1]

			continue
		}
		segments = append(segments, segment)
	}

	normalized := strings.Join(segments, "/")
	if isAbsolute {
		if normalized == "" {
			return "/", nil
		}

		return "/" + normalized, nil
	}
	if normalized == "" {
		return ".", nil
	}

	return normalized, nil
}

// a11bValidateFileMountPath is validateFileMountPath(): a container path that
// cannot leave the directory that Coolify joins it to.
func a11bValidateFileMountPath(input, contextName string) (string, error) {
	if err := a11bValidateShellSafePath(input, contextName); err != nil {
		return "", err
	}
	if strings.Contains(input, "\x00") {
		return "", errors.New("Invalid " + contextName + ": contains null byte. Null bytes are not allowed in file mount paths for security reasons.")
	}
	if strings.Contains(input, "\\") {
		return "", errors.New("Invalid " + contextName + ": backslash directory separators are not allowed.")
	}

	path := a11bSingleSlashes(strings.TrimSpace(input))
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	for _, segment := range strings.Split(strings.Trim(path, "/"), "/") {
		if segment == "" || (segment != "." && segment != "..") {
			continue
		}

		return "", errors.New("Invalid " + contextName + ": relative path segments ('.' or '..') are not allowed.")
	}

	return path, nil
}

// a11bValidateHostFileMountPath is validateHostFileMountPath(): an absolute
// host file, never a directory.
func a11bValidateHostFileMountPath(input, contextName string) (string, error) {
	if err := a11bValidateShellSafePath(input, contextName); err != nil {
		return "", err
	}
	if strings.Contains(input, "\x00") {
		return "", errors.New("Invalid " + contextName + ": contains null byte.")
	}
	if strings.Contains(input, "\\") {
		return "", errors.New("Invalid " + contextName + ": backslash directory separators are not allowed.")
	}

	path := a11bSingleSlashes(strings.TrimSpace(input))
	if path == "" || !strings.HasPrefix(path, "/") {
		return "", errors.New("Invalid " + contextName + ": must be an absolute path.")
	}
	if path == "/" || strings.HasSuffix(path, "/") {
		return "", errors.New("Invalid " + contextName + ": must point to a file, not a directory.")
	}
	for _, segment := range strings.Split(strings.Trim(path, "/"), "/") {
		if segment == "" || (segment != "." && segment != "..") {
			continue
		}

		return "", errors.New("Invalid " + contextName + ": relative path segments ('.' or '..') are not allowed.")
	}

	return a11bNormalizeUnixPath(path)
}

// a11bConfineFileMountPath is confineFileMountPath(): the path of a file that
// Coolify writes, joined to the configuration directory of the resource.
func a11bConfineFileMountPath(baseDirectory, path, contextName string) (string, error) {
	base, err := a11bNormalizeUnixPath(baseDirectory)
	if err != nil {
		return "", err
	}
	mountPath, err := a11bValidateFileMountPath(path, contextName)
	if err != nil {
		return "", err
	}
	resolved, err := a11bNormalizeUnixPath(base + "/" + mountPath)
	if err != nil {
		return "", err
	}
	if resolved != base && !strings.HasPrefix(resolved, base+"/") {
		return "", errors.New("Invalid " + contextName + ": resolved path must stay inside the resource configuration directory.")
	}

	return resolved, nil
}

// a11bResolveHostPath is LocalFileVolume::resolveHostPath().
func a11bResolveHostPath(resourceDirectory, path, contextName string) (string, error) {
	base, err := a11bNormalizeUnixPath(resourceDirectory)
	if err != nil {
		return "", err
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("Invalid " + contextName + ": the path is empty.")
	}
	if strings.HasPrefix(path, "~") {
		return "", errors.New("Invalid " + contextName + ": use an absolute path instead of ~.")
	}
	if err := a11bValidateShellSafePath(path, contextName); err != nil {
		return "", err
	}

	isAbsolute := strings.HasPrefix(path, "/")
	resolved, err := a11bNormalizeUnixPath(path)
	if !isAbsolute {
		resolved, err = a11bNormalizeUnixPath(base + "/" + path)
	}
	if err != nil {
		return "", err
	}
	if resolved == base || strings.HasPrefix(resolved, base+"/") {
		return resolved, nil
	}
	if !isAbsolute {
		return "", errors.New("Invalid " + contextName + ": a relative path must stay inside the resource directory.")
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return "", errors.New("Invalid " + contextName + ": '.' and '..' segments are not allowed.")
		}
	}
	if resolved == "/" {
		return "", errors.New("Invalid " + contextName + ": the root directory cannot be mounted.")
	}

	return resolved, nil
}

// a11bInsideResourceDirectory reports whether a host path is inside the
// configuration directory of the resource.
func a11bInsideResourceDirectory(resourceDirectory, path string) bool {
	base, err := a11bNormalizeUnixPath(resourceDirectory)
	if err != nil {
		return false
	}
	resolved, err := a11bNormalizeUnixPath(path)
	if err != nil {
		return false
	}

	return resolved == base || strings.HasPrefix(resolved, base+"/")
}

var a11bMultiSlash = regexp.MustCompile(`/+`)

// a11bSingleSlashes collapses a run of slashes, as the PHP str replaceMatches
// does.
func a11bSingleSlashes(path string) string {
	return a11bMultiSlash.ReplaceAllString(path, "/")
}
