// Package serverops validates a server and installs what Coolify needs on it:
// the prerequisites (git, curl, jq), Docker Engine and Compose, and Sysbox.
//
// The commands are built from the PHP actions in app/Actions/Server and the
// job app/Jobs/ValidateAndInstallServerJob.php. The remote transport is an
// Executor, so a golden test records the same calls without a server.
package serverops

import (
	"context"
	"regexp"
	"strings"
)

// ExecOptions change one remote call. The zero value sends the batch as root
// and follows the SSH retry policy, like instant_remote_process().
type ExecOptions struct {
	// NoSudo leaves the sudo prefix off on a non-root server.
	NoSudo bool
	// DisableMultiplexing opens a new connection for this call.
	DisableMultiplexing bool
	// MaxAttempts limits the connection retries. 1 makes one attempt only.
	MaxAttempts int
}

// Executor runs one batch of commands on a server and returns the trimmed
// stdout. An error means the remote command exited non-zero, as
// instant_remote_process() reports it.
type Executor interface {
	Execute(ctx context.Context, commands []string, options ExecOptions) (string, error)
}

// PrerequisiteCheck is the result of ValidatePrerequisites.
type PrerequisiteCheck struct {
	Success bool
	Missing []string
	Found   []string
}

// Messages of the PHP actions. The UI renders them as HTML.
const (
	UnsupportedOSMessage = `Server OS type is not supported. See the <a target="_blank" class="underline" href="https://coolify.io/docs/start-with-self-hosted#2-supported-operating-systems">supported operating systems</a>. Amazon Linux 2 reached its end of life: use Amazon Linux 2023.`

	TransferredServerMessage = "This server was transferred to another Coolify instance and cannot be revalidated here."

	// ValidationLinkClass is the link class of the validate page; the job
	// uses a plain underline.
	ValidationLinkClass = "text-black underline dark:text-white"

	JobLinkClass = "underline"
)

// MaximumAttempts is the install attempts of ValidateAndInstallServerJob.
const MaximumAttempts = 3

var plainBreakPattern = regexp.MustCompile(`(?i)<br\s*/?>`)
var plainTagPattern = regexp.MustCompile(`<[^>]*>`)
var plainSpacePattern = regexp.MustCompile(`\s+`)

// PlainMessage is the text a person reads in the UI for an HTML message. The
// PHP model stores the log through HTMLPurifier, which rewrites links; the
// golden transcripts compare this text instead of the markup.
func PlainMessage(message string) string {
	message = plainBreakPattern.ReplaceAllString(message, " ")
	message = plainTagPattern.ReplaceAllString(message, "")
	message = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#039;", "'", "&amp;", "&").Replace(message)

	return strings.TrimSpace(plainSpacePattern.ReplaceAllString(message, " "))
}

// ReachabilityMessage is the error of a server that Coolify cannot reach.
func ReachabilityMessage(err error, linkClass string) string {
	detail := ""
	if err != nil {
		detail = htmlEscape(err.Error())
	}

	return `Server is not reachable. Please validate your configuration and connection.<br>Check this <a target="_blank" class="` + linkClass + `" href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a> for further help. <br><br><div class="text-error">Error: ` + detail + `</div>`
}

// PrerequisitesNotInstalledMessage is the error of the validate action.
func PrerequisitesNotInstalledMessage(missing []string) string {
	return "Prerequisites (" + strings.Join(missing, ", ") + ") are not installed. Please install them before continuing or use the validation with installation endpoint."
}

// PrerequisitesInstallFailedMessage is the log of the job after the last try.
func PrerequisitesInstallFailedMessage(missing []string, attempts int) string {
	return "Prerequisites (" + strings.Join(missing, ", ") + ") could not be installed after " + itoa(attempts) + " attempts. Please install them manually before continuing."
}

// DockerNotInstalledMessage is the error of the validate action.
func DockerNotInstalledMessage(linkClass string) string {
	return `Docker Engine is not installed. Please install Docker manually before continuing: <a target="_blank" class="` + linkClass + `" href="https://docs.docker.com/engine/install/#server">documentation</a>.`
}

// DockerInstallFailedMessage is the log of the job after the last try.
func DockerInstallFailedMessage(attempts int) string {
	return `Docker Engine could not be installed after ` + itoa(attempts) + ` attempts. Please install Docker manually before continuing: <a target="_blank" class="underline" href="https://docs.docker.com/engine/install/#server">documentation</a>.`
}

// UnexpectedMessage is the log of the job when an action failed.
func UnexpectedMessage(err error) string {
	return "An error occurred during validation: " + htmlEscape(err.Error())
}

func htmlEscape(value string) string {
	return strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&#039;",
	).Replace(value)
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}

	return digits
}
