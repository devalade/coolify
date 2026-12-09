package serverchecks_test

import (
	"testing"

	"app/internal/serverchecks"
)

func TestParsePacmanOutput(t *testing.T) {
	result := serverchecks.ParsePacmanOutput("libarchive 3.8.9-1 -> 3.8.10-1\nzlib 1:1.3.2-3 -> 1:1.3.2-4\n")
	if result.TotalUpdates != 2 || len(result.Updates) != 2 {
		t.Fatalf("result = %+v", result)
	}
	want := serverchecks.Update{Package: "libarchive", CurrentVersion: "3.8.9-1", NewVersion: "3.8.10-1", Architecture: "unknown", Repository: "unknown"}
	if result.Updates[0] != want {
		t.Fatalf("update = %+v, want %+v", result.Updates[0], want)
	}
}

func TestParseDnfOutput(t *testing.T) {
	upgrades := "acl x86_64 2.4.0-1.el9_8 baseos\n\nopenssl x86_64 1:3.5.8-2.el9_8 baseos\n\npython3.11 x86_64 3.11.13-1.el9 appstream\n\n"
	installed := "acl x86_64 2.3.1-3.el9\nopenssl x86_64 3.0.1-41.el9_0\nbash x86_64 5.1.8-4.el9\n"

	result := serverchecks.ParseDnfOutput(upgrades, installed)
	if result.TotalUpdates != 3 {
		t.Fatalf("total = %d", result.TotalUpdates)
	}
	want := []serverchecks.Update{
		{Package: "acl", NewVersion: "2.4.0-1.el9_8", Repository: "baseos", Architecture: "x86_64", CurrentVersion: "2.3.1-3.el9"},
		{Package: "openssl", NewVersion: "1:3.5.8-2.el9_8", Repository: "baseos", Architecture: "x86_64", CurrentVersion: "3.0.1-41.el9_0"},
		{Package: "python3.11", NewVersion: "3.11.13-1.el9", Repository: "appstream", Architecture: "x86_64", CurrentVersion: "unknown"},
	}
	for index, expected := range want {
		if result.Updates[index] != expected {
			t.Fatalf("update %d = %+v, want %+v", index, result.Updates[index], expected)
		}
	}
}

func TestAptSecurityAndRisk(t *testing.T) {
	output := "Listing... Done\n" +
		"libsystemd0/noble-security 255.4-1ubuntu8.18 amd64 [upgradable from: 255.4-1ubuntu8.17]\n" +
		"openssl/noble-updates,noble-security 3.0.13-0ubuntu3.4 amd64 [upgradable from: 3.0.13-0ubuntu3.1]\n" +
		"perl-base/oldstable-security 5.36.0-7+deb12u4 amd64 [upgradable from: 5.36.0-7+deb12u3]\n" +
		"curl/noble-updates 8.5.0-2ubuntu10.6 amd64 [upgradable from: 8.5.0-2ubuntu10.1]\n"
	result := serverchecks.AddUpdateDetails(serverchecks.ParseAptOutput(output), serverchecks.PackageManagerApt, nil)

	security := map[string]bool{}
	for _, update := range result.Updates {
		security[update.Package] = update.Security
	}
	if !security["libsystemd0"] || !security["openssl"] || !security["perl-base"] || security["curl"] {
		t.Fatalf("security = %v", security)
	}
	if result.SecurityUpdates == nil || *result.SecurityUpdates != 3 {
		t.Fatalf("security count = %v", result.SecurityUpdates)
	}
	if result.Updates[0].Risk == nil || *result.Updates[0].Risk != "system" {
		t.Fatalf("risk = %v", result.Updates[0].Risk)
	}
}

func TestAptPhasedAndHeldUpdates(t *testing.T) {
	list := "Listing...\n" +
		"cloud-init/noble-updates 26.2-0ubuntu1~24.04.2 all [upgradable from: 25.1.4-0ubuntu0~24.04.1]\n" +
		"zlib1g/noble-updates,noble-security 1:1.3.dfsg-3.1ubuntu2.3 amd64 [upgradable from: 1:1.3.dfsg-3.1ubuntu2.2]\n"
	upgrade := "Calculating upgrade...\n" +
		"The following packages will be upgraded:\n  zlib1g\n" +
		"1 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n" +
		"Inst zlib1g [1:1.3.dfsg-3.1ubuntu2.2] (1:1.3.dfsg-3.1ubuntu2.3 Ubuntu:24.04/noble-updates)\n"
	withPhased := "Calculating upgrade...\n" +
		"The following packages will be upgraded:\n  cloud-init zlib1g\n" +
		"2 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" +
		"Inst zlib1g [1:1.3.dfsg-3.1ubuntu2.2] (1:1.3.dfsg-3.1ubuntu2.3 Ubuntu:24.04/noble-updates)\n" +
		"Inst cloud-init [25.1.4-0ubuntu0~24.04.1] (26.2-0ubuntu1~24.04.2 Ubuntu:24.04/noble-updates [all])\n"

	result := serverchecks.SeparateHeldUpdates(
		serverchecks.ParseAptOutput(list),
		serverchecks.ParseAptHeldPackages("", upgrade, withPhased),
	)
	if result.TotalUpdates != 1 || len(result.Updates) != 1 || result.Updates[0].Package != "zlib1g" {
		t.Fatalf("updates = %+v", result.Updates)
	}
	if len(result.HeldUpdates) != 1 || result.HeldUpdates[0].HolderReason() != "phased" {
		t.Fatalf("held = %+v", result.HeldUpdates)
	}

	// A failed simulation must not mark every update as phased.
	if held := serverchecks.ParseAptHeldPackages("", "", withPhased); len(held) != 0 {
		t.Fatalf("held = %v", held)
	}

	held := serverchecks.SeparateHeldUpdates(
		serverchecks.ParseAptOutput("Listing...\ntzdata/stable-updates 2025b-0+deb12u2 all [upgradable from: 2025b-0+deb12u1]\n"),
		serverchecks.ParseAptHeldPackages("tzdata\n", "", ""),
	)
	if held.TotalUpdates != 0 || len(held.HeldUpdates) != 1 || held.HeldUpdates[0].HolderReason() != "held" {
		t.Fatalf("held result = %+v", held)
	}
}

func TestApkHeldUpdates(t *testing.T) {
	list := "busybox-1.36.1-r31 x86_64 {busybox} (GPL-2.0-only) [upgradable from: busybox-1.36.1-r28]\n" +
		"busybox-binsh-1.36.1-r31 x86_64 {busybox} (GPL-2.0-only) [upgradable from: busybox-binsh-1.36.1-r28]\n" +
		"zlib-1.3.2-r0 x86_64 {zlib} (Zlib) [upgradable from: zlib-1.3.1-r1]\n"
	simulation := "WARNING: This simulation is not reliable as apk-tools upgrade is available.\n" +
		"(1/1) Upgrading zlib (1.3.1-r1 -> 1.3.2-r0)\nOK: 8 MiB in 14 packages\n"

	parsed := serverchecks.ParseApkOutput(list)
	result := serverchecks.SeparateHeldUpdates(parsed, serverchecks.ParseApkHeldPackages(parsed, simulation))
	if result.TotalUpdates != 1 || result.Updates[0].Package != "zlib" {
		t.Fatalf("updates = %+v", result.Updates)
	}
	if len(result.HeldUpdates) != 2 {
		t.Fatalf("held = %+v", result.HeldUpdates)
	}
	if held := serverchecks.ParseApkHeldPackages(parsed, "ERROR: unable to lock database\n"); len(held) != 0 {
		t.Fatalf("failed simulation = %v", held)
	}
}

func TestDnfSecurityPackages(t *testing.T) {
	dnf4 := "RLSA-2026:42736 Important/Sec. acl-2.4.0-1.el9_8.x86_64\n" +
		"RLSA-2023:0340  Moderate/Sec.  bash-5.1.8-6.el9_1.x86_64\n" +
		"RLSA-2025:23343 Moderate/Sec.  binutils-gold-2.35.2-67.el9_7.1.x86_64\n"
	dnf5 := "Name Type Severity Package Issued\n" +
		"FEDORA-2026-11d7d4d8f3 security Moderate vim-data-2:9.2.390-1.fc42.noarch 2026-05-07 01:26:58\n" +
		"FEDORA-2026-7af660d639 security Moderate openssl-libs-1:3.2.6-4.fc42.x86_64 2026-05-08 01:24:13\n"

	got := serverchecks.ParseDnfSecurityPackages(dnf4)
	if len(got) != 3 || got[0] != "acl" || got[1] != "bash" || got[2] != "binutils-gold" {
		t.Fatalf("dnf4 = %v", got)
	}
	got = serverchecks.ParseDnfSecurityPackages(dnf5)
	if len(got) != 2 || got[0] != "vim-data" || got[1] != "openssl-libs" {
		t.Fatalf("dnf5 = %v", got)
	}
}

func TestZypperSecurityPackages(t *testing.T) {
	output := `<?xml version='1.0'?>
<stream>
<install-summary download-size="1024" space-usage-diff="0" packages-to-change="3">
<to-install>
<solvable type="patch" kind="patch" name="openSUSE-SLE-15.6-2024-1234" edition="1" arch="noarch"/>
</to-install>
<to-upgrade>
<solvable type="package" kind="package" name="openssh" edition="9.6p1-150600.6.3.1" arch="x86_64" edition-old="9.6p1-150600.6.1"/>
<solvable kind="package" name="libopenssl3" edition="3.1.4-150600.5.7.1" arch="x86_64"/>
</to-upgrade>
</install-summary>
</stream>`

	got := serverchecks.ParseZypperSecurityPackages(output)
	if len(got) != 2 || got[0] != "openssh" || got[1] != "libopenssl3" {
		t.Fatalf("packages = %v", got)
	}
	if got := serverchecks.ParseZypperSecurityPackages("<stream><message>Nothing to do.</message></stream>"); len(got) != 0 {
		t.Fatalf("empty = %v", got)
	}
}

func TestPacmanHasNoSecurityCount(t *testing.T) {
	result := serverchecks.AddUpdateDetails(serverchecks.PatchResult{
		Updates: []serverchecks.Update{{Package: "linux", Repository: "unknown"}},
	}, serverchecks.PackageManagerPacman, nil)

	if result.SecurityUpdates != nil {
		t.Fatalf("security = %v, want nil", result.SecurityUpdates)
	}
	if result.Updates[0].Security || result.Updates[0].Risk == nil || *result.Updates[0].Risk != "kernel" {
		t.Fatalf("update = %+v", result.Updates[0])
	}
}

func TestRiskFor(t *testing.T) {
	cases := []struct {
		manager string
		pkg     string
		risk    string
	}{
		{"apt", "docker-ce", "docker"},
		{"apt", "containerd.io", "docker"},
		{"apt", "linux-image-6.8.0-45-generic", "kernel"},
		{"apt", "libc6", "system"},
		{"apt", "openssh-server", "system"},
		{"apt", "docker-compose", ""},
		{"apt", "linux-firmware", ""},
		{"apt", "curl", ""},
		{"dnf", "kernel-core", "kernel"},
		{"dnf", "glibc", "system"},
		{"dnf", "moby-engine", "docker"},
		{"zypper", "kernel-default", "kernel"},
		{"pacman", "linux-lts", "kernel"},
		{"pacman", "linux-firmware", ""},
		{"apk", "docker-engine", "docker"},
		{"apk", "musl", "system"},
	}
	for _, testCase := range cases {
		manager := serverchecks.PackageManager(testCase.manager)
		risk := serverchecks.RiskFor(&manager, testCase.pkg)
		if testCase.risk == "" {
			if risk != nil {
				t.Fatalf("%s %s = %q, want nil", testCase.manager, testCase.pkg, *risk)
			}

			continue
		}
		if risk == nil || *risk != testCase.risk {
			t.Fatalf("%s %s = %v, want %q", testCase.manager, testCase.pkg, risk, testCase.risk)
		}
	}
}

func TestRebootStatus(t *testing.T) {
	if status := serverchecks.ParseRebootStatus("REBOOT=yes\n"); status == nil || !*status {
		t.Fatalf("yes = %v", status)
	}
	if status := serverchecks.ParseRebootStatus("REBOOT=no\n"); status == nil || *status {
		t.Fatalf("no = %v", status)
	}
	if status := serverchecks.ParseRebootStatus("REBOOT=unknown\n"); status != nil {
		t.Fatalf("unknown = %v", status)
	}
}

func TestParseKernelsAndBootKernel(t *testing.T) {
	kernels := serverchecks.ParseKernels("RUNNING|6.8.0-130-generic\n" +
		"KERNEL|linux-image-6.8.0-130-generic|6.8.0-130.140\n" +
		"KERNEL|linux-image-6.8.0-139-generic|6.8.0-139.149\n" +
		"BOOT|newest\n")
	if kernels == nil || kernels.Running != "6.8.0-130-generic" {
		t.Fatalf("kernels = %+v", kernels)
	}
	if kernels.Boot == nil || *kernels.Boot != "6.8.0-139-generic" {
		t.Fatalf("boot = %v, want the newest kernel", kernels.Boot)
	}
	if len(kernels.Installed) != 2 || kernels.Installed[0].Release != "6.8.0-130-generic" {
		t.Fatalf("installed = %+v", kernels.Installed)
	}
}

func TestKernelStatus(t *testing.T) {
	result := serverchecks.PatchResult{Kernels: serverchecks.ParseKernels("RUNNING|6.8.0-130-generic\n" +
		"KERNEL|linux-image-6.8.0-130-generic|6.8.0-130.140\n" +
		"KERNEL|linux-image-6.8.0-139-generic|6.8.0-139.149\n" +
		"BOOT|6.8.0-139-generic\n")}
	fix := "6.8.0-135.1"
	if status := serverchecks.KernelStatus("linux-modules-6.8.0-130-generic", "6.8.0-130.140", &fix, &result); status == nil || *status != "fixed_after_reboot" {
		t.Fatalf("running kernel = %v", status)
	}
	if status := serverchecks.KernelStatus("linux-modules-6.8.0-139-generic", "6.8.0-139.149", nil, &result); status == nil || *status != "runs_after_reboot" {
		t.Fatalf("boot kernel = %v", status)
	}

	kept := serverchecks.PatchResult{Kernels: serverchecks.ParseKernels("RUNNING|6.8.0-130-generic\n" +
		"KERNEL|linux-image-6.8.0-130-generic|6.8.0-130.140\nBOOT|6.8.0-130-generic\n")}
	if status := serverchecks.KernelStatus("linux-modules-6.8.0-130-generic", "6.8.0-130.140", &fix, &kept); status != nil {
		t.Fatalf("kept kernel = %v", status)
	}
}

func TestOtherKernelPackage(t *testing.T) {
	cases := []struct {
		pkg, version, running string
		other                 bool
	}{
		{"linux-modules-6.8.0-139-generic", "6.8.0-139.149", "6.8.0-139-generic", false},
		{"linux-modules-6.8.0-130-generic", "6.8.0-130.140", "6.8.0-139-generic", true},
		{"kernel-core", "5.14.0-427.13.1.el9_4", "5.14.0-427.13.1.el9_4.x86_64", false},
		{"kernel-core", "5.14.0-362.8.1.el9_3", "5.14.0-427.13.1.el9_4.x86_64", true},
		{"kernel-tools", "5.14.0-362.8.1.el9_3", "5.14.0-427.13.1.el9_4.x86_64", false},
		{"kernel-headers", "5.14.0-362.8.1.el9_3", "5.14.0-427.13.1.el9_4.x86_64", false},
		{"kernel-default", "6.4.0-150600.23.17.1", "6.4.0-150600.23.17-default", false},
		{"kernel-default", "6.4.0-150600.23.14.1", "6.4.0-150600.23.17-default", true},
		{"kernel-default", "6.11.8-1.1", "6.11.8-1-default", false},
	}
	for _, testCase := range cases {
		if got := serverchecks.IsOtherKernelPackage(testCase.pkg, testCase.version, testCase.running); got != testCase.other {
			t.Fatalf("%s %s on %s = %v, want %v", testCase.pkg, testCase.version, testCase.running, got, testCase.other)
		}
	}
}

func TestNewerAmazonLinuxRelease(t *testing.T) {
	release := serverchecks.ParseNewerAmazonLinuxRelease("CURRENT|2023.6.20241031\nLATEST|2023.7.20250101\n")
	if release == nil || *release != "2023.7.20250101" {
		t.Fatalf("release = %v", release)
	}
	if release := serverchecks.ParseNewerAmazonLinuxRelease("CURRENT|2023.7.20250101\nLATEST|2023.7.20250101\n"); release != nil {
		t.Fatalf("same release = %v", release)
	}
}

func TestPatchCommandsOrder(t *testing.T) {
	cases := map[serverchecks.PackageManager][]string{
		serverchecks.PackageManagerApt: {
			"apt-get update -qq",
			"LANG=C apt list --upgradable 2>/dev/null",
			serverchecks.AptHeldCommand,
			serverchecks.AptSimulateUpgradeCommand,
			serverchecks.AptSimulatePhasedUpgradeCommand,
		},
		serverchecks.PackageManagerDnf: {
			serverchecks.DnfUpgradesCommand,
			serverchecks.RpmInstalledCommand,
			serverchecks.DnfSecurityCommand,
		},
		serverchecks.PackageManagerZypper: {
			"LANG=C zypper -tx list-updates",
			serverchecks.ZypperSecurityCommand,
		},
		serverchecks.PackageManagerPacman: {serverchecks.PacmanCheckCommand},
		serverchecks.PackageManagerApk: {
			"apk update -q",
			"LANG=C apk list --upgradable 2>/dev/null",
			serverchecks.ApkSimulateUpgradeCommand,
		},
	}
	for manager, want := range cases {
		commands, err := serverchecks.PatchCommands(manager)
		if err != nil {
			t.Fatal(err)
		}
		if len(commands) != len(want) {
			t.Fatalf("%s has %d commands, want %d", manager, len(commands), len(want))
		}
		for index := range want {
			if commands[index].Script != want[index] {
				t.Fatalf("%s command %d = %q, want %q", manager, index, commands[index].Script, want[index])
			}
		}
	}
}

func TestPackageManagerFor(t *testing.T) {
	cases := map[string]serverchecks.PackageManager{
		"ubuntu":             serverchecks.PackageManagerApt,
		"linuxmint":          serverchecks.PackageManagerApt,
		"rocky":              serverchecks.PackageManagerDnf,
		"amzn":               serverchecks.PackageManagerDnf,
		"manjaro":            serverchecks.PackageManagerPacman,
		"sles":               serverchecks.PackageManagerZypper,
		"alpine":             serverchecks.PackageManagerApk,
		"fedora-asahi-remix": serverchecks.PackageManagerDnf,
	}
	for osID, want := range cases {
		got, ok := serverchecks.PackageManagerFor(osID)
		if !ok || got != want {
			t.Fatalf("%s = %q, want %q", osID, got, want)
		}
	}
	if _, ok := serverchecks.PackageManagerFor("windows"); ok {
		t.Fatal("windows must not map to a package manager")
	}
}
