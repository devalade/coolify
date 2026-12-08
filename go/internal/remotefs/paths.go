package remotefs

import (
	"errors"
	"path"
	"strings"
)

// pathPrefix is the base of every path of a storage, with the trailing slash
// that the prefix keeps: "/backups" becomes "/backups/", "" stays "", and "/"
// stays "/". It is the prefix of Flysystem's PathPrefixer.
func pathPrefix(root string) string {
	prefix := strings.TrimRight(root, "\\/")
	if prefix != "" || root == "/" {
		prefix += "/"
	}

	return prefix
}

// prefixPath joins the base of a storage with a path relative to it.
func prefixPath(prefix, p string) string {
	return prefix + strings.TrimLeft(p, "\\/")
}

// hasControlCharacters reports a path that would break an FTP command or an
// HTTP header. A line break ends the command and starts another one.
func hasControlCharacters(values ...string) bool {
	for _, value := range values {
		for i := 0; i < len(value); i++ {
			if value[i] < 0x20 || value[i] == 0x7f {
				return true
			}
		}
	}

	return false
}

func controlCharactersError() error {
	return errors.New("The path contains control characters.")
}

// slashDir is the parent of a storage path. "." is the root of the storage.
func slashDir(p string) string {
	return path.Dir(strings.Trim(p, "/"))
}
