package ssh

import (
	"os"
	"strings"
	"time"
)

// Mode is how a connection checks the host key of a server: warn connects and
// reports a changed key, enforce refuses it, and off trusts every key.
type Mode string

const (
	ModeWarn    Mode = "warn"
	ModeEnforce Mode = "enforce"
	ModeOff     Mode = "off"
)

// Paths that the PHP application stores SSH state under, inside the container.
const (
	DefaultStorageDir    = "/var/www/html/storage/app"
	DefaultMuxDir        = DefaultStorageDir + "/ssh/mux"
	DefaultKnownHostsDir = DefaultStorageDir + "/ssh/known_hosts"
	DefaultKeysDir       = DefaultStorageDir + "/ssh/keys"
)

// Options are the SSH limits and timeouts of config/constants.php. A zero
// value means "use the default" for every field except MuxEnabled, which
// DefaultOptions sets to true.
type Options struct {
	MuxEnabled              bool
	MuxPersistTime          time.Duration
	MuxHealthCheckEnabled   bool
	MuxHealthCheckTimeout   time.Duration
	MuxLockTTL              time.Duration
	MuxLockTimeout          time.Duration
	MuxEstablishTimeout     time.Duration
	MuxDir                  string
	KnownHostsDir           string
	ConnectionTimeout       time.Duration
	ServerInterval          time.Duration
	CommandTimeout          time.Duration
	MaxRetries              int
	HandshakeMaxRetries     int
	RetryBaseDelay          time.Duration
	RetryMaxDelay           time.Duration
	RetryMultiplier         float64
	HostKeyChecking         Mode
	HostKeyScanMaxTimeout   time.Duration
	KnownHostsDirPermission os.FileMode
}

// DefaultOptions are the values of config/constants.php with its defaults.
func DefaultOptions() Options {
	return Options{
		MuxEnabled:              true,
		MuxPersistTime:          3600 * time.Second,
		MuxHealthCheckEnabled:   true,
		MuxHealthCheckTimeout:   5 * time.Second,
		MuxLockTTL:              30 * time.Second,
		MuxLockTimeout:          10 * time.Second,
		MuxEstablishTimeout:     60 * time.Second,
		MuxDir:                  DefaultMuxDir,
		KnownHostsDir:           DefaultKnownHostsDir,
		ConnectionTimeout:       10 * time.Second,
		ServerInterval:          20 * time.Second,
		CommandTimeout:          3600 * time.Second,
		MaxRetries:              3,
		HandshakeMaxRetries:     5,
		RetryBaseDelay:          2 * time.Second,
		RetryMaxDelay:           30 * time.Second,
		RetryMultiplier:         2,
		HostKeyChecking:         ModeWarn,
		HostKeyScanMaxTimeout:   30 * time.Second,
		KnownHostsDirPermission: 0o700,
	}
}

// withDefaults fills a field that the caller left empty. Booleans are not
// filled, because false is a real setting for them.
func (o Options) withDefaults() Options {
	defaults := DefaultOptions()
	if o.MuxPersistTime <= 0 {
		o.MuxPersistTime = defaults.MuxPersistTime
	}
	if o.MuxHealthCheckTimeout <= 0 {
		o.MuxHealthCheckTimeout = defaults.MuxHealthCheckTimeout
	}
	if o.MuxLockTTL <= 0 {
		o.MuxLockTTL = defaults.MuxLockTTL
	}
	if o.MuxLockTimeout <= 0 {
		o.MuxLockTimeout = defaults.MuxLockTimeout
	}
	if o.MuxEstablishTimeout <= 0 {
		o.MuxEstablishTimeout = defaults.MuxEstablishTimeout
	}
	if o.MuxDir == "" {
		o.MuxDir = defaults.MuxDir
	}
	if o.KnownHostsDir == "" {
		o.KnownHostsDir = defaults.KnownHostsDir
	}
	if o.ConnectionTimeout <= 0 {
		o.ConnectionTimeout = defaults.ConnectionTimeout
	}
	if o.ServerInterval <= 0 {
		o.ServerInterval = defaults.ServerInterval
	}
	if o.CommandTimeout <= 0 {
		o.CommandTimeout = defaults.CommandTimeout
	}
	if o.MaxRetries <= 0 {
		o.MaxRetries = defaults.MaxRetries
	}
	if o.HandshakeMaxRetries <= 0 {
		o.HandshakeMaxRetries = defaults.HandshakeMaxRetries
	}
	if o.RetryBaseDelay <= 0 {
		o.RetryBaseDelay = defaults.RetryBaseDelay
	}
	if o.RetryMaxDelay <= 0 {
		o.RetryMaxDelay = defaults.RetryMaxDelay
	}
	if o.RetryMultiplier <= 0 {
		o.RetryMultiplier = defaults.RetryMultiplier
	}
	if o.HostKeyChecking == "" {
		o.HostKeyChecking = defaults.HostKeyChecking
	} else {
		o.HostKeyChecking = ModeFromString(string(o.HostKeyChecking))
	}
	if o.HostKeyScanMaxTimeout <= 0 {
		o.HostKeyScanMaxTimeout = defaults.HostKeyScanMaxTimeout
	}
	if o.KnownHostsDirPermission == 0 {
		o.KnownHostsDirPermission = defaults.KnownHostsDirPermission
	}

	return o
}

// ModeFromString reads SSH_HOST_KEY_CHECKING. A mistyped value falls back to
// warn, as the PHP helper does.
func ModeFromString(value string) Mode {
	switch Mode(strings.ToLower(strings.TrimSpace(value))) {
	case ModeOff:
		return ModeOff
	case ModeEnforce:
		return ModeEnforce
	default:
		return ModeWarn
	}
}

// IsKnownMode reports whether value is one of the three modes. The PHP helper
// logs a warning for any other value.
func IsKnownMode(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case string(ModeWarn), string(ModeEnforce), string(ModeOff):
		return true
	default:
		return false
	}
}
