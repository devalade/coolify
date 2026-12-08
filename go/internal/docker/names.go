package docker

import (
	"regexp"
	"strconv"
	"time"
)

var p03GeneratedNamePattern = regexp.MustCompile(`-\d{8}T\d{6}$`)
var p03LegacyGeneratedNamePattern = regexp.MustCompile(`-\d{12}$`)

// IsGeneratedContainerName reports whether a name ends with the rolling-update
// timestamp.
func IsGeneratedContainerName(containerName string) bool {
	return p03GeneratedNamePattern.MatchString(containerName) || p03LegacyGeneratedNamePattern.MatchString(containerName)
}

// GeneratedApplicationContainerName builds the container name of an application
// deployment, including the rolling-update timestamp.
func GeneratedApplicationContainerName(consistent bool, customInternalName, uuid, customPrefix string, now time.Time, pullRequestID int) string {
	name := uuid
	if consistent && customInternalName != "" {
		name = customInternalName
	}

	if pullRequestID != 0 {
		return name + "-pr-" + strconv.Itoa(pullRequestID)
	}
	if consistent {
		return name
	}

	prefix := uuid
	if customPrefix != "" {
		prefix = customPrefix
	}

	return prefix + "-" + now.Format("20060102T150405")
}
