package ssh

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Target is everything an SSH command needs about a server: where it is, who
// to log in as, which key file to use, and the host key settings that decide
// whether the server is verified.
type Target struct {
	UUID                 string
	Host                 string
	Port                 int
	User                 string
	KeyPath              string
	HostKey              string
	ConnectionTimeout    time.Duration
	ServerInterval       time.Duration
	CloudflareTunnel     bool
	HostKeyCheckDisabled bool
	HostKeyCheckEnforced bool
	ForceDisabled        bool
}

// Validate rejects a target that cannot produce a safe command line. The user
// and the host must not start with "-", because ssh reads such an argument as
// an option, also after it is quoted.
func (t Target) Validate() error {
	if strings.TrimSpace(t.UUID) == "" || strings.ContainsAny(t.UUID, "/\\") {
		return errors.New("ssh: the server UUID is empty or contains a path separator")
	}
	if strings.TrimSpace(t.Host) == "" {
		return errors.New("ssh: the server address is empty")
	}
	if strings.HasPrefix(t.Host, "-") {
		return errors.New(`The SSH user and the server IP must not start with "-".`)
	}
	if strings.TrimSpace(t.User) == "" {
		return errors.New("ssh: the SSH user is empty")
	}
	if strings.HasPrefix(t.User, "-") {
		return errors.New(`The SSH user and the server IP must not start with "-".`)
	}
	if t.Port < 0 || t.Port > 65535 {
		return fmt.Errorf("ssh: the port %d is invalid", t.Port)
	}
	if strings.TrimSpace(t.KeyPath) == "" {
		return errors.New("ssh: the private key path is empty")
	}

	return nil
}

// IsNonRoot reports whether Coolify logs in as a user other than root, which
// changes how remote commands are prefixed.
func (t Target) IsNonRoot() bool {
	return t.User != "root"
}

func (t Target) port() int {
	if t.Port == 0 {
		return 22
	}

	return t.Port
}

func (t Target) connectionTimeout(options Options) time.Duration {
	if t.ConnectionTimeout > 0 {
		return t.ConnectionTimeout
	}

	return options.ConnectionTimeout
}

func (t Target) serverInterval(options Options) time.Duration {
	if t.ServerInterval > 0 {
		return t.ServerInterval
	}

	return options.ServerInterval
}

// hostKeyMode resolves the mode of this server: an instance setting, made
// weaker by the server's off flag or stricter by its enforce flag. A team can
// never become weaker than an instance "off".
func (r *Runner) hostKeyMode(t Target) Mode {
	if r.options.HostKeyChecking == ModeOff || t.HostKeyCheckDisabled {
		return ModeOff
	}
	if r.options.HostKeyChecking == ModeEnforce || t.HostKeyCheckEnforced {
		return ModeEnforce
	}

	return ModeWarn
}

// userAtHost is the quoted "user@host" argument. ssh and scp read an argument
// that starts with "-" as an option, which Validate rejects.
func (t Target) userAtHost() (string, error) {
	if err := t.Validate(); err != nil {
		return "", err
	}

	return shellQuote(t.User) + "@" + shellQuote(t.Host), nil
}
