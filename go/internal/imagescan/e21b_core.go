package imagescan

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.yaml.in/yaml/v3"

	"app/internal/ssh"
	"app/models"
)

// This file ports the collaborators that the image scan actions of
// app/Actions/ImageScan need. The status and reporting engines of
// app/Services/ImageScan (E-21d) stay behind the hooks of Deps, and the
// notifications behind the Notify hook, so those tasks can plug their own
// implementations in.

const (
	// e21bGateLockWaitSeconds is one wait of a deploy gate for the server lock.
	e21bGateLockWaitSeconds = 120

	e21bLastErrorTTL = 7 * 24 * time.Hour

	e21bStepMargin       = 60 * time.Second
	e21bTimeoutDefault   = 120 * time.Second
	e21bTimeoutDBUpdate  = 960 * time.Second
	e21bTimeoutPackages  = 360 * time.Second
	e21bTimeoutPull      = 660 * time.Second
	e21bDBMaxAge         = 5 * 24 * time.Hour
	e21bDiskReserveBytes = 1 << 30
	e21bExitDockerRun    = 125
	e21bTimeoutExitCode  = 124
	e21bTimedOutKillCode = 137
)

var (
	e21bImageIDPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	e21bPlatformLine   = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9_]+$`)
	e21bSizeLine       = regexp.MustCompile(`^[0-9]{1,18}$`)
	e21bBuiltAtLine    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$`)
	e21bDiskFreeLine   = regexp.MustCompile(`([0-9]+) +([0-9]+)\s*$`)
)

// ScanRemote runs one command batch on a server, as instant_remote_process()
// does with throwError false: it returns the output of the batch. A non-nil
// error means the batch did not run at all; a non-zero exit code inside the
// output is read from the scan markers.
type ScanRemote interface {
	Run(ctx context.Context, server *models.Server, commands []string, timeout time.Duration) (string, error)
}

// Deps are the collaborators of the scan actions. Every nil field falls back
// to the PHP behavior that the port can provide on its own.
type Deps struct {
	Remote ScanRemote
	Now    func() time.Time
	NewID  func(length int) string
	Logger *slog.Logger
	// StoreSecurity marks the summary of a completed scan with its security
	// status (SecurityStatus::store, E-21d). Nil leaves the summary as is.
	StoreSecurity func(ctx context.Context, scan *models.ImageScan) error
	// Notify records what the notifications covered and alerts for new
	// problems (ScanNotifications, E-21d). Nil sends nothing.
	Notify func(ctx context.Context, scan *models.ImageScan, deploymentID *int64, candidateCheck bool) error
	// QueueCandidates queues the check for newer versions (RefreshCandidatesJob,
	// E-21c). Nil checks nothing.
	QueueCandidates func(ctx context.Context, scan *models.ImageScan) error
	// DispatchPrepareScanner queues PrepareImageScannerJob (E-21c). Nil only
	// stores the state.
	DispatchPrepareScanner func(ctx context.Context, server *models.Server) error
}

func (d Deps) remote() ScanRemote {
	if d.Remote != nil {
		return d.Remote
	}

	return NewSSHScanRemote()
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}

	return time.Now().UTC().Truncate(time.Second)
}

func (d Deps) newID(length int) string {
	if d.NewID != nil {
		return d.NewID(length)
	}

	return e21bRandomID(length)
}

func (d Deps) logger() *slog.Logger {
	if d.Logger != nil {
		return d.Logger
	}

	return slog.Default()
}

// ScanOwner is the resource one image belongs to, in the fields that scanning
// reads. It is built from a model by NewScanOwner.
type ScanOwner struct {
	Type string
	ID   int64
	UUID string
	Name string
	// TeamID is the team of the resource, for the policies. It is resolved
	// through the environment when the model does not carry it.
	TeamID        int64
	EnvironmentID int64

	BuildPack          models.BuildPackType
	ImageBuildsByTeam  *bool
	DockerCompose      string
	DockerComposeRaw   string
	Image              string
	ScanSettingEnabled bool
	HasApplication     bool
}

// NewScanOwner reads the scan fields of a resource model. It accepts the
// models that the image scan actions run on.
func NewScanOwner(resource any) (ScanOwner, error) {
	switch value := resource.(type) {
	case *models.Application:
		if value == nil {
			return ScanOwner{}, errors.New("image scan: no application")
		}
		owner := ScanOwner{
			Type:               e21bMorphApplication,
			ID:                 value.ID,
			UUID:               value.UUID,
			Name:               value.Name,
			EnvironmentID:      value.EnvironmentID,
			BuildPack:          value.BuildPack,
			Image:              e21bDockerImageRef(value.DockerRegistryImageName, value.DockerRegistryImageTag),
			DockerCompose:      e21bStringValue(value.DockerCompose),
			DockerComposeRaw:   e21bStringValue(value.DockerComposeRaw),
			HasApplication:     true,
			ScanSettingEnabled: value.Settings == nil || value.Settings.IsImageScanEnabled,
		}
		if value.Settings != nil && value.Settings.ImageBuildsByTeam != nil {
			builds := *value.Settings.ImageBuildsByTeam
			owner.ImageBuildsByTeam = &builds
		}

		return owner, nil
	case *models.Service:
		if value == nil {
			return ScanOwner{}, errors.New("image scan: no service")
		}

		return ScanOwner{Type: e21bMorphService, ID: value.ID, UUID: value.UUID, Name: value.Name, EnvironmentID: value.EnvironmentID}, nil
	case *models.ServiceApplication:
		if value == nil {
			return ScanOwner{}, errors.New("image scan: no service application")
		}

		return ScanOwner{
			Type:  e21bMorphServiceApplication,
			ID:    value.ID,
			UUID:  value.UUID,
			Name:  value.Name,
			Image: e21bStringValue(value.Image),
		}, nil
	case *models.ServiceDatabase:
		if value == nil {
			return ScanOwner{}, errors.New("image scan: no service database")
		}

		return ScanOwner{
			Type:  e21bMorphServiceDatabase,
			ID:    value.ID,
			UUID:  value.UUID,
			Name:  value.Name,
			Image: e21bStringValue(value.Image),
		}, nil
	case *models.StandalonePostgresql:
		return e21bStandaloneOwner(e21bMorphPostgresql, value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneMysql:
		return e21bStandaloneOwner(e21bMorphMysql, value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneMariadb:
		return e21bStandaloneOwner(e21bMorphMariadb, value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneMongodb:
		return e21bStandaloneOwner(e21bMorphMongodb, value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneRedis:
		return e21bStandaloneOwner(e21bMorphRedis, value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneKeydb:
		return e21bStandaloneOwner(e21bMorphKeydb, value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneDragonfly:
		return e21bStandaloneOwner(e21bMorphDragonfly, value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneClickhouse:
		return e21bStandaloneOwner(e21bMorphClickhouse, value.ID, value.UUID, value.Name, value.Image), nil
	default:
		return ScanOwner{}, fmt.Errorf("image scan: resource type %T is not an image owner", resource)
	}
}

func e21bStandaloneOwner(morph string, id int64, uuid, name, image string) ScanOwner {
	return ScanOwner{Type: morph, ID: id, UUID: uuid, Name: name, Image: image}
}

// ScanFailed stops a scan with an error code. The detail is for the log only;
// users see the fixed message of the code.
type ScanFailed struct {
	Code    models.ImageScanErrorCode
	Context map[string]string
	Detail  *string
}

func (e *ScanFailed) Error() string {
	if e.Detail == nil {
		return string(e.Code)
	}

	return string(e.Code) + ": " + e21bTruncate(*e.Detail, 1000)
}

// ErrorContext adds the values of the error message to the given context.
func (e *ScanFailed) ErrorContext(base map[string]string) map[string]any {
	result := map[string]any{}
	for key, value := range base {
		result[key] = value
	}
	for key, value := range e.Context {
		result[key] = value
	}
	if e.Detail != nil {
		result["detail"] = e21bTruncate(*e.Detail, 1000)
	}

	return result
}

// Log writes the failure to the log so an admin can find why a scan failed.
func (e *ScanFailed) Log(logger *slog.Logger, server *models.Server, target string) {
	serverName := ""
	if server != nil {
		serverName = server.Name
	}
	logger.Warn("image scan failed", "target", target, "server", serverName, "error_code", string(e.Code), "detail", e.Error())
}

// ScanFailedOutputTail is the last part of the raw command output, for the
// detail of a failure.
func ScanFailedOutputTail(output string) string {
	output = strings.TrimSpace(output)
	if output == "" {
		return "(no output)"
	}

	runes := []rune(output)
	if len(runes) <= 500 {
		return output
	}

	return string(runes[len(runes)-500:])
}

func e21bDockerImageRef(name, tag *string) string {
	if name == nil || *name == "" {
		return ""
	}
	if tag == nil || *tag == "" {
		return *name
	}

	return *name + ":" + *tag
}

func e21bStringValue(values ...*string) string {
	for _, value := range values {
		if value != nil && *value != "" {
			return *value
		}
	}

	return ""
}

func e21bTruncate(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}

	return string(runes[:limit])
}

// e21bMorph* are the PHP morph names that a resource_type column stores.
const (
	e21bMorphApplication        = `App\Models\Application`
	e21bMorphService            = `App\Models\Service`
	e21bMorphServiceApplication = `App\Models\ServiceApplication`
	e21bMorphServiceDatabase    = `App\Models\ServiceDatabase`
	e21bMorphPostgresql         = `App\Models\StandalonePostgresql`
	e21bMorphMysql              = `App\Models\StandaloneMysql`
	e21bMorphMariadb            = `App\Models\StandaloneMariadb`
	e21bMorphMongodb            = `App\Models\StandaloneMongodb`
	e21bMorphRedis              = `App\Models\StandaloneRedis`
	e21bMorphKeydb              = `App\Models\StandaloneKeydb`
	e21bMorphDragonfly          = `App\Models\StandaloneDragonfly`
	e21bMorphClickhouse         = `App\Models\StandaloneClickhouse`
	e21bMorphSqlite             = `App\Models\StandaloneSqlite`
)

// e21bRandomID returns a lowercase random string, like Str::random().
func e21bRandomID(length int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	seed := time.Now().UnixNano()
	var builder strings.Builder
	for index := 0; index < length; index++ {
		seed = seed*6364136223846793005 + 1442695040888963407
		builder.WriteByte(alphabet[(seed>>33)%int64(len(alphabet))])
	}

	return builder.String()
}

// RunIDLower is Str::lower(Str::random(24)).
func RunIDLower(deps Deps) string {
	return strings.ToLower(deps.newID(24))
}

// e21bScanEnabled mirrors ImageScanPolicyResolver::for()->scanEnabled: the
// server must scan, and an application must not have turned its own scan off.
func e21bScanEnabled(owner ScanOwner, server *models.Server) bool {
	if server == nil || server.Settings == nil || !server.Settings.IsImageScanEnabled {
		return false
	}

	return !owner.HasApplication || owner.ScanSettingEnabled
}

// e21bCountMedium resolves the "Count medium problems" rule of a resource
// through the instance, team, server, and app rows.
func e21bCountMedium(ctx context.Context, owner ScanOwner, server *models.Server) (bool, error) {
	resolved := false
	apply := func(row *models.ImageScanPolicy) {
		if row != nil && row.CountMedium != nil {
			resolved = *row.CountMedium
		}
	}

	instance, err := e21bPolicyRow(ctx, nil, nil)
	if err != nil {
		return false, err
	}
	apply(instance)
	teamID, err := e21bTeamID(ctx, owner)
	if err != nil {
		return false, err
	}
	if teamID != 0 {
		row, err := e21bPolicyRow(ctx, e21bStringPointer(e21bMorphTeam), &teamID)
		if err != nil {
			return false, err
		}
		apply(row)
	}
	if server != nil && server.ID != 0 {
		row, err := e21bPolicyRow(ctx, e21bStringPointer(e21bMorphServer), &server.ID)
		if err != nil {
			return false, err
		}
		apply(row)
	}
	if owner.HasApplication && owner.ID != 0 {
		row, err := e21bPolicyRow(ctx, e21bStringPointer(e21bMorphApplication), &owner.ID)
		if err != nil {
			return false, err
		}
		apply(row)
	}

	return resolved, nil
}

const (
	e21bMorphTeam   = `App\Models\Team`
	e21bMorphServer = `App\Models\Server`
)

func e21bPolicyRow(ctx context.Context, scopeType *string, scopeID *int64) (*models.ImageScanPolicy, error) {
	query := model.Query[models.ImageScanPolicy]()
	if scopeType == nil {
		query = query.WhereNull("scope_type").OrderBy("id")
	} else {
		query = query.WhereEq("scope_type", *scopeType).WhereEq("scope_id", *scopeID)
	}
	row, err := query.First(ctx)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the image scan policy: %w", err)
	}

	return &row, nil
}

func e21bStringPointer(value string) *string { return &value }

func e21bIsNotFound(err error) bool {
	var notFound interface{ IsNotFound() bool }
	if errors.As(err, &notFound) {
		return notFound.IsNotFound()
	}

	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())

	return strings.Contains(message, "not found") || strings.Contains(message, "no row")
}

// e21bIgnoreRules loads the active ignores of an owner and its "Count medium
// problems" rule.
func e21bIgnoreRules(ctx context.Context, owner ScanOwner, server *models.Server) (RelevanceRules, error) {
	ignores, err := e21bLoadIgnores(ctx, owner)
	if err != nil {
		return RelevanceRules{}, err
	}
	countMedium, err := e21bCountMedium(ctx, owner, server)
	if err != nil {
		return RelevanceRules{}, err
	}
	now := time.Now().UTC()

	return RelevanceRules{Ignores: NewIgnoreMatcher(ignores, now), CountMedium: countMedium}, nil
}

func e21bLoadIgnores(ctx context.Context, owner ScanOwner) ([]Ignore, error) {
	rows, err := model.Query[models.ImageScanIgnore]().
		WhereEq("resource_type", owner.Type).
		WhereEq("resource_id", owner.ID).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the image scan ignores of %s %d: %w", owner.Type, owner.ID, err)
	}
	ignores := make([]Ignore, 0, len(rows))
	for _, row := range rows {
		ignores = append(ignores, Ignore{
			VulnerabilityID: row.VulnerabilityID,
			Package:         row.Package,
			CreatedAt:       row.CreatedAt,
			ExpiresAt:       row.ExpiresAt,
		})
	}

	return ignores, nil
}

func e21bYAMLUnmarshal(data []byte, target any) error {
	return yaml.Unmarshal(data, target)
}

// e21bTeamID is the team of an owner, through its environment when the model
// does not carry it.
func e21bTeamID(ctx context.Context, owner ScanOwner) (int64, error) {
	if owner.TeamID != 0 {
		return owner.TeamID, nil
	}
	if owner.EnvironmentID == 0 {
		return 0, nil
	}
	environment, err := model.Find[models.Environment](ctx, owner.EnvironmentID)
	if err != nil {
		if e21bIsNotFound(err) {
			return 0, nil
		}

		return 0, fmt.Errorf("load environment %d: %w", owner.EnvironmentID, err)
	}
	project, err := model.Find[models.Project](ctx, environment.ProjectID)
	if err != nil {
		if e21bIsNotFound(err) {
			return 0, nil
		}

		return 0, fmt.Errorf("load project %d: %w", environment.ProjectID, err)
	}

	return project.TeamID, nil
}

// e21bTarget is the SSH connection of a server with its pinned host key.
func e21bTarget(ctx context.Context, server *models.Server, keyPath string) (ssh.Target, error) {
	target := ssh.Target{
		UUID:    server.UUID,
		Host:    server.IP,
		Port:    int(server.Port),
		User:    server.User,
		KeyPath: keyPath,
	}
	settings := server.Settings
	if settings == nil {
		loaded, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
		if err == nil {
			settings = &loaded
		} else if !e21bIsNotFound(err) {
			return ssh.Target{}, fmt.Errorf("load the settings of server %d: %w", server.ID, err)
		}
	}
	if settings != nil {
		if settings.SSHHostKey != nil {
			target.HostKey = *settings.SSHHostKey
		}
		target.CloudflareTunnel = settings.IsCloudflareTunnel
		target.HostKeyCheckDisabled = settings.IsSSHHostKeyCheckDisabled
		target.HostKeyCheckEnforced = settings.IsSSHHostKeyCheckEnforced
	}
	if server.IsTransferredAway() {
		target.ForceDisabled = true
	}

	return target, nil
}

// DefaultGrypeLimit and DefaultSyftLimit are the PHP parser defaults.
const (
	DefaultGrypeLimit = 5000
	DefaultSyftLimit  = 10000
)

// e21bSummaryFor is ResourceScans::summaryFor for the fields that the scan
// actions store.
func e21bSummaryFor(findings []Finding, ignores *IgnoreMatcher, eol *EOL, truncated bool) map[string]any {
	ignored := 0
	for _, finding := range findings {
		if ignores.Matches(finding) != nil {
			ignored++
		}
	}
	summary := map[string]any{
		"ignored":    ignored,
		"eol_distro": nil,
		"truncated":  truncated,
	}
	if eol != nil {
		summary["eol_distro"] = map[string]any{"name": eol.Name, "version": eol.Version}
	}

	return summary
}

// e21bFindingsFromStored decodes the findings column of a scan.
func e21bFindingsFromStored(scan *models.ImageScan) []Finding {
	if scan == nil || scan.Findings == nil {
		return nil
	}
	rows := scan.Findings.V
	findings := make([]Finding, 0, len(rows))
	for _, row := range rows {
		findings = append(findings, FindingFromArray(row))
	}

	return findings
}

// e21bBuildsImage mirrors ScanImage::buildsImage.
func e21bBuildsImage(owner ScanOwner, imageRef string) bool {
	if !owner.HasApplication {
		return false
	}
	if owner.BuildPack == models.BuildPackDockerCompose {
		return e21bComposeBuildsImage(owner, imageRef)
	}
	if owner.BuildPack != models.BuildPackDockerImage {
		return true
	}
	if owner.ImageBuildsByTeam != nil {
		return *owner.ImageBuildsByTeam
	}
	parsed, err := ParseImageRef(imageRef)
	if err != nil {
		return true
	}

	return !parsed.IsDockerOfficial()
}

// e21bComposeBuildsImage mirrors ScanImage::composeBuildsImage.
func e21bComposeBuildsImage(owner ScanOwner, imageRef string) bool {
	name := ImageName(imageRef)
	if owner.UUID != "" && strings.HasPrefix(name, strings.ToLower(owner.UUID)+"_") {
		return true
	}
	compose, err := e21bParseCompose(owner.DockerCompose)
	if err != nil || compose == nil {
		compose, err = e21bParseCompose(owner.DockerComposeRaw)
	}
	if err != nil || compose == nil {
		return false
	}
	for _, service := range e21bComposeServices(compose) {
		image := e21bMapString(service, "image")
		if service["build"] != nil && image != "" && ImageName(image) == name {
			return true
		}
	}

	return false
}

// ImageName is the image reference without tag and digest, lowercase.
func ImageName(imageRef string) string {
	name := strings.ToLower(strings.TrimSpace(strings.SplitN(imageRef, "@", 2)[0]))
	if colon := strings.LastIndex(name, ":"); colon > strings.LastIndex(name, "/") {
		name = name[:colon]
	}

	return name
}

// e21bScanDeploymentLink decides the deployment a scan row belongs to, which
// decides the current scans of an application.
func e21bScanDeploymentLink(ctx context.Context, owner ScanOwner, existing *models.ImageScan, deployment *models.ApplicationDeploymentQueue) (map[string]any, error) {
	linkedToPreview := false
	if existing != nil && existing.DeploymentQueueID != nil {
		linkedToPreview = e21bDeploymentIsPreview(ctx, *existing.DeploymentQueueID)
	}
	if deployment != nil {
		if deployment.PullRequestID != 0 && existing != nil && !linkedToPreview {
			return map[string]any{}, nil
		}

		return map[string]any{"deployment_queue_id": deployment.ID}, nil
	}
	if !owner.HasApplication || linkedToPreview {
		return map[string]any{}, nil
	}

	latest, err := e21bLatestFinishedDeployment(ctx, owner.ID)
	if err != nil {
		return nil, err
	}
	if latest == 0 || (existing != nil && existing.DeploymentQueueID != nil && *existing.DeploymentQueueID >= latest) {
		return map[string]any{}, nil
	}

	return map[string]any{"deployment_queue_id": latest}, nil
}

func e21bDeploymentIsPreview(ctx context.Context, id int64) bool {
	deployment, err := model.Find[models.ApplicationDeploymentQueue](ctx, id)
	if err != nil {
		return false
	}

	return deployment.PullRequestID != 0
}

func e21bLatestFinishedDeployment(ctx context.Context, applicationID int64) (int64, error) {
	ids, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(applicationID, 10)).
		WhereEq("pull_request_id", 0).
		WhereEq("status", "finished").
		OrderByDesc("id").
		Limit(1).
		Pluck[int64](ctx, "id")
	if err != nil {
		if e21bIsNotFound(err) {
			return 0, nil
		}

		return 0, fmt.Errorf("find the latest finished deployment of application %d: %w", applicationID, err)
	}
	if len(ids) == 0 {
		return 0, nil
	}

	return ids[0], nil
}

// e21bRunStep runs one command batch and reads the exit code of step.
func e21bRunStep(ctx context.Context, deps Deps, server *models.Server, commands []string, step string, timeout time.Duration) (ScanStepResult, error) {
	output, err := deps.remote().Run(ctx, server, commands, timeout)
	if err != nil {
		output = ""
	}
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return ScanStepResult{}, &ScanFailed{Code: models.ImageScanErrorUnknown, Detail: e21bStringPointer("step " + step + " did not report an exit code (the command did not run or the SSH connection failed), output: " + ScanFailedOutputTail(output))}
	}
	parsed := ParseScannerOutput(&trimmed)
	code, ok := parsed.ExitCodes[step]
	if !ok {
		return ScanStepResult{}, &ScanFailed{Code: models.ImageScanErrorUnknown, Detail: e21bStringPointer("step " + step + " did not report an exit code (the command did not run or the SSH connection failed), output: " + ScanFailedOutputTail(output))}
	}

	return ScanStepResult{Code: code, Size: e21bOptionalSize(parsed.Sizes[step]), Payload: parsed.Payload, ExitCodes: parsed.ExitCodes, OOM: parsed.OOM}, nil
}

// ScanStepResult is one step of a scan batch.
type ScanStepResult struct {
	Code      int
	Size      *int
	Payload   string
	ExitCodes map[string]int
	OOM       []string
}

func e21bOptionalSize(size int) *int {
	if size == 0 {
		return nil
	}

	return &size
}

// AssertSucceeded throws for a failed step. Only Docker's own OOMKilled means
// out of memory; a 137 without it was a timeout kill.
func AssertSucceeded(result ScanStepResult, step string) error {
	code, ok := result.ExitCodes[step]
	if ok && code != 0 && step != "save" && e21bContains(result.OOM, step) {
		return &ScanFailed{Code: models.ImageScanErrorOutOfMemory, Context: map[string]string{"step": step}, Detail: e21bStringPointer("step " + step + " was killed because it ran out of memory")}
	}
	if e21bIsTimeout(code) {
		return &ScanFailed{Code: models.ImageScanErrorTimeout, Context: map[string]string{"step": step}, Detail: e21bStringPointer(fmt.Sprintf("step %s exited with code %d (timeout)", step, code))}
	}
	if !ok || code != 0 {
		return &ScanFailed{Code: models.ImageScanErrorUnknown, Detail: e21bStringPointer(fmt.Sprintf("step %s exited with code %s, all exit codes: %v", step, e21bCodeText(code, ok), result.ExitCodes))}
	}

	return nil
}

func e21bCodeText(code int, ok bool) string {
	if !ok {
		return "none"
	}

	return fmt.Sprintf("%d", code)
}

func e21bIsTimeout(code int) bool {
	return code == e21bTimeoutExitCode || code == e21bTimedOutKillCode
}

func e21bContains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}

	return false
}

// ReadPayload keeps only complete lines of output over the limit.
func ReadPayload(result ScanStepResult) (string, bool) {
	payload := result.Payload
	cut := (result.Size != nil && *result.Size > OutputLimit) || len(payload) > OutputLimit
	if cut {
		if len(payload) > OutputLimit {
			payload = payload[:OutputLimit]
		}
		if last := strings.LastIndex(payload, "\n"); last >= 0 {
			payload = payload[:last]
		} else {
			payload = ""
		}
	}

	return payload, cut
}

// e21bReadPayloadLike is RefreshCandidates::payload, which cuts at the last
// newline.
func e21bReadPayloadLike(payload string, size *int) (string, bool) {
	cut := (size != nil && *size > OutputLimit) || len(payload) > OutputLimit
	if cut {
		if len(payload) > OutputLimit {
			payload = payload[:OutputLimit]
		}
		if last := strings.LastIndex(payload, "\n"); last >= 0 {
			payload = payload[:last]
		}
	}

	return payload, cut
}

// CheckDiskSpace needs image size x2 + 1 GiB on the Docker root and on the scan
// directory.
func CheckDiskSpace(ctx context.Context, deps Deps, scanner *ScannerCommands, imageSize int64) error {
	output, err := deps.remote().Run(ctx, scanner.Server, scanner.DiskFree(), e21bTimeoutDefault)
	if err != nil {
		output = ""
	}
	match := e21bDiskFreeLine.FindStringSubmatch(strings.TrimSpace(output))
	if match == nil {
		return &ScanFailed{Code: models.ImageScanErrorUnknown, Detail: e21bStringPointer("could not read the free disk space: " + ScanFailedOutputTail(output))}
	}
	rootFree := e21bParseInt(match[1])
	scanFree := e21bParseInt(match[2])
	needed := imageSize*2 + e21bDiskReserveBytes
	if rootFree < needed || scanFree < needed {
		return &ScanFailed{
			Code:    models.ImageScanErrorDiskSpace,
			Context: map[string]string{"n": fmt.Sprintf("%d", int(math.Ceil(float64(needed)/float64(e21bDiskReserveBytes))))},
			Detail:  e21bStringPointer(fmt.Sprintf("needed %d bytes, free %d and %d bytes", needed, rootFree, scanFree)),
		}
	}

	return nil
}

func e21bParseInt(value string) int64 {
	var result int64
	for _, r := range value {
		if r < '0' || r > '9' {
			continue
		}
		result = result*10 + int64(r-'0')
	}

	return result
}

// Scan servers and locks ----------------------------------------------------

// e21bServerLock is the per-server scan lock.
func e21bServerLock(server *models.Server, deps Deps) *cache.AtomicLock {
	return cache.Lock(e21bServerLockKey(server), e21bLockTTL(server))
}

func e21bServerLockKey(server *models.Server) string {
	return fmt.Sprintf("image-scan:%d", server.ID)
}

func e21bGateWaitingKey(server *models.Server) string {
	return fmt.Sprintf("image-scan:gate-waiting:%d", server.ID)
}

// e21bAcquireServerLock takes the server lock. A gate (wait > 0) marks that it
// waits so background scans leave the lock to it.
func e21bAcquireServerLock(ctx context.Context, deps Deps, server *models.Server, wait time.Duration) (func(context.Context), bool, error) {
	lock := e21bServerLock(server, deps)
	if wait <= 0 {
		waiting, err := cache.Has(ctx, e21bGateWaitingKey(server))
		if err != nil {
			return nil, false, err
		}
		if waiting {
			return nil, false, nil
		}
		acquired, err := lock.Acquire(ctx)
		if err != nil || !acquired {
			return nil, false, err
		}

		return func(ctx context.Context) { _, _ = lock.Release(ctx) }, true, nil
	}

	acquired, err := lock.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	if acquired {
		return func(ctx context.Context) { _, _ = lock.Release(ctx) }, true, nil
	}

	if err := cache.Put(ctx, e21bGateWaitingKey(server), true, wait+5*time.Second); err != nil {
		return nil, false, err
	}
	defer func() {
		_ = cache.Forget(ctx, e21bGateWaitingKey(server))
	}()
	if err := lock.Block(ctx, wait); err != nil {
		if errors.As(err, new(*cache.LockTimeoutError)) {
			return nil, false, nil
		}

		return nil, false, err
	}

	return func(ctx context.Context) { _, _ = lock.Release(ctx) }, true, nil
}

// LockWasBusy reports whether a scan could not run because the lock was busy
// and the caller retries later.
func LockWasBusy(scan *models.ImageScan) bool {
	return scan != nil && scan.ID == 0 && scan.Status == models.ImageScanFailed &&
		scan.ErrorCode != nil && *scan.ErrorCode == models.ImageScanErrorLockBusy
}

// e21bLockTTL is the longest run of one scan under the lock.
func e21bLockTTL(server *models.Server) time.Duration {
	return e21bLockTTLWithoutScanners() + e21bSBOMStepTimeout(server) + 4*GrypeStepTimeout(server)
}

func e21bLockTTLWithoutScanners() time.Duration {
	return e21bTimeoutDBUpdate + 2*e21bTimeoutDefault + e21bTimeoutPull + e21bTimeoutDefault + e21bTimeoutPackages + e21bTimeoutDefault
}

// GateScanReserveSeconds is the deploy time a gate keeps for its own scan.
func GateScanReserveSeconds(server *models.Server) time.Duration {
	return e21bSBOMStepTimeout(server) + 2*GrypeStepTimeout(server)
}

// SBOMStepTimeout is the SSH timeout of one SBOM step of a local image.
func SBOMStepTimeout(server *models.Server) time.Duration { return e21bSBOMStepTimeout(server) }

func e21bSBOMStepTimeout(server *models.Server) time.Duration {
	scanner, err := NewScannerCommands(server, "scanrun01")
	if err != nil {
		return e21bTimeoutDefault
	}

	return time.Duration(scanner.SaveTimeout()+scanner.SyftTimeout())*time.Second + e21bStepMargin
}

// RegistrySBOmStepTimeout is the SSH timeout of one SBOM step of a registry
// image.
func RegistrySBOMStepTimeout(server *models.Server) time.Duration {
	scanner, err := NewScannerCommands(server, "scanrun01")
	if err != nil {
		return e21bTimeoutDefault
	}

	return time.Duration(scanner.SyftTimeout())*time.Second + e21bStepMargin
}

// GrypeStepTimeout is the SSH timeout of one Grype run.
func GrypeStepTimeout(server *models.Server) time.Duration {
	scanner, err := NewScannerCommands(server, "scanrun01")
	if err != nil {
		return e21bTimeoutDefault
	}

	return time.Duration(scanner.GrypeTimeout())*time.Second + e21bStepMargin
}

// ProgressCacheKey is the cache key of the progress of one resource.
func ProgressCacheKey(owner ScanOwner) string {
	return "image-scan:progress:" + owner.Type + ":" + strconv.FormatInt(owner.ID, 10)
}

// LastErrorCacheKey is the cache key of the last scan error of one resource.
func LastErrorCacheKey(owner ScanOwner) string {
	return "image-scan:last-error:" + owner.Type + ":" + strconv.FormatInt(owner.ID, 10)
}

// e21bProgress writes the stage of this run and marks the resource as running.
func e21bProgress(ctx context.Context, deps Deps, owner ScanOwner, runID, stage string, startedAt time.Time, ttl time.Duration) error {
	return cache.Put(ctx, ProgressCacheKey(owner), map[string]any{
		"run_id":     runID,
		"stage":      stage,
		"started_at": startedAt.Format(time.RFC3339),
	}, ttl)
}

// e21bForgetProgress removes the progress only when it belongs to this run.
func e21bForgetProgress(ctx context.Context, owner ScanOwner, runID string) {
	value, ok, err := cache.Get[map[string]any](ctx, ProgressCacheKey(owner))
	if err != nil || !ok {
		return
	}
	if existing, _ := value["run_id"].(string); existing == runID {
		_ = cache.Forget(ctx, ProgressCacheKey(owner))
	}
}

// e21bRememberError stores the last failure of a resource for the UI.
func e21bRememberError(ctx context.Context, deps Deps, owner ScanOwner, code models.ImageScanErrorCode, context map[string]any) {
	values := map[string]any{"code": string(code), "context": context, "at": deps.now().Format(time.RFC3339)}
	_ = cache.Put(ctx, LastErrorCacheKey(owner), values, e21bLastErrorTTL)
}

// Compose helpers -----------------------------------------------------------

func e21bParseCompose(raw string) (map[string]any, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var parsed map[string]any
	if err := e21bYAMLUnmarshal([]byte(raw), &parsed); err != nil {
		return nil, err
	}

	return parsed, nil
}

func e21bComposeServices(compose map[string]any) map[string]map[string]any {
	result := map[string]map[string]any{}
	services, ok := compose["services"].(map[string]any)
	if !ok {
		return result
	}
	for name, service := range services {
		if entry, ok := service.(map[string]any); ok {
			result[name] = entry
		}
	}

	return result
}

func e21bMapString(values map[string]any, key string) string {
	value, _ := values[key].(string)

	return strings.TrimSpace(value)
}

// e21bSortFindingsByRisk sorts the findings from the highest risk.
func e21bSortFindingsByRisk(findings []Finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		return e21bRiskOf(findings[i]) > e21bRiskOf(findings[j])
	})
}

func e21bRiskOf(finding Finding) float64 {
	if finding.Risk == nil {
		return 0
	}

	return *finding.Risk
}

// e21bJSONMap is a helper for a value that stores a JSON object.
func e21bJSONMap(value map[string]any) *db.JSON[map[string]any] {
	encoded := db.NewJSON(value)

	return &encoded
}

// e21bJSONFindings stores the findings column.
func e21bJSONFindings(findings []Finding) *db.JSON[[]map[string]any] {
	rows := make([]map[string]any, 0, len(findings))
	for _, finding := range findings {
		rows = append(rows, finding.ToArray())
	}
	encoded := db.NewJSON(rows)

	return &encoded
}

// ToArray is the stored form of a finding.
func (f Finding) ToArray() map[string]any {
	return map[string]any{
		"id":         f.ID,
		"aliases":    f.Aliases,
		"severity":   f.Severity,
		"package":    f.Package,
		"version":    f.Version,
		"type":       f.Type,
		"artifactId": f.ArtifactID,
		"fixedIn":    f.FixedIn,
		"fixState":   f.FixState,
		"kev":        f.KEV,
		"epss":       f.EPSS,
		"risk":       f.Risk,
		"summary":    f.Summary,
		"layer":      f.Layer,
		"cvssScore":  f.CVSSScore,
		"title":      f.Title,
		"displayId":  f.DisplayID,
		"namespace":  f.Namespace,
		"matchType":  f.MatchType,
	}
}

// SSHScanRemote is the default ScanRemote: one batch on the server with its
// private key, like instant_remote_process().
type SSHScanRemote struct {
	Runner *ssh.Runner
}

// NewSSHScanRemote builds the SSH transport with the configured timeouts.
func NewSSHScanRemote() *SSHScanRemote {
	return &SSHScanRemote{Runner: ssh.NewRunner(ssh.DefaultOptions())}
}

// Run loads the key of the server and runs one batch.
func (r *SSHScanRemote) Run(ctx context.Context, server *models.Server, commands []string, timeout time.Duration) (string, error) {
	if len(commands) == 0 || server == nil {
		return "", nil
	}
	key, err := model.Find[models.PrivateKey](ctx, server.PrivateKeyID)
	if err != nil {
		return "", fmt.Errorf("load the private key of server %d: %w", server.ID, err)
	}
	if key.PrivateKey == nil || key.PrivateKey.Value == "" {
		return "", fmt.Errorf("server %d has no private key", server.ID)
	}
	file, err := os.CreateTemp("", "coolify-scan-key-*")
	if err != nil {
		return "", fmt.Errorf("create the key file of server %d: %w", server.ID, err)
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0o600); err != nil {
		file.Close()

		return "", fmt.Errorf("protect the key file of server %d: %w", server.ID, err)
	}
	if _, err := file.WriteString(models.FormatPrivateKey(key.PrivateKey.Value)); err != nil {
		file.Close()

		return "", fmt.Errorf("write the key file of server %d: %w", server.ID, err)
	}
	file.Close()

	target, targetErr := e21bTarget(ctx, server, file.Name())
	if targetErr != nil {
		return "", targetErr
	}
	result, err := r.Runner.Run(ctx, target, commands, ssh.RunOptions{Timeout: timeout, MaxAttempts: 1})
	if err != nil {
		return result.Stdout, err
	}

	return result.Stdout, nil
}

// Value helpers for the scan row -------------------------------------------

func e21bAnyString(value any) string {
	text, _ := value.(string)

	return text
}

func e21bAnyStringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func e21bAnyStringPointer(value any) *string {
	if value == nil {
		return nil
	}
	if pointer, ok := value.(*string); ok {
		return pointer
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}

	return &text
}

func e21bAnyInt64(value any) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case int32:
		return int64(typed)
	default:
		return 0
	}
}

func e21bAnyInt64Pointer(value any) *int64 {
	if value == nil {
		return nil
	}
	if pointer, ok := value.(*int64); ok {
		return pointer
	}
	number := e21bAnyInt64(value)

	return &number
}

func e21bAnyBool(value any) bool {
	result, _ := value.(bool)

	return result
}

func e21bAnyErrorCode(value any) *models.ImageScanErrorCode {
	if value == nil {
		return nil
	}
	if code, ok := value.(models.ImageScanErrorCode); ok {
		return &code
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}
	code := models.ImageScanErrorCode(text)

	return &code
}

func e21bAnyMapJSON(value any) *db.JSON[map[string]any] {
	if value == nil {
		return nil
	}
	if encoded, ok := value.(*db.JSON[map[string]any]); ok {
		return encoded
	}
	payload, ok := value.(map[string]any)
	if !ok {
		return nil
	}

	return e21bJSONMap(payload)
}

func e21bAnyTimePointer(value any) *time.Time {
	if value == nil {
		return nil
	}
	if pointer, ok := value.(*time.Time); ok {
		return pointer
	}
	moment, ok := value.(time.Time)
	if !ok {
		return nil
	}

	return &moment
}

func e21bPackageJSON(rows []map[string]any) db.JSON[[]map[string]any] {
	return db.NewJSON(rows)
}

// LoadScanOwner loads the resource of a scan row by its morph name.
func LoadScanOwner(ctx context.Context, resourceType string, resourceID int64) (ScanOwner, error) {
	var resource any
	switch resourceType {
	case e21bMorphApplication:
		row, err := model.Find[models.Application](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphService:
		row, err := model.Find[models.Service](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphServiceApplication:
		row, err := model.Find[models.ServiceApplication](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphServiceDatabase:
		row, err := model.Find[models.ServiceDatabase](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphPostgresql:
		row, err := model.Find[models.StandalonePostgresql](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphMysql:
		row, err := model.Find[models.StandaloneMysql](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphMariadb:
		row, err := model.Find[models.StandaloneMariadb](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphMongodb:
		row, err := model.Find[models.StandaloneMongodb](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphRedis:
		row, err := model.Find[models.StandaloneRedis](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphKeydb:
		row, err := model.Find[models.StandaloneKeydb](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphDragonfly:
		row, err := model.Find[models.StandaloneDragonfly](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphClickhouse:
		row, err := model.Find[models.StandaloneClickhouse](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	case e21bMorphSqlite:
		row, err := model.Find[models.StandaloneSqlite](ctx, resourceID)
		if err != nil {
			return ScanOwner{}, err
		}
		resource = &row
	default:
		return ScanOwner{}, fmt.Errorf("image scan: unknown resource type %q", resourceType)
	}

	return NewScanOwner(resource)
}

// CanRunScanOn is ImageRescanJob::canRunOn: the server scans, is not
// transferred away, and is functional.
func CanRunScanOn(server *models.Server) bool {
	return server != nil && server.Settings != nil && server.Settings.IsImageScanEnabled &&
		!server.IsTransferredAway() && server.IsFunctional()
}

func e21bTimePointer(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}

	return &value
}
