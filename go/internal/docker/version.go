package docker

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// MinimumEngineVersion is the oldest Docker Engine that Coolify manages.
// It mirrors docker.minimum_required_version in go/config.
const MinimumEngineVersion = "24.0"

const p03StopTimeoutFlagSince = "28.0.0"

var p03EngineVersionPattern = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?`)

// ParseEngineVersion normalizes a Docker version string to major.minor.patch.
func ParseEngineVersion(raw *string) *string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}

	match := p03EngineVersionPattern.FindString(*raw)
	if match == "" {
		return nil
	}

	parts := strings.Split(match, ".")
	for len(parts) < 3 {
		parts = append(parts, "0")
	}
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	patch, _ := strconv.Atoi(parts[2])
	normalized := fmt.Sprintf("%d.%d.%d", major, minor, patch)

	return &normalized
}

// EngineVersionFromJSON reads Server.Version from `docker version --format`.
func EngineVersionFromJSON(raw *string) *string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}

	var decoded map[string]any
	if json.Unmarshal([]byte(*raw), &decoded) != nil {
		return nil
	}
	server, _ := decoded["Server"].(map[string]any)
	version, ok := server["Version"].(string)
	if !ok {
		return nil
	}

	return ParseEngineVersion(&version)
}

// StopTimeoutOption returns the docker stop flag for the engine version.
func StopTimeoutOption(version *string) string {
	normalized := ParseEngineVersion(version)
	if normalized != nil && p03CompareVersions(*normalized, p03StopTimeoutFlagSince) >= 0 {
		return "--timeout"
	}

	return "--time"
}

// CheckMinimumEngineVersion returns the version when its major part meets the
// minimum, and nil otherwise.
func CheckMinimumEngineVersion(version, minimum string) *string {
	if p03MajorVersion(version) < p03MajorVersion(minimum) {
		return nil
	}

	return &version
}

func p03MajorVersion(version string) int {
	major := version
	if dot := strings.Index(major, "."); dot >= 0 {
		major = major[:dot]
	}
	value, _ := strconv.Atoi(major)

	return value
}

func p03CompareVersions(left, right string) int {
	leftParts := strings.Split(left, ".")
	rightParts := strings.Split(right, ".")
	for i := 0; i < 3; i++ {
		leftValue, rightValue := 0, 0
		if i < len(leftParts) {
			leftValue, _ = strconv.Atoi(leftParts[i])
		}
		if i < len(rightParts) {
			rightValue, _ = strconv.Atoi(rightParts[i])
		}
		if leftValue != rightValue {
			if leftValue < rightValue {
				return -1
			}

			return 1
		}
	}

	return 0
}
