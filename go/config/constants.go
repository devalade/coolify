package config

import (
	"strings"

	laravelconfig "go.laravel.com/config"
)

// Constants holds the settings of config/constants.php.
type Constants struct {
	Coolify      CoolifyConstants      `json:"coolify"`
	Cloud        CloudConstants        `json:"cloud"`
	URLs         URLConstants          `json:"urls"`
	Services     ServiceConstants      `json:"services"`
	Terminal     TerminalConstants     `json:"terminal"`
	Pusher       PusherConstants       `json:"pusher"`
	Migration    MigrationConstants    `json:"migration"`
	Seeder       SeederConstants       `json:"seeder"`
	Horizon      HorizonConstants      `json:"horizon"`
	Docker       DockerConstants       `json:"docker"`
	ImageScan    ImageScanConstants    `json:"image_scan"`
	SSH          SSHConstants          `json:"ssh"`
	Invitation   InvitationConstants   `json:"invitation"`
	EmailChange  EmailChangeConstants  `json:"email_change"`
	Sentinel     SentinelConstants     `json:"sentinel"`
	GithubRunner GithubRunnerConstants `json:"github_runner"`
	Webhooks     WebhookConstants      `json:"webhooks"`
	ServerChecks ServerCheckConstants  `json:"server_checks"`
}

// CoolifyConstants identify the instance and the images and feeds it uses.
type CoolifyConstants struct {
	Version                   string `json:"version"`
	HelperVersion             string `json:"helper_version"`
	SelfHosted                bool   `json:"self_hosted"`
	Autoupdate                bool   `json:"autoupdate"`
	BaseConfigPath            string `json:"base_config_path"`
	DevDataVolume             string `json:"dev_data_volume"`
	DevBackupsVolume          string `json:"dev_backups_volume"`
	DevSeedIP                 string `json:"dev_seed_ip"`
	RegistryURL               string `json:"registry_url"`
	HelperImage               string `json:"helper_image"`
	RcloneImage               string `json:"rclone_image"`
	CDNURL                    string `json:"cdn_url"`
	VersionsURL               string `json:"versions_url"`
	UpgradeScriptURL          string `json:"upgrade_script_url"`
	ReleasesURL               string `json:"releases_url"`
	ScheduledJobsDispatchMode string `json:"scheduled_jobs_dispatch_mode"`
}

// CloudConstants hold the Coolify Cloud retention policy.
type CloudConstants struct {
	DataRetentionDays int `json:"data_retention_days"`
}

// URLConstants are the documentation links the UI shows.
type URLConstants struct {
	Docs    string `json:"docs"`
	Contact string `json:"contact"`
}

// ServiceConstants locate the service template catalogue.
type ServiceConstants struct {
	Official string `json:"official"`
	FileName string `json:"file_name"`
	CacheKey string `json:"cache_key"`
}

// TerminalConstants configure the terminal server and its console sessions.
type TerminalConstants struct {
	Protocol            string `json:"protocol"`
	Host                string `json:"host"`
	Port                string `json:"port"`
	CommandTimeout      int    `json:"command_timeout"`
	DetachKeys          string `json:"detach_keys"`
	ConsoleHistoryLines int    `json:"console_history_lines"`
}

// PusherConstants configure the browser's WebSocket client.
type PusherConstants struct {
	Host   string `json:"host"`
	Port   string `json:"port"`
	AppKey string `json:"app_key"`
}

// MigrationConstants control whether migrations run at boot.
type MigrationConstants struct {
	IsMigrationEnabled bool `json:"is_migration_enabled"`
}

// SeederConstants control whether seeders run at boot.
type SeederConstants struct {
	IsSeederEnabled      bool `json:"is_seeder_enabled"`
	IsRootUserPredefined bool `json:"is_root_user_predefined"`
}

// HorizonConstants control the worker and scheduler.
type HorizonConstants struct {
	IsHorizonEnabled   bool `json:"is_horizon_enabled"`
	IsSchedulerEnabled bool `json:"is_scheduler_enabled"`
}

// DockerConstants pin the oldest Docker version Coolify manages.
type DockerConstants struct {
	MinimumRequiredVersion string `json:"minimum_required_version"`
	StopTimeoutFlagSince   string `json:"stop_timeout_flag_since"`
}

// ImageScanConstants pin the scanner images by digest.
type ImageScanConstants struct {
	Images map[string]ScanImage `json:"images"`
}

// ScanImage is one pinned scanner image.
type ScanImage struct {
	Repo    string `json:"repo"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// SSHConstants hold the SSH timeouts, retry policy, and connection sharing.
type SSHConstants struct {
	MuxEnabled            bool   `json:"mux_enabled"`
	MuxPersistTime        int    `json:"mux_persist_time"`
	MuxHealthCheckEnabled bool   `json:"mux_health_check_enabled"`
	MuxHealthCheckTimeout int    `json:"mux_health_check_timeout"`
	MuxLockTTL            int    `json:"mux_lock_ttl"`
	MuxLockTimeout        int    `json:"mux_lock_timeout"`
	MuxOrphanMinAge       int    `json:"mux_orphan_min_age"`
	MuxOrphanReapEnabled  bool   `json:"mux_orphan_reap_enabled"`
	ConnectionTimeout     int    `json:"connection_timeout"`
	ServerInterval        int    `json:"server_interval"`
	CommandTimeout        int    `json:"command_timeout"`
	MaxRetries            int    `json:"max_retries"`
	HandshakeMaxRetries   int    `json:"handshake_max_retries"`
	RetryBaseDelay        int    `json:"retry_base_delay"`
	RetryMaxDelay         int    `json:"retry_max_delay"`
	RetryMultiplier       int    `json:"retry_multiplier"`
	HostKeyChecking       string `json:"host_key_checking"`
}

// InvitationConstants hold the invite link policy.
type InvitationConstants struct {
	Link LinkConstants `json:"link"`
}

// LinkConstants hold how long an invitation link stays valid.
type LinkConstants struct {
	ExpirationDays int `json:"expiration_days"`
}

// EmailChangeConstants hold the email change code policy.
type EmailChangeConstants struct {
	VerificationCodeExpiryMinutes int `json:"verification_code_expiry_minutes"`
}

// SentinelConstants point at the development Sentinel and its push interval.
type SentinelConstants struct {
	DevURL                   string `json:"dev_url"`
	PushForceIntervalSeconds int    `json:"push_force_interval_seconds"`
}

// GithubRunnerConstants hold the runner images and sysbox release.
type GithubRunnerConstants struct {
	Image     string          `json:"image"`
	DindImage string          `json:"dind_image"`
	Sysbox    SysboxConstants `json:"sysbox"`
}

// SysboxConstants hold the sysbox version and its checksums.
type SysboxConstants struct {
	Version   string            `json:"version"`
	Checksums map[string]string `json:"checksums"`
}

// WebhookConstants hold developer webhook targets.
type WebhookConstants struct {
	FeedbackDiscordWebhook string `json:"feedback_discord_webhook"`
	DevWebhook             string `json:"dev_webhook"`
}

// ServerCheckConstants time the batched server checks.
type ServerCheckConstants struct {
	NotificationDelayMin     int     `json:"notification_delay_min"`
	NotificationDelayMax     int     `json:"notification_delay_max"`
	NotificationDelayScaling float64 `json:"notification_delay_scaling"`
}

func constantsFromEnv(env *laravelconfig.Env, versions versions) Constants {
	registryURL := env.String("REGISTRY_URL", "docker.io")
	cdnURL := env.String("CDN_URL", "https://cdn.coollabs.io")

	commandTimeout := env.Int("SSH_COMMAND_TIMEOUT", 3600)
	if commandTimeout <= 0 {
		commandTimeout = 3600
	}

	version := env.String("COOLIFY_VERSION", "")
	if version == "" {
		version = versions.Coolify
	}

	return Constants{
		Coolify: CoolifyConstants{
			Version:                   version,
			HelperVersion:             versions.Helper,
			SelfHosted:                env.Bool("SELF_HOSTED", true),
			Autoupdate:                env.Bool("AUTOUPDATE", false),
			BaseConfigPath:            env.String("BASE_CONFIG_PATH", "/data/coolify"),
			DevDataVolume:             env.String("DEV_COOLIFY_DATA_VOLUME", "coolify_dev_coolify_data"),
			DevBackupsVolume:          env.String("DEV_COOLIFY_BACKUPS_VOLUME", "coolify_dev_backups_data"),
			DevSeedIP:                 env.String("DEV_SEED_IP", "127.0.0.1"),
			RegistryURL:               registryURL,
			HelperImage:               env.String("HELPER_IMAGE", registryURL+"/coollabsio/coolify-helper"),
			RcloneImage:               env.String("RCLONE_IMAGE", registryURL+"/rclone/rclone:1.75.2@sha256:2687085f718d3c628f7fdfb77c52a1d344332aed543110bb88088f2c70d43eb5"),
			CDNURL:                    cdnURL,
			VersionsURL:               env.String("VERSIONS_URL", cdnURL+"/coolify/versions.json"),
			UpgradeScriptURL:          env.String("UPGRADE_SCRIPT_URL", cdnURL+"/coolify/upgrade.sh"),
			ReleasesURL:               env.String("RELEASES_URL", "https://cdn.coollabs.io/coolify/releases.json"),
			ScheduledJobsDispatchMode: env.String("SCHEDULED_JOBS_DISPATCH_MODE", ""),
		},
		Cloud: CloudConstants{
			DataRetentionDays: env.Int("CLOUD_DATA_RETENTION_DAYS", 60),
		},
		URLs: URLConstants{
			Docs:    "https://coolify.io/docs",
			Contact: "https://coolify.io/docs/contact",
		},
		Services: ServiceConstants{
			Official: "https://cdn.coollabs.io/coolify/service-templates-latest.json",
			FileName: "service-templates-latest.json",
			CacheKey: "coolify:service-templates-bundle",
		},
		Terminal: TerminalConstants{
			Protocol:            env.String("TERMINAL_PROTOCOL", ""),
			Host:                env.String("TERMINAL_HOST", ""),
			Port:                env.String("TERMINAL_PORT", ""),
			CommandTimeout:      0,
			DetachKeys:          "ctrl-p,ctrl-q",
			ConsoleHistoryLines: 200,
		},
		Pusher: PusherConstants{
			Host:   env.String("PUSHER_HOST", ""),
			Port:   env.String("PUSHER_PORT", ""),
			AppKey: env.String("PUSHER_APP_KEY", ""),
		},
		Migration: MigrationConstants{
			IsMigrationEnabled: env.Bool("MIGRATION_ENABLED", true),
		},
		Seeder: SeederConstants{
			IsSeederEnabled:      env.Bool("SEEDER_ENABLED", true),
			IsRootUserPredefined: env.String("ROOT_USER_EMAIL", "") != "" && env.String("ROOT_USER_PASSWORD", "") != "",
		},
		Horizon: HorizonConstants{
			IsHorizonEnabled:   env.Bool("HORIZON_ENABLED", true),
			IsSchedulerEnabled: env.Bool("SCHEDULER_ENABLED", true),
		},
		Docker: DockerConstants{
			MinimumRequiredVersion: "24.0",
			StopTimeoutFlagSince:   "28.0.0",
		},
		ImageScan: ImageScanConstants{
			Images: map[string]ScanImage{
				"syft":   {Repo: "anchore/syft", Version: "1.55.0", Digest: "sha256:4cc92b64ca74ffca4c94d4c8fcc01f217731375300be14d0b6eeb2e82eaa110a"},
				"grype":  {Repo: "anchore/grype", Version: "0.121.0", Digest: "sha256:621d56d1d68106b787022c81546f7e0a36202a25d1239f0c20195fab8c16f7ea"},
				"regctl": {Repo: "regclient/regctl", Version: "0.11.7", Digest: "sha256:45b57933c2b67bb1e280b4baaa220ef1ab212c81268ab19589fa1e83719c7c82"},
				"init":   {Repo: "alpine", Version: "3.22.7", Digest: "sha256:2e0b81d60597f449baa56dc25d355367869d2dca4cd57e866f1e2b52af3eb55f"},
			},
		},
		SSH: SSHConstants{
			MuxEnabled:            env.Bool("MUX_ENABLED", env.Bool("SSH_MUX_ENABLED", true)),
			MuxPersistTime:        env.Int("SSH_MUX_PERSIST_TIME", 3600),
			MuxHealthCheckEnabled: env.Bool("SSH_MUX_HEALTH_CHECK_ENABLED", true),
			MuxHealthCheckTimeout: env.Int("SSH_MUX_HEALTH_CHECK_TIMEOUT", 5),
			MuxLockTTL:            env.Int("SSH_MUX_LOCK_TTL", 30),
			MuxLockTimeout:        env.Int("SSH_MUX_LOCK_TIMEOUT", 10),
			MuxOrphanMinAge:       env.Int("SSH_MUX_ORPHAN_MIN_AGE", 600),
			MuxOrphanReapEnabled:  env.Bool("SSH_MUX_ORPHAN_REAP_ENABLED", false),
			ConnectionTimeout:     10,
			ServerInterval:        20,
			CommandTimeout:        commandTimeout,
			MaxRetries:            env.Int("SSH_MAX_RETRIES", 3),
			HandshakeMaxRetries:   env.Int("SSH_HANDSHAKE_MAX_RETRIES", 5),
			RetryBaseDelay:        env.Int("SSH_RETRY_BASE_DELAY", 2),
			RetryMaxDelay:         env.Int("SSH_RETRY_MAX_DELAY", 30),
			RetryMultiplier:       env.Int("SSH_RETRY_MULTIPLIER", 2),
			HostKeyChecking:       strings.ToLower(strings.TrimSpace(env.String("SSH_HOST_KEY_CHECKING", "warn"))),
		},
		Invitation: InvitationConstants{
			Link: LinkConstants{ExpirationDays: 3},
		},
		EmailChange: EmailChangeConstants{
			VerificationCodeExpiryMinutes: 10,
		},
		Sentinel: SentinelConstants{
			DevURL:                   env.String("DEV_SENTINEL_URL", ""),
			PushForceIntervalSeconds: env.Int("SENTINEL_PUSH_FORCE_INTERVAL_SECONDS", 300),
		},
		GithubRunner: GithubRunnerConstants{
			Image:     env.String("GITHUB_RUNNER_IMAGE", "ghcr.io/actions/actions-runner:latest"),
			DindImage: env.String("GITHUB_RUNNER_DIND_IMAGE", "docker:29.8-dind"),
			Sysbox: SysboxConstants{
				Version: "0.7.1",
				Checksums: map[string]string{
					"amd64": "9d6d5484f980d0a17f86c492c1262015c2afb66280bdb97215b79fde6a0261c5",
					"arm64": "04ca894ae0b53f0fa54eaacc173ce40363c9a95ea5450f773716a84ef650a69b",
				},
			},
		},
		Webhooks: WebhookConstants{
			FeedbackDiscordWebhook: env.String("FEEDBACK_DISCORD_WEBHOOK", ""),
			DevWebhook:             env.String("SERVEO_URL", ""),
		},
		ServerChecks: ServerCheckConstants{
			NotificationDelayMin:     120,
			NotificationDelayMax:     300,
			NotificationDelayScaling: 0.2,
		},
	}
}
