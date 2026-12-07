package models

import (
	"time"

	"go.laravel.com/db"
)

// MaxStoredFindings is the number of relevant findings that a host scan
// stores. The summary counts all of them.
const MaxStoredFindings = 500

// ImageScanErrorCode is why the last scan of a host failed.
type ImageScanErrorCode string

const (
	ImageScanErrorDiskSpace         ImageScanErrorCode = "disk_space"
	ImageScanErrorDBTooOld          ImageScanErrorCode = "db_too_old"
	ImageScanErrorDBMissing         ImageScanErrorCode = "db_missing"
	ImageScanErrorTimeout           ImageScanErrorCode = "timeout"
	ImageScanErrorOutOfMemory       ImageScanErrorCode = "out_of_memory"
	ImageScanErrorLockBusy          ImageScanErrorCode = "lock_busy"
	ImageScanErrorRegistryAuth      ImageScanErrorCode = "registry_auth"
	ImageScanErrorBuildServerOff    ImageScanErrorCode = "build_server_off"
	ImageScanErrorScanningOff       ImageScanErrorCode = "scanning_off"
	ImageScanErrorCustomCommand     ImageScanErrorCode = "custom_command"
	ImageScanErrorImageMissing      ImageScanErrorCode = "image_missing"
	ImageScanErrorPullFailed        ImageScanErrorCode = "pull_failed"
	ImageScanErrorTruncated         ImageScanErrorCode = "truncated"
	ImageScanErrorNoPackageDatabase ImageScanErrorCode = "no_package_database"
	ImageScanErrorUnknown           ImageScanErrorCode = "unknown"
)

// Message is the fixed user-facing message of the error. Raw command output is
// never shown. The context may hold "server", "n", and "step".
func (c ImageScanErrorCode) Message(context map[string]string) string {
	server := context["server"]
	if server == "" {
		server = "the server"
	}
	n := context["n"]
	if n == "" {
		n = "?"
	}

	switch c {
	case ImageScanErrorDiskSpace:
		if context["n"] != "" {
			return "Not enough disk space on " + server + ": " + n + " GB needed."
		}

		return "Not enough disk space on " + server + "."
	case ImageScanErrorDBTooOld:
		return "The vulnerability database is " + n + " days old. " + server + " cannot reach grype.anchore.io."
	case ImageScanErrorDBMissing:
		return "The vulnerability database is not on " + server + " yet. Wait for the first update to finish or check that " + server + " can reach grype.anchore.io."
	case ImageScanErrorTimeout:
		switch context["step"] {
		case "db-status":
			return "The check of the vulnerability database took too long and was stopped. Grype reads the whole database file, which is slow on a slow disk. Raise the Grype time limit on the Vulnerabilities page of " + server + "."
		case "save":
			return "Docker took too long to export the image and was stopped. Raise the Syft time limit on the Vulnerabilities page of " + server + "."
		case "sbom":
			return "Syft took too long and was stopped. Raise the Syft time limit on the Vulnerabilities page of " + server + "."
		case "grype":
			return "Grype took too long and was stopped. Raise the Grype time limit on the Vulnerabilities page of " + server + "."
		default:
			return "The scan took too long and was stopped."
		}
	case ImageScanErrorOutOfMemory:
		return "The scanner ran out of memory and was stopped. Raise the scanner memory limit on the Vulnerabilities page of " + server + ", and make sure that " + server + " has that much free memory."
	case ImageScanErrorLockBusy:
		return "Another scan is still running on " + server + "."
	case ImageScanErrorRegistryAuth:
		return "Coolify cannot read this image from its registry. Log in to the registry on " + server + "."
	case ImageScanErrorBuildServerOff:
		return "Image scanning is off on the build server."
	case ImageScanErrorScanningOff:
		return "Turn on image scanning on " + server + "."
	case ImageScanErrorCustomCommand:
		return "Coolify cannot check the image because this application uses a custom build or start command."
	case ImageScanErrorImageMissing:
		return "The image is not on " + server + ". Click Scan now to pull and scan it. An image that Coolify builds needs a new deploy."
	case ImageScanErrorPullFailed:
		return "Coolify could not pull the image to " + server + ". Check the image name, and log in to its registry on " + server + " if it is private."
	case ImageScanErrorTruncated:
		return "The scan result was too large to read completely."
	case ImageScanErrorNoPackageDatabase:
		return "Coolify found no package database of a supported package manager (dpkg, rpm, apk, pacman) on " + server + "."
	default:
		return "The scan could not run."
	}
}

// ServerHostScan is the last scan of the OS packages of a server, one row per
// server. A failed scan keeps the findings of the last completed scan and sets
// the error code.
type ServerHostScan struct {
	ID                int64                      `json:"id"`
	ServerID          int64                      `json:"server_id"`
	ErrorCode         *ImageScanErrorCode        `json:"error_code"`
	ErrorContext      *db.JSON[map[string]any]   `json:"error_context"`
	Eol               *db.JSON[map[string]any]   `json:"eol"`
	Summary           *db.JSON[map[string]any]   `json:"summary"`
	Findings          *db.JSON[[]map[string]any] `json:"findings"`
	FindingsTruncated bool                       `json:"findings_truncated" db:",default"`
	GrypeDBBuiltAt    *time.Time                 `json:"grype_db_built_at"`
	ScannedAt         *time.Time                 `json:"scanned_at"`
	CreatedAt         *time.Time                 `json:"created_at"`
	UpdatedAt         *time.Time                 `json:"updated_at"`

	Server *Server `json:"server,omitzero" model:"belongs_to"`
}
