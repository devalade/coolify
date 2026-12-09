package serverchecks

import "time"

// ServerView is the stored state of a server that the manager reads. The job
// builds it from the model, so the decisions stay testable without a database.
type ServerView struct {
	ID                      int64
	TeamID                  int64
	UnreachableCount        int32
	HasPlaceholderIP        bool
	IsBuildServer           bool
	IsSwarmWorker           bool
	IsReachable             bool
	IsUsable                bool
	ForceDisabled           bool
	IsTransferredAway       bool
	SentinelEnabled         bool
	SentinelLive            bool
	SentinelUpdatedAt       time.Time
	SentinelVersionReported bool
	SentinelPushInterval    int32
	ServerTimezone          string
	PatchCheckFrequency     *string
	DiskUsageCheckFrequency string
	IsImageScanEnabled      bool
	ImageRescanAllowed      bool
	HasCloudResource        bool
	HasCloudProviderToken   bool
}

// ManagerOptions are the instance settings and the clock of one run.
type ManagerOptions struct {
	Now              time.Time
	InstanceTimezone string
	Cloud            bool
	// Due reports a cron window, with the dedup key of the PHP
	// shouldRunCronNow. The job backs it with the cache.
	Due func(expression, timezone, dedupKey string) bool
}

// ManagerRun is what one manager run dispatches for all servers.
type ManagerRun struct {
	CloudProviderStatusChecks []int64
	ConnectionChecks          []int64
	ServerChecks              []int64
	SentinelVersionChecks     []int64
	StorageChecks             []int64
	PatchChecks               []int64
	ImageRescans              []int64
	ImageScanDigests          []int64
}

// ManagerServerPlan is what one server needs on this run.
type ManagerServerPlan struct {
	CloudProviderStatusCheck bool
	ConnectionCheck          bool
	ServerCheck              bool
	SentinelVersionCheck     bool
	StorageCheck             bool
	PatchCheck               bool
	ImageRescan              bool
}

// Functional is Server::isFunctional on stored flags.
func Functional(isReachable, isUsable, forceDisabled, hasPlaceholderIP bool) bool {
	return isReachable && isUsable && !forceDisabled && !hasPlaceholderIP
}

// ShouldDispatchConnectionCheck reports whether the SSH check of a server can
// be skipped on this cycle. A healthy Sentinel heartbeat proves connectivity,
// but never replaces a check while the stored flags say the server is down.
func ShouldDispatchConnectionCheck(server ServerView, now time.Time, cloud bool) bool {
	if server.HasPlaceholderIP {
		return false
	}
	if server.SentinelEnabled && server.SentinelLive && server.IsReachable && server.IsUsable {
		return false
	}

	return !ShouldSkipDueToBackoff(int(server.UnreachableCount), server.ID, now.Minute(), cloud)
}

// PlanManager decides what one manager run dispatches. It returns no error:
// every decision is a stored flag.
func PlanManager(servers []ServerView, options ManagerOptions) ManagerRun {
	run := ManagerRun{}
	due := options.Due
	if due == nil {
		due = func(string, string, string) bool { return false }
	}
	checkFrequency := ServerCheckFrequency(options.Cloud)

	runCloudProviderStatusChecks := due(CloudProviderStatusCheckCron, options.InstanceTimezone, "server-cloud-provider-status-checks")
	runConnectionChecks := due(checkFrequency, options.InstanceTimezone, "server-connection-checks")

	for _, server := range servers {
		if runCloudProviderStatusChecks && server.HasCloudResource && server.HasCloudProviderToken && !server.IsTransferredAway {
			run.CloudProviderStatusChecks = append(run.CloudProviderStatusChecks, server.ID)
		}
		if runConnectionChecks && ShouldDispatchConnectionCheck(server, options.Now, options.Cloud) {
			run.ConnectionChecks = append(run.ConnectionChecks, server.ID)
		}

		plan := PlanServer(server, options, checkFrequency, due)
		if plan.ServerCheck {
			run.ServerChecks = append(run.ServerChecks, server.ID)
		}
		if plan.SentinelVersionCheck {
			run.SentinelVersionChecks = append(run.SentinelVersionChecks, server.ID)
		}
		if plan.StorageCheck {
			run.StorageChecks = append(run.StorageChecks, server.ID)
		}
		if plan.PatchCheck {
			run.PatchChecks = append(run.PatchChecks, server.ID)
		}
		if plan.ImageRescan {
			run.ImageRescans = append(run.ImageRescans, server.ID)
		}

		if server.IsImageScanEnabled && !server.IsTransferredAway &&
			due(ImageScanDigestCron(server.TeamID), options.InstanceTimezone, "image-scan-digest:"+itoa64(server.TeamID)) {
			run.ImageScanDigests = appendUnique(run.ImageScanDigests, server.TeamID)
		}
	}

	return run
}

// PlanServer decides the per-server tasks of the manager run.
func PlanServer(server ServerView, options ManagerOptions, checkFrequency string, due func(expression, timezone, dedupKey string) bool) ManagerServerPlan {
	plan := ManagerServerPlan{}
	timezone := ServerTimezone(server.ServerTimezone, options.InstanceTimezone)
	waitSeconds := WaitBeforeDoingSSHCheck(server.SentinelPushInterval)
	sentinelOutOfSync := SentinelOutOfSync(server.SentinelUpdatedAt, options.Now, waitSeconds)
	hasContainersToSync := ShouldCheckContainers(server.IsSwarmWorker, server.IsBuildServer)

	if sentinelOutOfSync && hasContainersToSync {
		if due(checkFrequency, timezone, "server-check:"+itoa64(server.ID)) {
			plan.ServerCheck = !ShouldSkipDueToBackoff(int(server.UnreachableCount), server.ID, options.Now.Minute(), options.Cloud)
		}
	}

	if server.SentinelEnabled && !server.SentinelVersionReported &&
		due(SentinelVersionCheckCron(server.ID), timezone, "sentinel-version-check-v2:"+itoa64(server.ID)) &&
		Functional(server.IsReachable, server.IsUsable, server.ForceDisabled, server.HasPlaceholderIP) {
		plan.SentinelVersionCheck = true
	}

	if sentinelOutOfSync {
		frequency := TranslateCron(server.DiskUsageCheckFrequency)
		if server.DiskUsageCheckFrequency == "" {
			frequency = "0 23 * * *"
		}
		plan.StorageCheck = due(frequency, timezone, "server-storage-check:"+itoa64(server.ID))
	}

	plan.PatchCheck = due(PatchCheckCron(server.ID, server.PatchCheckFrequency), timezone, "server-patch-check-v2:"+itoa64(server.ID))

	if server.IsImageScanEnabled && server.ImageRescanAllowed &&
		due(ImageRescanCron(server.ID), timezone, "image-rescan:"+itoa64(server.ID)) {
		plan.ImageRescan = true
	}

	return plan
}

func itoa64(value int64) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	if negative {
		digits = "-" + digits
	}

	return digits
}

func appendUnique(values []int64, value int64) []int64 {
	for _, current := range values {
		if current == value {
			return values
		}
	}

	return append(values, value)
}
