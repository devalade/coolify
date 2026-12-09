package serveractions

import (
	"errors"
	"regexp"
)

// Automatic security update constants.
const (
	AptConfigFile             = "/etc/apt/apt.conf.d/52coolify-unattended-upgrades"
	AptTimerDropInDirectory   = "/etc/systemd/system/apt-daily-upgrade.timer.d"
	AptServiceDropInDirectory = "/etc/systemd/system/apt-daily-upgrade.service.d"
	DnfConfigFile             = "/etc/dnf/automatic.conf"
)

// SecurityUpdateTimePattern is the accepted HH:MM time.
var SecurityUpdateTimePattern = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// ErrInvalidSecurityUpdateTime is returned for a time outside HH:MM.
var ErrInvalidSecurityUpdateTime = errors.New("The time must be in HH:MM format (00:00 to 23:59).")

// ErrSecurityUpdatesUnsupported is returned for a package manager without
// automatic security updates.
var ErrSecurityUpdatesUnsupported = errors.New("Automatic security updates are not supported for this package manager.")

// SupportsSecurityUpdates is ConfigureAutomaticSecurityUpdates::supportFor().
func SupportsSecurityUpdates(packageManager string) bool {
	return packageManager == "apt" || packageManager == "dnf"
}

// SecurityUpdateCommands is ConfigureAutomaticSecurityUpdates::commands().
func SecurityUpdateCommands(packageManager string, enabled bool, time string) ([]string, error) {
	switch packageManager {
	case "apt":
		if enabled {
			return aptEnableCommands(time), nil
		}

		return aptDisableCommands(), nil
	case "dnf":
		if enabled {
			return dnfEnableCommands(time), nil
		}

		return dnfDisableCommands(), nil
	default:
		return nil, ErrSecurityUpdatesUnsupported
	}
}

// ConfiguredCheckCommand prints CONFIGURED=yes when the server has the current
// enabled configuration, else CONFIGURED=no.
func ConfiguredCheckCommand(packageManager, time string) (string, error) {
	timerDropIn := base64Encode(TimerDropIn(time))

	switch packageManager {
	case "apt":
		return "sh -c 'if command -v unattended-upgrade >/dev/null 2>&1" +
			" && echo " + base64Encode(AptConfig()) + " | base64 -d | cmp -s - " + AptConfigFile +
			" && echo " + timerDropIn + " | base64 -d | cmp -s - " + AptTimerDropInDirectory + "/coolify.conf" +
			" && echo " + base64Encode(ServiceDropIn()) + " | base64 -d | cmp -s - " + AptServiceDropInDirectory + "/coolify.conf" +
			" && systemctl is-enabled --quiet apt-daily.timer && systemctl is-enabled --quiet apt-daily-upgrade.timer; then echo CONFIGURED=yes; else echo CONFIGURED=no; fi'", nil
	case "dnf":
		return "sh -c '" + DnfTimerSelection() +
			"if grep -qx \"upgrade_type = security\" " + DnfConfigFile + " 2>/dev/null" +
			" && grep -qx \"apply_updates = yes\" " + DnfConfigFile +
			" && echo " + timerDropIn + " | base64 -d | cmp -s - /etc/systemd/system/$t.d/coolify.conf" +
			" && systemctl is-enabled --quiet $t; then echo CONFIGURED=yes; else echo CONFIGURED=no; fi'", nil
	default:
		return "", ErrSecurityUpdatesUnsupported
	}
}

// AptConfig is the Coolify unattended-upgrades file.
func AptConfig() string {
	return `// Managed by Coolify: install security updates only.
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
#clear Unattended-Upgrade::Allowed-Origins;
#clear Unattended-Upgrade::Origins-Pattern;
Unattended-Upgrade::Origins-Pattern {
    "origin=Debian,codename=${distro_codename}-security,label=Debian-Security";
    "origin=Debian,codename=${distro_codename},label=Debian-Security";
    "origin=Ubuntu,archive=${distro_codename}-security";
    "origin=UbuntuESMApps,archive=${distro_codename}-apps-security";
    "origin=UbuntuESM,archive=${distro_codename}-infra-security";
};
`
}

// TimerDropIn is the systemd timer drop-in that sets the update time.
func TimerDropIn(time string) string {
	return "[Timer]\nOnCalendar=\nOnCalendar=*-*-* " + time + "\nRandomizedDelaySec=0\n"
}

// ServiceDropIn refreshes the package lists before the upgrade run. The `-`
// keeps the run going with the old lists when the refresh fails.
func ServiceDropIn() string {
	return "[Service]\nExecStartPre=-/usr/bin/apt-get -qq update\n"
}

// DnfTimerSelection sets $t to the timer unit of the installed dnf-automatic.
func DnfTimerSelection() string {
	return "t=dnf-automatic.timer; if [ -e /usr/lib/systemd/system/dnf5-automatic.timer ]; then t=dnf5-automatic.timer; fi; "
}

func aptEnableCommands(time string) []string {
	dropIn := AptTimerDropInDirectory + "/coolify.conf"
	serviceDropIn := AptServiceDropInDirectory + "/coolify.conf"

	return []string{
		"sh -c 'command -v unattended-upgrade >/dev/null 2>&1 || { apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y unattended-upgrades; }'",
		"mkdir -p " + AptTimerDropInDirectory + " " + AptServiceDropInDirectory,
		"echo '" + base64Encode(AptConfig()) + "' | base64 -d | tee " + AptConfigFile + " > /dev/null",
		"echo '" + base64Encode(TimerDropIn(time)) + "' | base64 -d | tee " + dropIn + " > /dev/null",
		"echo '" + base64Encode(ServiceDropIn()) + "' | base64 -d | tee " + serviceDropIn + " > /dev/null",
		"chmod 644 " + AptConfigFile + " " + dropIn + " " + serviceDropIn,
		"systemctl daemon-reload",
		"systemctl enable --now apt-daily.timer apt-daily-upgrade.timer",
	}
}

func aptDisableCommands() []string {
	return []string{
		"rm -f " + AptConfigFile + " " + AptTimerDropInDirectory + "/coolify.conf " + AptServiceDropInDirectory + "/coolify.conf",
		"systemctl daemon-reload",
	}
}

func dnfEnableCommands(time string) []string {
	dropIn := base64Encode(TimerDropIn(time))

	return []string{
		"dnf install -y dnf-automatic",
		"sh -c 'set -e; f=" + DnfConfigFile + "; touch $f; " +
			"sed -i -E \"/^[[:space:]]*(upgrade_type|apply_updates)[[:space:]]*=/d\" $f; " +
			"grep -q \"^\\[commands\\]\" $f || printf \"\\n[commands]\\n\" >> $f; " +
			"sed -i -e \"/^\\[commands\\]/a upgrade_type = security\" -e \"/^\\[commands\\]/a apply_updates = yes\" $f; " +
			"chmod 644 $f'",
		"sh -c 'set -e; " + DnfTimerSelection() +
			"mkdir -p /etc/systemd/system/$t.d; " +
			"echo " + dropIn + " | base64 -d > /etc/systemd/system/$t.d/coolify.conf; " +
			"chmod 644 /etc/systemd/system/$t.d/coolify.conf; " +
			"systemctl daemon-reload; systemctl enable --now $t'",
	}
}

func dnfDisableCommands() []string {
	return []string{
		"sh -c 'set -e; " + DnfTimerSelection() +
			"if [ -e /usr/lib/systemd/system/$t ]; then systemctl disable --now $t; fi; " +
			"rm -f /etc/systemd/system/$t.d/coolify.conf; systemctl daemon-reload'",
	}
}
