package deploy

import (
	"strings"
	"testing"
	"time"
)

func e03TestEngine() *Engine {
	return NewEngine(
		Application{
			UUID:                    "goldenrailpack0000000001",
			Name:                    "golden-railpack",
			BuildPack:               "railpack",
			GitRepository:           "https://github.com/coollabsio/coolify-examples",
			GitBranch:               "main",
			BaseDirectory:           "/nodejs",
			PortsExposes:            "3000",
			Settings:                DefaultApplicationSettings(),
			Environment:             Environment{Name: "production", ProjectName: "Golden Project"},
			LimitsMemory:            "0",
			LimitsMemorySwap:        "0",
			LimitsMemoryReservation: "0",
			LimitsCpus:              "0",
			LimitsCpuShares:         1024,
		},
		Server{UUID: "goldenserver000000000001", Name: "golden-server", IP: "10.0.0.1", User: "root", Functional: true},
		Destination{Network: "coolify"},
		Deployment{UUID: "goldendeploy000000000001", Commit: "0123456789abcdef0123456789abcdef01234567"},
		Versions{Coolify: "4.0.0-golden", Helper: "1.0.0-golden"},
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		NewMemoryQueue(StatusQueued),
		&e01FakeTransport{},
		Hooks{},
	)
}

func TestRailpackSecretsHashMatchesPHP(t *testing.T) {
	engine := e03TestEngine()
	engine.AppKey = "base64:8VEfVNVkXQ9mH2L33WBWNMF4eQ0BWD5CTzB8mIxcl+k="

	hash := engine.e03SecretsHash([]keyValue{
		{key: "COOLIFY_URL", value: "https://railpack.example.com"},
		{key: "RAILPACK_DEPLOY_APT_PACKAGES", value: "... curl wget"},
		{key: "COOLIFY_FQDN", value: "railpack.example.com"},
		{key: "COOLIFY_BRANCH", value: "main"},
		{key: "COOLIFY_RESOURCE_UUID", value: "goldenrailpack0000000001"},
	})

	if hash != "2367f8cfcb55e315b8308f0136ebbcb8a93e3c07365f00b6b49a5118ebad7199" {
		t.Fatalf("secrets hash is %q, want the hash that the PHP harness recorded", hash)
	}
}

func TestRailpackBuildCommandKeepsAptPackagesAndControlVariables(t *testing.T) {
	engine := e03TestEngine()
	engine.AppKey = "base64:8VEfVNVkXQ9mH2L33WBWNMF4eQ0BWD5CTzB8mIxcl+k="

	variables := []keyValue{
		{key: "RAILPACK_DEPLOY_APT_PACKAGES", value: "curl"},
		{key: "COOLIFY_URL", value: "https://railpack.example.com"},
		{key: "DOCKER_CONFIG", value: "/tmp"},
	}
	variables = e03MergeRailpackDeployAptPackages(variables)
	if variables[0].value != "... curl wget" {
		t.Fatalf("apt packages are %q, want the generated packages kept", variables[0].value)
	}

	command := engine.e03RailpackBuildCommand("goldenrailpack0000000001:0123456789abcdef0123456789abcdef01234567", variables)
	if !strings.Contains(command, `env 'RAILPACK_DEPLOY_APT_PACKAGES=... curl wget' `) {
		t.Fatalf("the control variable is passed inline to the build:\n%s", command)
	}
	if !strings.Contains(command, `--secret 'id=COOLIFY_URL,env=COOLIFY_URL'`) {
		t.Fatalf("the user variable becomes a build secret:\n%s", command)
	}
	if strings.Contains(command, "DOCKER_CONFIG,env=DOCKER_CONFIG") || strings.Contains(command, "'DOCKER_CONFIG=/tmp'") {
		t.Fatalf("a reserved Docker client variable reaches the build:\n%s", command)
	}
	if !strings.Contains(command, "docker buildx build --builder coolify-railpack  --network host") {
		t.Fatalf("the build uses the Railpack builder on the host network:\n%s", command)
	}
	if !strings.Contains(command, "cd /artifacts/goldendeploy000000000001/nodejs && set -a && source /artifacts/build-time.env") {
		t.Fatalf("the build sources the build-time file:\n%s", command)
	}
}

func TestLsRemoteBranchHeadResolvesTheCommit(t *testing.T) {
	output := "warning: redirecting to https://github.com/coollabsio/coolify-examples.git/\n" +
		"0123456789abcdef0123456789abcdef01234567\trefs/heads/main\n"

	if commit := e03CommitSHAFromLsRemote(output); commit != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("commit is %q", commit)
	}
}

func TestRailpackCloneChecksOutTheCommit(t *testing.T) {
	engine := e03TestEngine()
	command := engine.e03GitCloneCommand("/artifacts/goldendeploy000000000001", "0123456789abcdef0123456789abcdef01234567")

	if !strings.Contains(command, "git clone --depth=1 --recurse-submodules --shallow-submodules -b 'main' --") {
		t.Fatalf("the clone keeps the branch and the submodule flags:\n%s", command)
	}
	if !strings.Contains(command, "git fetch --depth=1 origin '0123456789abcdef0123456789abcdef01234567'") {
		t.Fatalf("the clone fetches the commit:\n%s", command)
	}
	if strings.Contains(command, "-o Port=22") {
		t.Fatalf("the import command takes no port options:\n%s", command)
	}
}
