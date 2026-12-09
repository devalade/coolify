package serveractions

import (
	"errors"
	"regexp"
	"strings"
)

// UpdatePackage error messages, as the action returns them to the UI.
var (
	ErrPackageNameRequired = errors.New("Package name required when 'all' is false.")
	ErrInvalidPackageName  = errors.New("Invalid package name. Package names can only contain alphanumeric characters, hyphens, underscores, periods, plus signs, and colons.")
	ErrFullUpgradeOnly     = errors.New("This operating system supports only a full system upgrade. Use \"Update all packages\".")
	ErrOSNotSupported      = errors.New("OS not supported")
	ErrUnusedNotSupported  = errors.New("Coolify cannot remove unused packages on this operating system.")
)

// FullUpgradeOnly lists the package managers without a per-package upgrade.
var FullUpgradeOnly = []string{"pacman"}

var packageNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+:-]*$`)

// UpdatePackageCommands is UpdatePackage::commands(). A nil package updates
// all packages; escapedPackages is the space-separated list of escaped names.
func UpdatePackageCommands(packageManager string, escapedPackages *string) []string {
	switch packageManager {
	case "apt":
		aptOptions := "-y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold"
		upgrade := "env DEBIAN_FRONTEND=noninteractive apt-get " + aptOptions + " upgrade"
		if escapedPackages != nil {
			upgrade = "env DEBIAN_FRONTEND=noninteractive apt-get " + aptOptions + " install --only-upgrade " + *escapedPackages
		}

		return []string{
			"env DEBIAN_FRONTEND=noninteractive apt-get update -qq",
			upgrade,
		}
	case "dnf":
		if escapedPackages != nil {
			return []string{"dnf upgrade -y " + *escapedPackages}
		}

		return []string{"dnf upgrade -y"}
	case "zypper":
		if escapedPackages != nil {
			return []string{"zypper --non-interactive update " + *escapedPackages}
		}

		return []string{"zypper --non-interactive update"}
	case "pacman":
		if escapedPackages != nil {
			return nil
		}

		return []string{"pacman -Syu --noconfirm"}
	case "apk":
		commands := []string{"apk update"}
		if escapedPackages != nil {
			return append(commands, "apk upgrade "+*escapedPackages)
		}

		return append(commands, "apk upgrade")
	default:
		return nil
	}
}

// UpdatePackages validates the packages and returns the update commands.
func UpdatePackages(packageManager string, packages []string, all bool) ([]string, error) {
	if !all && len(packages) == 0 {
		return nil, ErrPackageNameRequired
	}

	if !all {
		unique := uniqueStrings(packages)
		for _, name := range unique {
			if !packageNamePattern.MatchString(name) {
				return nil, ErrInvalidPackageName
			}
		}
		packages = unique
	}

	escaped := ""
	if !all {
		quoted := make([]string, 0, len(packages))
		for _, name := range packages {
			quoted = append(quoted, quote(name))
		}
		escaped = strings.Join(quoted, " ")
	}

	if !all && containsString(FullUpgradeOnly, packageManager) {
		return nil, ErrFullUpgradeOnly
	}

	var escapedPackages *string
	if !all {
		escapedPackages = &escaped
	}
	commands := UpdatePackageCommands(packageManager, escapedPackages)
	if commands == nil {
		return nil, ErrOSNotSupported
	}

	return commands, nil
}

// RemoveUnusedPackagesCommands is RemoveUnusedPackages::commands().
func RemoveUnusedPackagesCommands(packageManager string) []string {
	switch packageManager {
	case "apt":
		return []string{"env DEBIAN_FRONTEND=noninteractive apt-get -y autoremove"}
	case "dnf":
		return []string{"dnf autoremove -y", "sh -c 'dnf remove -y --oldinstallonly || true'"}
	case "zypper":
		return []string{"zypper --non-interactive purge-kernels"}
	default:
		return nil
	}
}

// SupportsUnusedPackageRemoval is RemoveUnusedPackages::supports().
func SupportsUnusedPackageRemoval(packageManager string) bool {
	return RemoveUnusedPackagesCommands(packageManager) != nil
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}
