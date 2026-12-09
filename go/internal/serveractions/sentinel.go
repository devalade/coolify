package serveractions

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/models"
)

// Sentinel constants that the PHP action and job share.
const (
	SentinelLockSeconds = 300
	// SentinelLockWaitSeconds is shorter than the 120 second timeout of the
	// check job.
	SentinelLockWaitSeconds = 90
	// SentinelStallRestartAfterSeconds is how long a running Sentinel may go
	// without a push before the check restarts it.
	SentinelStallRestartAfterSeconds = 600
	// SentinelStallRestartIntervalSeconds restarts a stalled Sentinel at most
	// once in this period.
	SentinelStallRestartIntervalSeconds = 3600
)

// SentinelTrafficOptions is the traffic analytics part of the Sentinel
// environment. CollectsTraffic is StartSentinel::collectsTraffic().
type SentinelTrafficOptions struct {
	CollectsTraffic        bool
	LogDirectory           string
	TopN                   *int32
	SampleThreshold        *int32
	Retention1hDays        *int32
	Retention1dDays        *int32
	GeoIPEnabled           bool
	GeoIPRefreshDays       *int32
	GeoIPMaxmindLicenseKey *string
	TrafficIPMode          models.TrafficIPMode
}

// SentinelOptions is the state of one Sentinel start.
type SentinelOptions struct {
	// Version is the Sentinel version to run.
	Version string
	// Restart removes the running container first.
	Restart bool
	// Token is ServerSetting::ensureValidSentinelToken().
	Token string
	// Endpoint is ServerSetting::ensureSentinelUrl().
	Endpoint string
	// CustomImage replaces the Sentinel image in development.
	CustomImage string
	Debug       bool
	IsDev       bool
	// RegistryURL is coolifyRegistryUrl(), for example docker.io.
	RegistryURL string
	// BaseConfigPath is constants.coolify.base_config_path.
	BaseConfigPath string
	// DevDataVolume and DevBackupsVolume map the testing-host volume paths.
	DevDataVolume    string
	DevBackupsVolume string

	MetricsEnabled            bool
	MetricsRefreshRateSeconds *int32
	MetricsHistoryDays        *int32
	PushIntervalSeconds       *int32
	Traffic                   SentinelTrafficOptions
}

// SentinelStart is what StartSentinel did.
type SentinelStart struct {
	Version  string
	Image    string
	EnvFile  string
	MountDir string
}

// TrafficLogDirectory is StartSentinel::trafficLogDirectory().
func TrafficLogDirectory(server *models.Server, baseConfigPath, devDataVolume, devBackupsVolume string) string {
	proxyPath := strings.TrimRight(ProxyPath(server, baseConfigPath), "/")

	return DevHostDockerPath(server, proxyPath, baseConfigPath, devDataVolume, devBackupsVolume)
}

// DevHostDockerPath maps a path under base_configuration_dir to the host path
// that the Docker daemon of the testing-host server must mount.
func DevHostDockerPath(server *models.Server, path, baseConfigPath, devDataVolume, devBackupsVolume string) string {
	if server == nil || !server.SharesDevHostDocker() {
		return path
	}

	mounts := []struct {
		containerPath string
		hostPath      string
	}{
		{baseConfigPath + "/backups", devVolumeDataPath(devBackupsVolume, "coolify_dev_backups_data")},
		{baseConfigPath, devVolumeDataPath(devDataVolume, "coolify_dev_coolify_data")},
	}
	for _, mount := range mounts {
		if path == mount.containerPath || strings.HasPrefix(path, mount.containerPath+"/") {
			return mount.hostPath + strings.TrimPrefix(path, mount.containerPath)
		}
	}

	return path
}

func devVolumeDataPath(volume, fallback string) string {
	if !volumeNamePattern.MatchString(volume) {
		volume = fallback
	}

	return "/var/lib/docker/volumes/" + volume + "/_data"
}

// StartSentinel runs the Sentinel container, as StartSentinel::start() does.
// It returns the values that the caller saves on the server.
func StartSentinel(ctx context.Context, exec Executor, server *models.Server, options SentinelOptions) (*SentinelStart, error) {
	if server.IsSwarm() || server.IsBuildServer() {
		return nil, nil
	}
	if options.Restart {
		if err := StopSentinel(ctx, exec, server); err != nil {
			return nil, err
		}
	}

	mountDir := DevHostDockerPath(server, options.BaseConfigPath+"/sentinel", options.BaseConfigPath, options.DevDataVolume, options.DevBackupsVolume)
	envFile := DevHostDockerPath(server, options.BaseConfigPath+"/sentinel.env", options.BaseConfigPath, options.DevDataVolume, options.DevBackupsVolume)

	image := options.RegistryURL + "/coollabsio/sentinel:" + options.Version
	if options.IsDev && options.CustomImage != "" {
		image = options.CustomImage
	}

	environments := sentinelEnvironments(server, options)
	content, err := sentinelEnvFileContent(environments)
	if err != nil {
		return nil, err
	}

	dockerLabels := "coolify.managed=true"
	trafficLogDirectory := TrafficLogDirectory(server, options.BaseConfigPath, options.DevDataVolume, options.DevBackupsVolume)
	trafficMount := ""
	if options.Traffic.CollectsTraffic {
		trafficMount = "-v " + quote(trafficLogDirectory+":"+trafficLogDirectory+":ro") + " "
	}
	network := ""
	if server.IsLocalhost() {
		network = " --network coolify"
	}

	// A userns-remap daemon refuses --pid host unless the container opts out
	// of remapping. On other daemons --userns host has no effect.
	dockerCommand := "docker run -d" + network + " --env-file " + envFile + " --name coolify-sentinel --restart unless-stopped -v /var/run/docker.sock:/var/run/docker.sock -v " + mountDir + ":/app/db " + trafficMount + "--userns host --pid host --health-cmd \"curl --fail http://127.0.0.1:8888/api/health || exit 1\" --health-start-period 120s --health-interval 10s --health-retries 3 --add-host=host.docker.internal:host-gateway --label " + dockerLabels + " " + image

	script := []string{
		"trap " + quote("rm -f "+envFile) + " EXIT",
		// The mode is set before the token is written, so it does not depend
		// on the umask of the server.
		"rm -f " + envFile,
		"touch " + envFile,
		"chmod 600 " + envFile,
		"echo '" + base64Encode(content) + "' | base64 -d | tee " + envFile + " > /dev/null",
		dockerCommand,
		// Docker keeps the environment in the container configuration, so
		// restarts do not read the file again.
		"rm -f " + envFile,
		"trap - EXIT",
	}

	commands := []string{
		"docker rm -f coolify-sentinel || true",
		"mkdir -p " + mountDir,
	}
	commands = append(commands, sentinelTrafficLogPreparationCommands(server, options)...)
	commands = append(commands,
		"sh -ec "+quote(strings.Join(script, "\n")),
		"chown -R 9999:root "+mountDir,
		"chmod -R 700 "+mountDir,
	)

	if _, err := exec.Execute(ctx, commands, ExecOptions{}); err != nil {
		return nil, err
	}

	return &SentinelStart{Version: options.Version, Image: image, EnvFile: content, MountDir: mountDir}, nil
}

// StopSentinel removes the Sentinel container, as StopSentinel::handle() does.
func StopSentinel(ctx context.Context, exec Executor, server *models.Server) error {
	_, err := exec.Execute(ctx, []string{"docker rm -f coolify-sentinel"}, ExecOptions{})

	return err
}

// sentinelEnvironments is the ordered environment of the container.
func sentinelEnvironments(server *models.Server, options SentinelOptions) []sentinelVariable {
	environments := []sentinelVariable{
		{Key: "TOKEN", Value: options.Token},
		{Key: "DEBUG", Value: phpBool(options.Debug)},
		{Key: "PUSH_ENDPOINT", Value: options.Endpoint},
		{Key: "PUSH_INTERVAL_SECONDS", Value: phpInt(options.PushIntervalSeconds)},
		{Key: "COLLECTOR_ENABLED", Value: phpBool(options.MetricsEnabled)},
		{Key: "COLLECTOR_REFRESH_RATE_SECONDS", Value: phpInt(options.MetricsRefreshRateSeconds)},
		{Key: "COLLECTOR_RETENTION_PERIOD_DAYS", Value: phpInt(options.MetricsHistoryDays)},
	}

	return append(environments, SentinelTrafficEnvironment(options.Traffic)...)
}

// SentinelTrafficEnvironment is StartSentinel::sentinelTrafficEnvironment().
func SentinelTrafficEnvironment(traffic SentinelTrafficOptions) []sentinelVariable {
	if !traffic.CollectsTraffic {
		return nil
	}

	mode := traffic.TrafficIPMode
	if mode == "" {
		mode = models.TrafficIPModeFull
	}

	environments := []sentinelVariable{
		{Key: "TRAFFIC_ENABLED", Value: "true"},
		{Key: "TRAFFIC_PROXY_TYPE", Value: "auto"},
		{Key: "TRAFFIC_ACCESS_LOG_PATH", Value: traffic.LogDirectory + "/access.log"},
		{Key: "TRAFFIC_TOPN", Value: phpInt(phpOr(traffic.TopN, 50))},
		{Key: "TRAFFIC_SAMPLE_THRESHOLD", Value: phpInt(traffic.SampleThreshold)},
		{Key: "TRAFFIC_RETENTION_1H_DAYS", Value: phpInt(phpOr(traffic.Retention1hDays, 30))},
		{Key: "TRAFFIC_RETENTION_1D_DAYS", Value: phpInt(phpOr(traffic.Retention1dDays, 395))},
		{Key: "GEOIP_ENABLED", Value: phpBool(traffic.GeoIPEnabled)},
		{Key: "GEOIP_REFRESH_DAYS", Value: phpInt(phpOr(traffic.GeoIPRefreshDays, 30))},
		{Key: "TRAFFIC_IP_MODE", Value: string(mode)},
	}
	if traffic.GeoIPEnabled && traffic.GeoIPMaxmindLicenseKey != nil && *traffic.GeoIPMaxmindLicenseKey != "" {
		environments = append(environments, sentinelVariable{Key: "GEOIP_MAXMIND_LICENSE_KEY", Value: *traffic.GeoIPMaxmindLicenseKey})
	}

	return environments
}

// sentinelEnvFileContent renders the env file. Docker reads it line by line, so
// a line break in a value would add a variable.
func sentinelEnvFileContent(environments []sentinelVariable) (string, error) {
	lines := make([]string, 0, len(environments))
	for _, environment := range environments {
		if strings.ContainsAny(environment.Value, "\r\n") {
			return "", fmt.Errorf("The Sentinel setting %s must not contain a line break.", environment.Key)
		}
		lines = append(lines, environment.Key+"="+environment.Value)
	}

	return strings.Join(lines, "\n") + "\n", nil
}

// sentinelTrafficLogPreparationCommands touches the access log before the
// container starts: Sentinel opens the file once and never retries.
func sentinelTrafficLogPreparationCommands(server *models.Server, options SentinelOptions) []string {
	if !server.IsTrafficAnalyticsEnabled() || !server.SupportsTrafficAnalytics() {
		return nil
	}

	directory := TrafficLogDirectory(server, options.BaseConfigPath, options.DevDataVolume, options.DevBackupsVolume)

	return []string{
		"mkdir -p " + quote(directory),
		"touch " + quote(directory+"/access.log"),
	}
}

// sentinelVariable is one env entry. A slice keeps the PHP array order.
type sentinelVariable struct {
	Key   string
	Value string
}

var volumeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

func phpBool(value bool) string {
	if value {
		return "true"
	}

	return "false"
}

// phpInt renders a nullable integer the way PHP interpolates it: null is empty.
func phpInt(value *int32) string {
	if value == nil {
		return ""
	}

	return strconv.FormatInt(int64(*value), 10)
}

// phpOr mirrors `$value ?: $fallback`.
func phpOr(value *int32, fallback int32) *int32 {
	if value == nil || *value == 0 {
		return &fallback
	}

	return value
}

// SentinelContainerState is the first line of the docker ps format of the
// check job.
type SentinelContainerState struct {
	State  string
	Status string
}

// ParseSentinelContainerState reads `State Status` and reports whether the
// container runs.
func ParseSentinelContainerState(output string) SentinelContainerState {
	state := strings.TrimSpace(output)
	fields := strings.SplitN(state, " ", 2)
	parsed := SentinelContainerState{}
	if len(fields) > 0 {
		parsed.State = fields[0]
	}
	if len(fields) > 1 {
		parsed.Status = fields[1]
	}

	return parsed
}

// SentinelCheckOptions is the state of CheckAndStartSentinelJob.
type SentinelCheckOptions struct {
	Start SentinelOptions
	// LatestVersion is get_latest_sentinel_version().
	LatestVersion string
	// WaitingSince and UpdatedAt are the server timestamps.
	WaitingSince *time.Time
	UpdatedAt    time.Time
	// PushIntervalSeconds is settings.sentinel_push_interval_seconds.
	PushIntervalSeconds *int32
	// Now is now().
	Now time.Time
	// AllowStallRestart is Cache::add of the stall restart key: true when this
	// check may restart a stalled Sentinel.
	AllowStallRestart func() bool
	// RememberPushProblem records the push error of a running Sentinel.
	RememberPushProblem func(problem string)
}

// SentinelCheckOutcome says what the check did.
type SentinelCheckOutcome struct {
	// Started is true when the check restarted the container.
	Started bool
	// RestartedVersion is the version that the restart ran, when Started.
	RestartedVersion string
	// MissingContainer is true when no container exists or it does not run.
	MissingContainer bool
}

// CheckAndStartSentinel runs CheckAndStartSentinelJob::handle() and restarts
// Sentinel when the container is missing, unhealthy, outdated, or stalled.
func CheckAndStartSentinel(ctx context.Context, exec Executor, server *models.Server, options SentinelCheckOptions) (*SentinelCheckOutcome, error) {
	outcome := &SentinelCheckOutcome{}

	status, err := exec.Execute(ctx, []string{remoteCommandWithTimeout("docker ps -a --filter 'name=^coolify-sentinel$' --format '{{.State}} {{.Status}}'", 20)}, ExecOptions{Timeout: 120 * time.Second})
	if err != nil {
		return nil, err
	}

	state := ParseSentinelContainerState(status)
	if !strings.HasPrefix(state.State, "running") {
		outcome.MissingContainer = true

		return outcome, startSentinelForCheck(ctx, exec, server, options, outcome)
	}
	if strings.Contains(state.Status, "(unhealthy)") {
		if options.RememberPushProblem != nil {
			options.RememberPushProblem("The Sentinel container was unhealthy. Coolify restarted it.")
		}

		return outcome, startSentinelForCheck(ctx, exec, server, options, outcome)
	}

	output, err := exec.Execute(ctx, []string{
		remoteCommandWithTimeout("docker exec coolify-sentinel sh -c 'curl -s --max-time 5 http://127.0.0.1:8888/api/version; echo; printf \"Authorization: Bearer %s\\n\" \"$TOKEN\" | curl -sf --max-time 5 -H @- http://127.0.0.1:8888/api/push-status || true'", 20),
	}, ExecOptions{Timeout: 120 * time.Second})
	if err != nil {
		// The PHP call passes throwError=false, so a failed curl reads as empty.
		output = ""
	}
	runningVersion, pushStatus := splitFirstLine(output)
	rememberSentinelPushError(pushStatus, options.RememberPushProblem)

	if runningVersion != "" && compareVersions(strings.TrimSpace(runningVersion), options.LatestVersion) < 0 {
		return outcome, startSentinelForCheck(ctx, exec, server, options, outcome)
	}

	if sentinelIsStalled(options) && (options.AllowStallRestart == nil || options.AllowStallRestart()) {
		return outcome, startSentinelForCheck(ctx, exec, server, options, outcome)
	}

	return outcome, nil
}

func startSentinelForCheck(ctx context.Context, exec Executor, server *models.Server, options SentinelCheckOptions, outcome *SentinelCheckOutcome) error {
	start := options.Start
	start.Version = options.LatestVersion
	start.Restart = true
	if _, err := StartSentinel(ctx, exec, server, start); err != nil {
		return err
	}
	outcome.Started = true
	outcome.RestartedVersion = options.LatestVersion

	return nil
}

func sentinelIsStalled(options SentinelCheckOptions) bool {
	lastSignOfLife := options.WaitingSince
	if lastSignOfLife == nil {
		updated := options.UpdatedAt
		lastSignOfLife = &updated
	}
	if lastSignOfLife == nil {
		return true
	}

	stallAfter := SentinelStallRestartAfterSeconds
	if options.PushIntervalSeconds != nil {
		if wait := int(*options.PushIntervalSeconds) * 3; wait > stallAfter {
			stallAfter = wait
		}
	}

	return lastSignOfLife.Before(options.Now.Add(-time.Duration(stallAfter) * time.Second))
}

func rememberSentinelPushError(pushStatus string, remember func(string)) {
	if remember == nil || strings.TrimSpace(pushStatus) == "" {
		return
	}
	failures, lastError := pushStatusFields(strings.TrimSpace(pushStatus))
	if failures < 1 || lastError == "" {
		return
	}

	remember("Sentinel cannot push to Coolify: " + lastError)
}

func splitFirstLine(output string) (string, string) {
	output = strings.TrimSpace(output)
	if index := strings.IndexByte(output, '\n'); index >= 0 {
		return output[:index], strings.TrimSpace(output[index+1:])
	}

	return output, ""
}

// compareVersions compares dotted versions like PHP's version_compare for the
// common numeric case. It returns -1, 0, or 1.
func compareVersions(first, second string) int {
	firstParts := strings.Split(first, ".")
	secondParts := strings.Split(second, ".")
	length := len(firstParts)
	if len(secondParts) > length {
		length = len(secondParts)
	}
	for index := 0; index < length; index++ {
		firstPart, secondPart := "0", "0"
		if index < len(firstParts) {
			firstPart = firstParts[index]
		}
		if index < len(secondParts) {
			secondPart = secondParts[index]
		}
		firstNumber, firstErr := strconv.Atoi(numericPrefix(firstPart))
		secondNumber, secondErr := strconv.Atoi(numericPrefix(secondPart))
		if firstErr == nil && secondErr == nil {
			if firstNumber < secondNumber {
				return -1
			}
			if firstNumber > secondNumber {
				return 1
			}

			continue
		}
		if firstPart < secondPart {
			return -1
		}
		if firstPart > secondPart {
			return 1
		}
	}

	return 0
}

func numericPrefix(value string) string {
	end := 0
	for end < len(value) && value[end] >= '0' && value[end] <= '9' {
		end++
	}

	return value[:end]
}

// remoteCommandWithTimeout is remoteCommandWithTimeout() of the PHP helpers.
func remoteCommandWithTimeout(command string, seconds int) string {
	return "timeout -k 5s " + strconv.Itoa(seconds) + "s " + command
}

// pushStatusFields reads consecutive_failures and last_error from the push
// status JSON. Unreadable JSON has no failures.
func pushStatusFields(raw string) (int, string) {
	var status map[string]any
	if err := json.Unmarshal([]byte(raw), &status); err != nil {
		return 0, ""
	}

	failures := 0
	switch value := status["consecutive_failures"].(type) {
	case float64:
		failures = int(value)
	case string:
		failures, _ = strconv.Atoi(value)
	}

	lastError, _ := status["last_error"].(string)

	return failures, strings.TrimSpace(lastError)
}
