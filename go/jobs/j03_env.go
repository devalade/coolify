package jobs

// J-03 reads the SSH cleanup settings exactly as config/constants.php does.

import (
	"os"
	"strconv"
	"strings"
)

// j03EnvInt reads an integer setting, with the default of config/constants.php.
func j03EnvInt(name string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}

	return parsed
}

// j03EnvBool reads a boolean setting, with the default of
// config/constants.php.
func j03EnvBool(name string, fallback bool) bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	switch value {
	case "":
		return fallback
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
