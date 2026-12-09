package serverchecks

import (
	"context"
	"encoding/xml"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// PackageManager is the package tool of a server's operating system.
type PackageManager string

const (
	PackageManagerApt    PackageManager = "apt"
	PackageManagerDnf    PackageManager = "dnf"
	PackageManagerZypper PackageManager = "zypper"
	PackageManagerPacman PackageManager = "pacman"
	PackageManagerApk    PackageManager = "apk"
)

// Commands of CheckUpdates. They are unmodified, so a non-root server only
// gets the sudo prefix of parseCommandsByLineForSudo.
const (
	DnfUpgradesCommand = `LANG=C dnf repoquery -q --refresh --upgrades --latest-limit 1 --qf "%{name} %{arch} %{evr} %{repoid}\n"`

	AptSimulateUpgradeCommand = "LANG=C apt-get -s upgrade 2>/dev/null"

	AptSimulatePhasedUpgradeCommand = "LANG=C apt-get -s -o APT::Get::Always-Include-Phased-Updates=true upgrade 2>/dev/null"

	AptHeldCommand = "apt-mark showhold 2>/dev/null"

	ApkSimulateUpgradeCommand = "LANG=C apk upgrade -s 2>/dev/null"

	RpmInstalledCommand = `rpm -qa --qf "%{NAME} %{ARCH} %{VERSION}-%{RELEASE}\n"`

	PacmanCheckCommand = "sh -c 'if command -v checkupdates >/dev/null 2>&1 && command -v fakeroot >/dev/null 2>&1; then checkupdates; rc=$?; if [ $rc -eq 2 ]; then exit 0; fi; exit $rc; fi; db=$(mktemp -d) || exit 1; chmod 755 \"$db\"; ln -s /var/lib/pacman/local \"$db/local\"; if ! LANG=C pacman -Sy --dbpath \"$db\" --logfile /dev/null >/dev/null; then rm -rf \"$db\"; exit 1; fi; pacman -Qu --dbpath \"$db\" 2>/dev/null; rm -rf \"$db\"; exit 0'"

	DnfSecurityCommand = "sh -c 'LANG=C dnf updateinfo list --security -q 2>/dev/null; exit 0'"

	ZypperSecurityCommand = "sh -c 'LANG=C zypper -n -x patch --dry-run --category security 2>/dev/null; exit 0'"

	RebootCheckCommand = `sh -c 'if [ -f /var/run/reboot-required ]; then echo REBOOT=yes; exit 0; fi; if command -v needrestart >/dev/null 2>&1; then k=$(needrestart -b 2>/dev/null | sed -n "s/^NEEDRESTART-KSTA: *//p"); case "$k" in 2|3) echo REBOOT=yes; exit 0;; 1) echo REBOOT=no; exit 0;; esac; fi; if command -v dnf >/dev/null 2>&1; then o=$(LANG=C dnf needs-restarting -r 2>/dev/null); case "$o" in *"Reboot is required"*) echo REBOOT=yes; exit 0;; *"should not be necessary"*) echo REBOOT=no; exit 0;; esac; fi; if command -v zypper >/dev/null 2>&1; then zypper -q needs-rebooting >/dev/null 2>&1; rc=$?; if [ $rc -eq 102 ]; then echo REBOOT=yes; exit 0; fi; if [ $rc -eq 0 ]; then echo REBOOT=no; exit 0; fi; fi; if [ -d /var/lib/dpkg ]; then echo REBOOT=no; exit 0; fi; echo REBOOT=unknown'`

	AmazonLinuxReleaseCommand = `sh -c 'echo "CURRENT|$(rpm -q --qf "%{VERSION}" system-release 2>/dev/null)"; echo "LATEST|$(LANG=C dnf -q --releasever=latest repoquery --latest-limit 1 --qf "%{version}" system-release 2>/dev/null | tail -n 1)"; exit 0'`

	KernelsCommand = `sh -c 'echo "RUNNING|$(uname -r)"; if command -v dpkg-query >/dev/null 2>&1; then dpkg-query -W -f="\${db:Status-Abbrev}|\${Package}|\${Version}\n" "linux-image-[0-9]*" 2>/dev/null | sed -n "s/^ii *|/KERNEL|/p"; fi; if command -v rpm >/dev/null 2>&1; then rpm -q --qf "KERNEL|%{NAME}|%{VERSION}-%{RELEASE}|%{ARCH}\n" kernel-core kernel kernel-uek-core 2>/dev/null | grep "^KERNEL|"; rpm -qa --qf "KERNEL|%{NAME}|%{VERSION}-%{RELEASE}|%{ARCH}\n" "kernel6.[0-9]" "kernel6.[0-9][0-9]" 2>/dev/null; fi; if command -v grubby >/dev/null 2>&1; then b=$(grubby --default-kernel 2>/dev/null); case "$b" in */vmlinuz-*) echo "BOOT|${b##*/vmlinuz-}";; esac; elif [ -f /etc/default/grub ]; then d=$(cat /etc/default/grub /etc/default/grub.d/*.cfg 2>/dev/null | sed -n "s/^[[:space:]]*GRUB_DEFAULT=//p" | tail -n 1 | tr -d "\042\047"); if [ "$d" = saved ]; then d=$(grub-editenv list 2>/dev/null | sed -n "s/^saved_entry=//p"); fi; case "$d" in ""|0) echo "BOOT|newest";; *) r=$(printf "%s\n" "$d" | sed -n -e "s/.*with Linux \([^ ]*\).*/\1/p" -e "s/.*gnulinux-\([0-9][^>]*\)-\(advanced\|recovery\)-.*/\1/p" | head -n 1); if [ -n "$r" ]; then echo "BOOT|$r"; fi;; esac; fi; exit 0'`
)

// FullUpgradeOnly is the package managers that only support a full system
// upgrade.
var FullUpgradeOnly = []PackageManager{PackageManagerPacman}

// RiskyPackages maps the packages whose update can interrupt the server, per
// package manager.
var RiskyPackages = map[PackageManager]map[string][]string{
	PackageManagerApt: {
		"docker": {"docker-ce", "docker-ce-cli", "docker-ce-rootless-extras", "docker-buildx-plugin", "docker-compose-plugin", "containerd.io", "containerd", "runc", "docker.io"},
		"kernel": {"linux-image-*", "linux-modules-*", "linux-generic*", "linux-virtual*", "linux-aws*", "linux-azure*", "linux-gcp*", "linux-oracle*", "linux-kvm*", "linux-raspi*"},
		"system": {"libc6", "libc-bin", "systemd", "systemd-sysv", "libsystemd0", "udev", "dbus", "openssh-server", "openssh-sftp-server"},
	},
	PackageManagerDnf: {
		"docker": {"docker-ce", "docker-ce-cli", "docker-ce-rootless-extras", "docker-buildx-plugin", "docker-compose-plugin", "containerd.io", "containerd", "runc", "moby-engine", "docker"},
		"kernel": {"kernel", "kernel-core", "kernel-modules", "kernel-modules-core", "kernel-modules-extra", "kernel-uek", "kernel-uek-core", "kernel-uek-modules", "kernel6.[0-9]", "kernel6.[0-9][0-9]"},
		"system": {"glibc", "glibc-common", "glibc-langpack-*", "systemd", "systemd-libs", "systemd-udev", "dbus", "dbus-broker", "openssh-server"},
	},
	PackageManagerZypper: {
		"docker": {"docker", "docker-ce", "containerd", "runc", "docker-compose", "docker-buildx"},
		"kernel": {"kernel-default", "kernel-default-base", "kernel-azure", "kernel-kvmsmall"},
		"system": {"glibc", "systemd", "libsystemd0", "udev", "dbus-1", "openssh", "openssh-server"},
	},
	PackageManagerPacman: {
		"docker": {"docker", "containerd", "runc", "docker-compose", "docker-buildx"},
		"kernel": {"linux", "linux-lts", "linux-zen", "linux-hardened"},
		"system": {"glibc", "systemd", "systemd-libs", "dbus", "openssh"},
	},
	PackageManagerApk: {
		"docker": {"docker", "docker-engine", "docker-cli", "docker-openrc", "docker-cli-compose", "docker-cli-buildx", "containerd", "runc"},
		"kernel": {"linux-lts", "linux-virt", "linux-edge"},
		"system": {"musl", "openrc", "openssh", "openssh-server"},
	},
}

// RiskLabels explain a risky package to the user.
var RiskLabels = map[string]string{
	"docker": "Restarts Docker and the running containers",
	"kernel": "Needs a reboot to apply",
	"system": "Restarts core system services",
}

// HeldReasonLabels explain why an update is held back.
var HeldReasonLabels = map[string]string{
	"phased": "Phased rollout",
	"held":   "Held",
}

// Update is one available package update.
type Update struct {
	Package        string  `json:"package"`
	NewVersion     string  `json:"new_version,omitempty"`
	CurrentVersion string  `json:"current_version,omitempty"`
	Architecture   string  `json:"architecture,omitempty"`
	Repository     string  `json:"repository,omitempty"`
	Summary        string  `json:"summary,omitempty"`
	Description    string  `json:"description,omitempty"`
	Security       bool    `json:"security"`
	Risk           *string `json:"risk"`
	HeldReason     *string `json:"held_reason,omitempty"`
}

// Kernel is one installed kernel package.
type Kernel struct {
	Package string `json:"package"`
	Version string `json:"version"`
	Release string `json:"release"`
}

// Kernels is the kernel state of a server: the running kernel, the one that
// boots next, and every installed kernel.
type Kernels struct {
	Running   string   `json:"running"`
	Boot      *string  `json:"boot"`
	Installed []Kernel `json:"installed"`
}

// PatchResult is what CheckUpdates found.
type PatchResult struct {
	OSID            string
	PackageManager  *PackageManager
	TotalUpdates    int
	Updates         []Update
	HeldUpdates     []Update
	SecurityUpdates *int
	RebootRequired  *bool
	Kernels         *Kernels
	NewerRelease    *string
	UnparsedLines   []string
	Error           *string
	// Reachable reports the live connection check that CheckUpdates runs first.
	Reachable bool
}

// ToArray renders the result with the keys that the PHP action returns, so it
// can be stored in server_settings.patch_check_result unchanged.
func (r PatchResult) ToArray() map[string]any {
	result := map[string]any{"osId": r.OSID}
	if r.PackageManager != nil {
		result["package_manager"] = string(*r.PackageManager)
	} else {
		result["package_manager"] = nil
	}
	if r.Error != nil {
		result["error"] = *r.Error

		return result
	}
	result["total_updates"] = r.TotalUpdates
	updates := make([]any, 0, len(r.Updates))
	for _, update := range r.Updates {
		updates = append(updates, update.array())
	}
	result["updates"] = updates
	if r.HeldUpdates != nil {
		held := make([]any, 0, len(r.HeldUpdates))
		for _, update := range r.HeldUpdates {
			held = append(held, update.array())
		}
		result["held_updates"] = held
	}
	result["security_updates"] = r.SecurityUpdates
	result["reboot_required"] = r.RebootRequired
	if r.Kernels != nil {
		result["kernels"] = r.Kernels
	} else {
		result["kernels"] = nil
	}
	if r.NewerRelease != nil {
		result["newer_release"] = *r.NewerRelease
	}
	if len(r.UnparsedLines) > 0 {
		result["unparsed_lines"] = r.UnparsedLines
	}

	return result
}

// HolderReason is the reason an update is held back, when it is.
func (u Update) HolderReason() string {
	if u.HeldReason == nil {
		return ""
	}

	return *u.HeldReason
}

func (u Update) array() map[string]any {
	value := map[string]any{"package": u.Package}
	if u.NewVersion != "" {
		value["new_version"] = u.NewVersion
	}
	if u.CurrentVersion != "" {
		value["current_version"] = u.CurrentVersion
	}
	if u.Architecture != "" {
		value["architecture"] = u.Architecture
	}
	if u.Repository != "" {
		value["repository"] = u.Repository
	}
	if u.Summary != "" {
		value["summary"] = u.Summary
	}
	if u.Description != "" {
		value["description"] = u.Description
	}
	value["security"] = u.Security
	value["risk"] = u.Risk
	if u.HeldReason != nil {
		value["held_reason"] = *u.HeldReason
	}

	return value
}

// OSType normalizes the IDs that install.sh treats as the same family, so the
// package manager lookup covers Manjaro, Linux Mint, and the Asahi remix.
func OSType(osID string) string {
	switch osID {
	case "manjaro", "manjaro-arm", "endeavouros":
		return "arch"
	case "pop", "linuxmint", "zorin":
		return "ubuntu"
	case "fedora-asahi-remix":
		return "fedora"
	default:
		return osID
	}
}

// PackageManagerFor maps an operating system ID to its package manager.
func PackageManagerFor(osID string) (PackageManager, bool) {
	switch OSType(osID) {
	case "arch":
		return PackageManagerPacman, true
	case "alpine":
		return PackageManagerApk, true
	case "ubuntu", "debian", "raspbian":
		return PackageManagerApt, true
	case "centos", "fedora", "rhel", "ol", "rocky", "almalinux", "amzn":
		return PackageManagerDnf, true
	case "sles", "opensuse-leap", "opensuse-tumbleweed":
		return PackageManagerZypper, true
	default:
		return "", false
	}
}

// PatchCommand is one remote call of the update check. IgnoreError keeps the
// output of a command that exits non-zero, as instant_remote_process with
// throwError false does.
type PatchCommand struct {
	Script      string
	IgnoreError bool
}

// PatchCommands returns the remote calls of the update check for a package
// manager, in the order of CheckUpdates::handle().
func PatchCommands(manager PackageManager) ([]PatchCommand, error) {
	switch manager {
	case PackageManagerZypper:
		return []PatchCommand{
			{Script: "LANG=C zypper -tx list-updates"},
			{Script: ZypperSecurityCommand, IgnoreError: true},
		}, nil
	case PackageManagerDnf:
		return []PatchCommand{
			{Script: DnfUpgradesCommand},
			{Script: RpmInstalledCommand},
			{Script: DnfSecurityCommand, IgnoreError: true},
		}, nil
	case PackageManagerApt:
		return []PatchCommand{
			{Script: "apt-get update -qq"},
			{Script: "LANG=C apt list --upgradable 2>/dev/null"},
			{Script: AptHeldCommand, IgnoreError: true},
			{Script: AptSimulateUpgradeCommand, IgnoreError: true},
			{Script: AptSimulatePhasedUpgradeCommand, IgnoreError: true},
		}, nil
	case PackageManagerPacman:
		return []PatchCommand{{Script: PacmanCheckCommand}}, nil
	case PackageManagerApk:
		return []PatchCommand{
			{Script: "apk update -q"},
			{Script: "LANG=C apk list --upgradable 2>/dev/null"},
			{Script: ApkSimulateUpgradeCommand, IgnoreError: true},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported package manager %q", manager)
	}
}

// PatchOptions change the update check.
type PatchOptions struct {
	// CheckConnection runs a live probe first, as Server::serverStatus() does in
	// CheckUpdates. The job has already checked the stored flags.
	CheckConnection bool
}

// CheckPatches runs the update check of a server.
func CheckPatches(ctx context.Context, exec Executor, options PatchOptions) (PatchResult, error) {
	result := PatchResult{OSID: "unknown"}
	if options.CheckConnection {
		_, err := exec.Execute(ctx, []string{"ls /"}, ExecOptions{DisableMultiplexing: true, MaxAttempts: 1})
		if err != nil {
			message := "Server is not reachable or not ready."
			result.Error = &message

			return result, nil
		}
		result.Reachable = true
	}

	osRelease, err := exec.Execute(ctx, []string{"cat /etc/os-release"}, ExecOptions{})
	if err != nil {
		return errorPatchResult(result.OSID, nil, err), nil
	}
	osID := parseOSRelease(osRelease)
	result.OSID = osID

	manager, supported := PackageManagerFor(osID)
	if !supported {
		result.PackageManager = nil
		message := "Unsupported package manager"
		result.Error = &message

		return result, nil
	}
	result.PackageManager = &manager

	commands, err := PatchCommands(manager)
	if err != nil {
		return PatchResult{}, err
	}

	var outputs []string
	for _, command := range commands {
		output, commandErr := exec.Execute(ctx, []string{command.Script}, ExecOptions{})
		if commandErr != nil && !command.IgnoreError {
			return errorPatchResult(osID, &manager, commandErr), nil
		}
		outputs = append(outputs, output)
	}

	switch manager {
	case PackageManagerZypper:
		result = ParseZypperOutput(outputs[0])
		result.OSID = osID
		result.PackageManager = &manager
		if result.Error == nil {
			result = AddUpdateDetails(result, manager, ParseZypperSecurityPackages(outputs[1]))
		}
	case PackageManagerDnf:
		result = ParseDnfOutput(outputs[0], outputs[1])
		result.OSID = osID
		result.PackageManager = &manager
		result = AddUpdateDetails(result, manager, ParseDnfSecurityPackages(outputs[2]))
	case PackageManagerApt:
		list := ParseAptOutput(outputs[1])
		held := ParseAptHeldPackages(outputs[2], outputs[3], outputs[4])
		result = SeparateHeldUpdates(list, held)
		result.OSID = osID
		result.PackageManager = &manager
		result = AddUpdateDetails(result, manager, nil)
	case PackageManagerPacman:
		result = ParsePacmanOutput(outputs[0])
		result.OSID = osID
		result.PackageManager = &manager
		result = AddUpdateDetails(result, manager, nil)
	case PackageManagerApk:
		list := ParseApkOutput(outputs[1])
		result = SeparateHeldUpdates(list, ParseApkHeldPackages(list, outputs[2]))
		result.OSID = osID
		result.PackageManager = &manager
		result = AddUpdateDetails(result, manager, nil)
	}

	rebootOutput, rebootErr := exec.Execute(ctx, []string{RebootCheckCommand}, ExecOptions{})
	if rebootErr != nil {
		return errorPatchResult(osID, &manager, rebootErr), nil
	}
	result.RebootRequired = ParseRebootStatus(rebootOutput)

	kernelOutput, kernelErr := exec.Execute(ctx, []string{KernelsCommand}, ExecOptions{})
	if kernelErr != nil {
		return errorPatchResult(osID, &manager, kernelErr), nil
	}
	result.Kernels = ParseKernels(kernelOutput)
	if osID == "amzn" {
		releaseOutput, releaseErr := exec.Execute(ctx, []string{AmazonLinuxReleaseCommand}, ExecOptions{})
		if releaseErr != nil {
			return errorPatchResult(osID, &manager, releaseErr), nil
		}
		result.NewerRelease = ParseNewerAmazonLinuxRelease(releaseOutput)
	}

	return result, nil
}

func errorPatchResult(osID string, manager *PackageManager, err error) PatchResult {
	message := err.Error()

	return PatchResult{OSID: osID, PackageManager: manager, Error: &message}
}

func parseOSRelease(output string) string {
	values := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, "=") {
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		values[key] = strings.Trim(value, `"`)
	}

	return values["ID"]
}

// AddUpdateDetails marks the security updates and the risk of each update.
func AddUpdateDetails(result PatchResult, manager PackageManager, securityPackages []string) PatchResult {
	knowsSecurity := manager == PackageManagerApt || securityPackages != nil
	securityCount := 0
	for index, update := range result.Updates {
		security := false
		if manager == PackageManagerApt {
			for _, suite := range strings.Split(update.Repository, ",") {
				if strings.HasSuffix(suite, "-security") {
					security = true
				}
			}
		} else {
			for _, name := range securityPackages {
				if name == update.Package {
					security = true
				}
			}
		}
		result.Updates[index].Security = security
		result.Updates[index].Risk = RiskFor(&manager, update.Package)
		if security {
			securityCount++
		}
	}
	if knowsSecurity {
		result.SecurityUpdates = &securityCount
	} else {
		result.SecurityUpdates = nil
	}

	return result
}

// RiskFor reports which updates can interrupt the server.
func RiskFor(manager *PackageManager, packageName string) *string {
	if manager == nil {
		return nil
	}
	risks := RiskyPackages[*manager]
	for _, risk := range []string{"docker", "kernel", "system"} {
		for _, pattern := range risks[risk] {
			if matched, err := path.Match(pattern, packageName); err == nil && matched {
				value := risk

				return &value
			}
		}
	}

	return nil
}

// ParseAptOutput reads `apt list --upgradable`.
func ParseAptOutput(output string) PatchResult {
	updates := []Update{}
	for _, line := range strings.Split(output, "\n") {
		if line == "" || strings.Contains(line, "Listing...") {
			continue
		}
		match := aptListPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		updates = append(updates, Update{
			Package:        match[1],
			Repository:     match[2],
			NewVersion:     match[3],
			Architecture:   match[4],
			CurrentVersion: match[5],
		})
	}

	return PatchResult{TotalUpdates: len(updates), Updates: updates}
}

var aptListPattern = regexp.MustCompile(`^(.+?)\/(\S+)\s+(\S+)\s+(\S+)\s+\[upgradable from: (.+?)\]`)

// ParseAptHeldPackages reads the held packages and the two upgrade
// simulations. A simulation without its summary line tells nothing.
func ParseAptHeldPackages(held, upgrade, upgradeWithPhased string) map[string]string {
	installs := func(output string) []string {
		if !regexp.MustCompile(`(?m)^\d+ upgraded,`).MatchString(output) {
			return nil
		}
		matches := regexp.MustCompile(`(?m)^Inst ([^\s:]+)`).FindAllStringSubmatch(output, -1)
		names := make([]string, 0, len(matches))
		for _, match := range matches {
			names = append(names, match[1])
		}

		return names
	}
	installed := installs(upgrade)
	installedWithPhased := installs(upgradeWithPhased)
	heldPackages := map[string]string{}
	if installed != nil && installedWithPhased != nil {
		for _, name := range installedWithPhased {
			if !containsString(installed, name) {
				heldPackages[name] = "phased"
			}
		}
	}
	for _, line := range regexp.MustCompile(`(?m)^([^\s:]+)`).FindAllStringSubmatch(held, -1) {
		heldPackages[line[1]] = "held"
	}

	return heldPackages
}

// ParseApkHeldPackages reads the APK upgrade simulation. A failed simulation
// has no OK line and marks nothing.
func ParseApkHeldPackages(result PatchResult, simulation string) map[string]string {
	if !regexp.MustCompile(`(?m)^OK: `).MatchString(simulation) {
		return map[string]string{}
	}
	upgraded := []string{}
	for _, match := range regexp.MustCompile(`(?m)^\(\s*\d+/\d+\) Upgrading (\S+) \(`).FindAllStringSubmatch(simulation, -1) {
		upgraded = append(upgraded, match[1])
	}
	held := map[string]string{}
	for _, update := range result.Updates {
		if !containsString(upgraded, update.Package) {
			held[update.Package] = "held"
		}
	}

	return held
}

// SeparateHeldUpdates moves the updates the package manager does not install
// to their own list.
func SeparateHeldUpdates(result PatchResult, heldPackages map[string]string) PatchResult {
	updates := []Update{}
	held := []Update{}
	for _, update := range result.Updates {
		if reason, ok := heldPackages[update.Package]; ok {
			reasonValue := reason
			update.HeldReason = &reasonValue
			held = append(held, update)

			continue
		}
		updates = append(updates, update)
	}
	result.Updates = updates
	result.HeldUpdates = held
	result.TotalUpdates = len(updates)

	return result
}

var dnfSecurityTokenPattern = regexp.MustCompile(`^(.+)-[^-/]+-[^-/]+\.[A-Za-z0-9_]+$`)

// ParseDnfSecurityPackages reads the package names of
// `dnf updateinfo list --security` for dnf4 and dnf5.
func ParseDnfSecurityPackages(output string) []string {
	packages := []string{}
	for _, token := range strings.Fields(output) {
		if match := dnfSecurityTokenPattern.FindStringSubmatch(token); match != nil {
			if !containsString(packages, match[1]) {
				packages = append(packages, match[1])
			}
		}
	}

	return packages
}

var (
	zypperUpgradeBlock = regexp.MustCompile(`(?s)<to-upgrade>(.*?)</to-upgrade>`)
	zypperSolvable     = regexp.MustCompile(`<solvable\b[^>]*>`)
	zypperKindPackage  = regexp.MustCompile(`\bkind="package"`)
	zypperName         = regexp.MustCompile(`\bname="([^"]+)"`)
)

// ParseZypperSecurityPackages reads the packages that the security patches of
// `zypper patch --dry-run --category security` would upgrade.
func ParseZypperSecurityPackages(output string) []string {
	blocks := zypperUpgradeBlock.FindAllStringSubmatch(output, -1)
	if blocks == nil {
		return []string{}
	}
	packages := []string{}
	for _, block := range blocks {
		for _, solvable := range zypperSolvable.FindAllString(block[1], -1) {
			name := zypperName.FindStringSubmatch(solvable)
			if zypperKindPackage.MatchString(solvable) && name != nil && !containsString(packages, name[1]) {
				packages = append(packages, name[1])
			}
		}
	}

	return packages
}

// ParseDnfOutput reads `dnf repoquery --upgrades` with the installed versions.
func ParseDnfOutput(output, installed string) PatchResult {
	installedVersions := map[string]string{}
	for _, line := range strings.Split(installed, "\n") {
		parts := strings.Fields(strings.TrimSpace(line))
		if len(parts) == 3 {
			installedVersions[parts[0]+"."+parts[1]] = parts[2]
		}
	}
	byKey := map[string]int{}
	updates := []Update{}
	for _, line := range strings.Split(output, "\n") {
		parts := strings.Fields(strings.TrimSpace(line))
		if len(parts) != 4 {
			continue
		}
		packageName, architecture, newVersion, repository := parts[0], parts[1], parts[2], parts[3]
		current, ok := installedVersions[packageName+"."+architecture]
		if !ok {
			current = "unknown"
		}
		update := Update{
			Package:        packageName,
			NewVersion:     strings.TrimPrefix(newVersion, "0:"),
			Repository:     repository,
			Architecture:   architecture,
			CurrentVersion: current,
		}
		if index, seen := byKey[packageName+"."+architecture]; seen {
			updates[index] = update

			continue
		}
		byKey[packageName+"."+architecture] = len(updates)
		updates = append(updates, update)
	}

	return PatchResult{TotalUpdates: len(updates), Updates: updates}
}

// ParsePacmanOutput reads `checkupdates` or `pacman -Qu` output.
func ParsePacmanOutput(output string) PatchResult {
	updates := []Update{}
	unparsed := []string{}
	for _, line := range strings.Split(output, "\n") {
		if line == "" {
			continue
		}
		match := pacmanPattern.FindStringSubmatch(line)
		if match == nil {
			unparsed = append(unparsed, line)

			continue
		}
		updates = append(updates, Update{
			Package:        match[1],
			CurrentVersion: match[2],
			NewVersion:     match[3],
			Architecture:   "unknown",
			Repository:     "unknown",
		})
	}

	return PatchResult{TotalUpdates: len(updates), Updates: updates, UnparsedLines: unparsed}
}

var pacmanPattern = regexp.MustCompile(`^(\S+)\s+(\S+)\s+->\s+(\S+)$`)

// ParseApkOutput reads `apk list --upgradable`.
func ParseApkOutput(output string) PatchResult {
	updates := []Update{}
	for _, line := range strings.Split(output, "\n") {
		if line == "" {
			continue
		}
		match := apkPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		updates = append(updates, Update{
			Package:        match[1],
			NewVersion:     match[2],
			Architecture:   match[3],
			CurrentVersion: match[4],
		})
	}

	return PatchResult{TotalUpdates: len(updates), Updates: updates}
}

var apkPattern = regexp.MustCompile(`^(.+)-([0-9]\S*) (\S+) \{\S+\} \([^)]+\) \[upgradable from: .+?-([0-9][^\]]+)\]$`)

// zypperXML is the part of `zypper -tx list-updates` that the check reads.
type zypperXML struct {
	Updates []struct {
		Name       string `xml:"name,attr"`
		Edition    string `xml:"edition,attr"`
		EditionOld string `xml:"edition-old,attr"`
		Arch       string `xml:"arch,attr"`
		Source     struct {
			Alias string `xml:"alias,attr"`
		} `xml:"source"`
		Summary     string `xml:"summary"`
		Description string `xml:"description"`
	} `xml:"update-list>update"`
}

// ParseZypperOutput reads the XML of `zypper -tx list-updates`.
func ParseZypperOutput(output string) PatchResult {
	var parsed zypperXML
	if err := xml.Unmarshal([]byte(output), &parsed); err != nil {
		message := "Failed to parse XML output"

		return PatchResult{Error: &message}
	}
	updates := []Update{}
	for _, update := range parsed.Updates {
		updates = append(updates, Update{
			Package:        update.Name,
			NewVersion:     update.Edition,
			CurrentVersion: update.EditionOld,
			Architecture:   update.Arch,
			Repository:     update.Source.Alias,
			Summary:        update.Summary,
			Description:    update.Description,
		})
	}

	return PatchResult{TotalUpdates: len(updates), Updates: updates}
}

// ParseRebootStatus reads the REBOOT= line of the reboot check.
func ParseRebootStatus(output string) *bool {
	var status bool
	switch {
	case strings.Contains(output, "REBOOT=yes"):
		status = true
	case strings.Contains(output, "REBOOT=no"):
		status = false
	default:
		return nil
	}

	return &status
}

var (
	currentReleasePattern = regexp.MustCompile(`(?m)^CURRENT\|([0-9.]+)$`)
	latestReleasePattern  = regexp.MustCompile(`(?m)^LATEST\|([0-9.]+)$`)
)

// ParseNewerAmazonLinuxRelease reports the newest Amazon Linux 2023 release
// when it is newer than the installed one.
func ParseNewerAmazonLinuxRelease(output string) *string {
	current := currentReleasePattern.FindStringSubmatch(output)
	latest := latestReleasePattern.FindStringSubmatch(output)
	if current == nil || latest == nil || current[1] == "" || latest[1] == "" {
		return nil
	}
	if compareVersions(latest[1], current[1]) <= 0 {
		return nil
	}
	release := latest[1]
	return &release
}

// ParseKernels reads the RUNNING, KERNEL and BOOT lines of the kernel check.
func ParseKernels(output string) *Kernels {
	running := ""
	boot := ""
	installed := []Kernel{}
	for _, line := range regexp.MustCompile(`\r?\n`).Split(output, -1) {
		parts := strings.Split(strings.TrimSpace(line), "|")
		switch {
		case parts[0] == "RUNNING" && len(parts) > 1 && parts[1] != "":
			running = parts[1]
		case parts[0] == "BOOT" && len(parts) > 1 && parts[1] != "":
			boot = parts[1]
		case parts[0] == "KERNEL" && len(parts) > 2 && parts[1] != "" && parts[2] != "":
			release := ""
			if len(parts) > 3 && parts[3] != "" {
				release = parts[2] + "." + parts[3]
			} else {
				release = strings.TrimPrefix(parts[1], "linux-image-")
			}
			installed = append(installed, Kernel{Package: parts[1], Version: parts[2], Release: release})
		}
	}
	if running == "" {
		return nil
	}
	if boot == "newest" {
		newest := (*Kernel)(nil)
		for index := range installed {
			if newest == nil || versionAtLeast(installed[index].Version, newest.Version) {
				newest = &installed[index]
			}
		}
		boot = ""
		if newest != nil {
			boot = newest.Release
		}
	}
	result := &Kernels{Running: running, Installed: installed}
	if boot != "" {
		result.Boot = &boot
	}

	return result
}

// BootKernel is the installed kernel that the boot loader starts next, or nil
// when the last check could not tell.
func BootKernel(result *PatchResult) *Kernel {
	if result == nil || result.Kernels == nil || result.Kernels.Boot == nil {
		return nil
	}
	for index := range result.Kernels.Installed {
		if result.Kernels.Installed[index].Release == *result.Kernels.Boot {
			return &result.Kernels.Installed[index]
		}
	}

	return nil
}

// KernelStatus reports the state of a vulnerable kernel package after the next
// reboot, from the kernels of the last patch check.
func KernelStatus(packageName, version string, fixedIn *string, result *PatchResult) *string {
	if result == nil || result.Kernels == nil || result.Kernels.Running == "" || len(result.Kernels.Installed) == 0 {
		return nil
	}
	running := result.Kernels.Running
	var runningKernel *Kernel
	var kernel *Kernel
	for index := range result.Kernels.Installed {
		installed := &result.Kernels.Installed[index]
		if installed.Release == running {
			runningKernel = installed
		}
		if kernelHasPackage(*installed, packageName, version) {
			kernel = installed
		}
	}
	if kernel == nil || runningKernel == nil {
		return nil
	}
	bootKernel := BootKernel(result)
	if bootKernel == nil || bootKernel.Release == running {
		return nil
	}
	if kernel.Release != running {
		if kernel.Release == bootKernel.Release {
			status := "runs_after_reboot"

			return &status
		}

		return nil
	}
	if fixedIn != nil && versionAtLeast(bootKernel.Version, *fixedIn) {
		status := "fixed_after_reboot"

		return &status
	}

	return nil
}

// IsOtherKernelPackage reports whether the package belongs to an installed
// kernel that the server does not run.
func IsOtherKernelPackage(packageName, version, runningRelease string) bool {
	if runningRelease == "" {
		return false
	}
	if match := debianKernelReleasePattern.FindStringSubmatch(packageName); match != nil {
		running := runningKernelReleasePattern.FindStringSubmatch(runningRelease)

		return running != nil && match[1] != running[1]
	}
	if !isRPMKernelPackage(packageName) {
		return false
	}
	version = withoutEpoch(version)
	if suse := suseReleasePattern.FindStringSubmatch(runningRelease); suse != nil {
		return regexp.MustCompile(`\.\d+$`).ReplaceAllString(version, "") != suse[1]
	}

	return version != regexp.MustCompile(`\.[^.]+$`).ReplaceAllString(runningRelease, "")
}

var (
	debianKernelReleasePattern  = regexp.MustCompile(`^linux-.*?-(\d+\.\d+(?:\.\d+)?-\d+)(?:-|$)`)
	runningKernelReleasePattern = regexp.MustCompile(`^(\d+\.\d+(?:\.\d+)?-\d+)`)
	suseReleasePattern          = regexp.MustCompile(`^(.+)-[a-z][a-z0-9_]*$`)
	epochPattern                = regexp.MustCompile(`^\d+:`)
)

func isRPMKernelPackage(packageName string) bool {
	for _, manager := range []PackageManager{PackageManagerDnf, PackageManagerZypper} {
		if risk := RiskFor(&manager, packageName); risk != nil && *risk == "kernel" {
			return true
		}
	}

	return false
}

func kernelHasPackage(kernel Kernel, packageName, version string) bool {
	if strings.HasSuffix(packageName, "-"+kernel.Release) {
		return true
	}

	return strings.HasPrefix(packageName, "kernel") && withoutEpoch(version) == withoutEpoch(kernel.Version)
}

// FixingUpdates reports the saved updates that fix a vulnerable package.
func FixingUpdates(packageName string, result *PatchResult) []Update {
	if result == nil || result.PackageManager == nil {
		return nil
	}
	for _, manager := range FullUpgradeOnly {
		if *result.PackageManager == manager {
			return nil
		}
	}
	for _, update := range result.Updates {
		if update.Package == packageName {
			return []Update{update}
		}
	}
	flavor := kernelFlavor(packageName)
	risk := RiskFor(result.PackageManager, packageName)
	if flavor == "" || risk == nil || *risk != "kernel" {
		return nil
	}
	updates := []Update{}
	for _, update := range result.Updates {
		if update.Risk == nil || *update.Risk != "kernel" {
			continue
		}
		if kernelFlavor(update.Package) == flavor {
			updates = append(updates, update)
		}
	}

	return updates
}

var (
	kernelVersionFlavorPattern = regexp.MustCompile(`^linux-.*?-\d+\.\d+\.\d+[^-]*(?:-\d+)?-([a-z].*)$`)
	kernelMetaFlavorPattern    = regexp.MustCompile(`^linux-(?:(?:signed-|unsigned-)?image-|headers-|modules-(?:extra-)?|tools-)?([a-z][a-z0-9-]*?)(?:-(?:hwe|lts)-[\d.]+(?:-edge)?)?$`)
)

func kernelFlavor(packageName string) string {
	match := kernelVersionFlavorPattern.FindStringSubmatch(packageName)
	if match == nil {
		match = kernelMetaFlavorPattern.FindStringSubmatch(packageName)
	}
	if match == nil {
		return ""
	}
	if match[1] == "virtual" {
		return "generic"
	}

	return match[1]
}

func withoutEpoch(version string) string {
	return epochPattern.ReplaceAllString(version, "")
}

// versionAtLeast compares versions segment by segment, the way the parts that
// Coolify compares (kernel and release strings) need.
func versionAtLeast(version, minimum string) bool {
	return compareVersions(withoutEpoch(version), withoutEpoch(minimum)) >= 0
}

func compareVersions(left, right string) int {
	split := func(value string) []string {
		return strings.FieldsFunc(value, func(char rune) bool {
			return char == '.' || char == '-' || char == '_' || char == '+' || char == '~'
		})
	}
	leftParts := split(left)
	rightParts := split(right)
	for index := 0; index < len(leftParts) || index < len(rightParts); index++ {
		if index >= len(leftParts) {
			return -1
		}
		if index >= len(rightParts) {
			return 1
		}
		leftPart, rightPart := leftParts[index], rightParts[index]
		leftNumber, leftErr := parseInt(leftPart)
		rightNumber, rightErr := parseInt(rightPart)
		switch {
		case leftErr == nil && rightErr == nil:
			if leftNumber != rightNumber {
				if leftNumber < rightNumber {
					return -1
				}

				return 1
			}
		case leftErr == nil:
			return 1
		case rightErr == nil:
			return -1
		default:
			if leftPart != rightPart {
				if leftPart < rightPart {
					return -1
				}

				return 1
			}
		}
	}

	return 0
}

func parseInt(value string) (int, error) {
	if value == "" {
		return 0, fmt.Errorf("empty")
	}
	result := 0
	for _, char := range value {
		if char < '0' || char > '9' {
			return 0, fmt.Errorf("not a number")
		}
		result = result*10 + int(char-'0')
	}

	return result, nil
}

func containsString(values []string, value string) bool {
	for _, current := range values {
		if current == value {
			return true
		}
	}

	return false
}
