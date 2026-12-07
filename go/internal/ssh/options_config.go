package ssh

import (
	"time"

	"app/config"
)

// OptionsFromConfig maps the SSH section of config/constants.php. The stored
// values are seconds, as the PHP config keeps them.
func OptionsFromConfig(c config.SSHConstants) Options {
	return Options{
		MuxEnabled:            c.MuxEnabled,
		MuxPersistTime:        time.Duration(c.MuxPersistTime) * time.Second,
		MuxHealthCheckEnabled: c.MuxHealthCheckEnabled,
		MuxHealthCheckTimeout: time.Duration(c.MuxHealthCheckTimeout) * time.Second,
		MuxLockTTL:            time.Duration(c.MuxLockTTL) * time.Second,
		MuxLockTimeout:        time.Duration(c.MuxLockTimeout) * time.Second,
		ConnectionTimeout:     time.Duration(c.ConnectionTimeout) * time.Second,
		ServerInterval:        time.Duration(c.ServerInterval) * time.Second,
		CommandTimeout:        time.Duration(c.CommandTimeout) * time.Second,
		MaxRetries:            c.MaxRetries,
		HandshakeMaxRetries:   c.HandshakeMaxRetries,
		RetryBaseDelay:        time.Duration(c.RetryBaseDelay) * time.Second,
		RetryMaxDelay:         time.Duration(c.RetryMaxDelay) * time.Second,
		RetryMultiplier:       float64(c.RetryMultiplier),
		HostKeyChecking:       ModeFromString(c.HostKeyChecking),
	}
}
