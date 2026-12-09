package proxy

import (
	"crypto/md5"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	e14DockerVersionNumber = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?`)
	e14TraefikCurrent      = regexp.MustCompile(`^(\d+\.\d+)\.(\d+)$`)
)

func e14MD5Hex(value string) string {
	sum := md5.Sum([]byte(value))

	return hex.EncodeToString(sum[:])
}

// e14ParseDockerEngineVersion normalizes a docker version answer to major.minor.patch.
func e14ParseDockerEngineVersion(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	number := e14DockerVersionNumber.FindString(raw)
	if number == "" {
		return ""
	}
	parts := strings.Split(number, ".")
	for len(parts) < 3 {
		parts = append(parts, "0")
	}
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	patch, _ := strconv.Atoi(parts[2])

	return strconv.Itoa(major) + "." + strconv.Itoa(minor) + "." + strconv.Itoa(patch)
}

// e14VersionCompare follows PHP version_compare for the numeric dotted versions Coolify
// stores: a shorter version is smaller than the same prefix with another part, and a
// missing part is not zero.
func e14VersionCompare(first, second string) int {
	firstParts := e14VersionParts(first)
	secondParts := e14VersionParts(second)
	length := len(firstParts)
	if len(secondParts) > length {
		length = len(secondParts)
	}
	for index := 0; index < length; index++ {
		if index >= len(firstParts) {
			return -1
		}
		if index >= len(secondParts) {
			return 1
		}
		firstPart, secondPart := firstParts[index], secondParts[index]
		firstNumber, firstIsNumber := e14Number(firstPart)
		secondNumber, secondIsNumber := e14Number(secondPart)
		switch {
		case firstIsNumber && secondIsNumber:
			if firstNumber != secondNumber {
				if firstNumber < secondNumber {
					return -1
				}

				return 1
			}
		case firstIsNumber:
			return 1
		case secondIsNumber:
			return -1
		default:
			if comparison := strings.Compare(e14VersionLabel(firstPart), e14VersionLabel(secondPart)); comparison != 0 {
				return comparison
			}
		}
	}

	return 0
}

func e14VersionParts(version string) []string {
	return strings.FieldsFunc(version, func(r rune) bool {
		return r == '.' || r == '-' || r == '_' || r == '+'
	})
}

func e14Number(part string) (int, bool) {
	number, err := strconv.Atoi(part)

	return number, err == nil
}

func e14VersionLabel(part string) string {
	lower := strings.ToLower(part)
	switch {
	case strings.HasPrefix(lower, "dev"):
		return "0"
	case strings.HasPrefix(lower, "alpha"), strings.HasPrefix(lower, "a"):
		return "1"
	case strings.HasPrefix(lower, "beta"), strings.HasPrefix(lower, "b"):
		return "2"
	case strings.HasPrefix(lower, "rc"):
		return "3"
	case strings.HasPrefix(lower, "pl"), strings.HasPrefix(lower, "p"):
		return "5"
	default:
		return "4"
	}
}

// E14VersionDecision is what CheckTraefikVersionForServerJob stores for a server.
type E14VersionDecision struct {
	// Detected is the version the running proxy reports, nil when Coolify cannot read it.
	Detected *string
	// Outdated is the stored traefik_outdated_info, nil when the proxy is up to date or
	// the image follows latest.
	Outdated map[string]any
	// Notified reports that the team must receive the outdated notification, because the
	// upgrade target or patch version differs from the previous check.
	Notified bool
}

// E14TraefikVersion decides whether the running Traefik is outdated.
//
// currentVersion is the exact version of the container (or its image tag fallback),
// imageTag the image the container runs, versions the traefik branches of versions.json,
// previous the stored traefik_outdated_info, and now the check time.
func E14TraefikVersion(currentVersion, imageTag string, versions map[string]string, previous map[string]any, now time.Time) E14VersionDecision {
	decision := E14VersionDecision{}
	if strings.TrimSpace(currentVersion) != "" {
		detected := strings.TrimSpace(currentVersion)
		decision.Detected = &detected
	}

	if decision.Detected == nil {
		return decision
	}
	if strings.TrimSpace(imageTag) == "" || strings.Contains(strings.ToLower(strings.TrimSpace(imageTag)), ":latest") {
		return decision
	}

	current := strings.TrimPrefix(*decision.Detected, "v")
	matches := e14TraefikCurrent.FindStringSubmatch(current)
	if matches == nil {
		return decision
	}
	branch := matches[1]

	latestForBranch, tracked := versions["v"+branch]
	if !tracked {
		if newer := e14NewerBranch(branch, versions); newer != nil {
			decision.Outdated, decision.Notified = e14OutdatedInfo(current, newer.latest, "minor_upgrade", newer.target, previous, now)
		}

		return decision
	}

	latest := strings.TrimPrefix(latestForBranch, "v")
	if newer := e14NewerBranch(branch, versions); newer != nil {
		decision.Outdated, decision.Notified = e14OutdatedInfo(current, newer.latest, "minor_upgrade", newer.target, previous, now)
	} else if e14VersionCompare(current, latest) < 0 {
		decision.Outdated, decision.Notified = e14OutdatedInfo(current, latest, "patch_update", "", previous, now)
	}

	return decision
}

type e14Branch struct {
	target string
	latest string
}

func e14NewerBranch(currentBranch string, versions map[string]string) *e14Branch {
	var newest *e14Branch
	for branch, version := range versions {
		branchNumber := strings.TrimPrefix(branch, "v")
		if e14VersionCompare(branchNumber, currentBranch) <= 0 {
			continue
		}
		if newest == nil || e14VersionCompare(version, newest.latest) > 0 {
			newest = &e14Branch{target: "v" + branchNumber, latest: strings.TrimPrefix(version, "v")}
		}
	}

	return newest
}

func e14OutdatedInfo(current, latest, kind, upgradeTarget string, previous map[string]any, now time.Time) (map[string]any, bool) {
	outdated := map[string]any{
		"current":    current,
		"latest":     latest,
		"type":       kind,
		"checked_at": now.UTC().Format("2006-01-02T15:04:05+00:00"),
	}
	if kind == "minor_upgrade" && upgradeTarget != "" {
		outdated["upgrade_target"] = upgradeTarget
	}

	previousType, _ := previous["type"].(string)
	alreadyNotified := previousType == kind
	if alreadyNotified {
		if kind == "minor_upgrade" {
			previousTarget, _ := previous["upgrade_target"].(string)
			alreadyNotified = previousTarget == upgradeTarget
		} else {
			previousLatest, _ := previous["latest"].(string)
			alreadyNotified = previousLatest == latest
		}
	}

	return outdated, !alreadyNotified
}
