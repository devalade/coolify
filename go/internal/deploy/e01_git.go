package deploy

import (
	"fmt"
	"strings"
)

// e01GitPinnedHostKeys are GIT_PINNED_HOST_KEYS: the published keys of the Git
// providers that the helper trusts before SSH connects.
var e01GitPinnedHostKeys = []string{
	"github.com,ssh.github.com,[ssh.github.com]:443 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
	"github.com,ssh.github.com,[ssh.github.com]:443 ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBEmKSENjQEezOmxkZMy7opKgwFB9nkt5YRrYMjNuG5N87uRgg6CLrbo5wAdT/y6v0mKV0U2w0WZ2YB/++Tpockg=",
	"github.com,ssh.github.com,[ssh.github.com]:443 ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQCj7ndNxQowgcQnjshcLrqPEiiphnt+VTTvDP6mHBL9j1aNUkY4Ue1gvwnGLVlOhGeYrnZaMgRK6+PKCUXaDbC7qtbW8gIkhL7aGCsOr/C56SJMy/BCZfxd1nWzAOxSDPgVsmerOBYfNqltV9/hWCqBywINIR+5dIg6JTJ72pcEpEjcYgXkE2YEFXV1JHnsKgbLWNlhScqb2UmyRkQyytRLtL+38TGxkxCflmO+5Z8CSSNY7GidjMIZ7Q4zMjA2n1nGrlTDkzwDCsw+wqFPGQA179cnfGWOWRVruj16z6XyvxvjJwbz0wQZ75XK5tKSb7FNyeIEs4TT4jk+S4dhPeAUC5y+bDYirYgM4GC7uEnztnZyaVWQ7B381AK4Qdrwt51ZqExKbQpTUNn+EjqoTwvqNj4kqx5QUCI0ThS/YkOxJCXmPUWZbhjpCg56i+2aB6CmK2JGhn57K5mj0MNdBXA4/WnwH6XoPWJzK5Nyu2zB3nAZp+S5hpQs+p1vN1/wsjk=",
	"gitlab.com,[altssh.gitlab.com]:443 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAfuCHKVTjquxvt6CM6tdG4SLp1Btn/nOeHHE5UOzRdf",
	"gitlab.com,[altssh.gitlab.com]:443 ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBFSMqzJeV9rUzU4kWitGjeR4PWSa29SPqJ1fVkhtj3Hw9xjLVXVYrU9QlYWrOLXBpQ6KWjbjTDTdDkoohFzgbEY=",
	"gitlab.com,[altssh.gitlab.com]:443 ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQCsj2bNKTBSpIYDEGk9KxsGh3mySTRgMtXL583qmBpzeQ+jqCMRgBqB98u3z++J1sKlXHWfM9dyhSevkMwSbhoR8XIq/U0tCNyokEi/ueaBMCvbcTHhO7FcwzY92WK4Yt0aGROY5qX2UKSeOvuP4D6TPqKF1onrSzH9bx9XUf2lEdWT/ia1NEKjunUqu1xOB/StKDHMoX4/OKyIzuS0q/T1zOATthvasJFoPrAjkohTyaDUz2LN5JoH839hViyEG82yB+MjcFV5MU3N1l1QL3cVUCh93xSaua1N85qivl+siMkPGbO5xR/En4iEY6K2XPASUEMaieWVNTRCtJ4S8H+9",
	"bitbucket.org,[altssh.bitbucket.org]:443 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIazEu89wgQZ4bqs3d63QSMzYVa0MuJ2e2gKTKqu+UUO",
	"bitbucket.org,[altssh.bitbucket.org]:443 ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBPIQmuzMBuKdWeF4+a2sjSSpBK0iqitSQ+5BM9KhpexuGt20JpTVM7u5BDZngncgrqDMbWdxMWWOGtZ9UgbqgZE=",
	"bitbucket.org,[altssh.bitbucket.org]:443 ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQDQeJzhupRu0u0cdegZIa8e86EG2qOCsIsD1Xw0xSeiPDlCr7kq97NLmMbpKTX6Esc30NuoqEEHCuc7yWtwp8dI76EEEB1VqY9QJq6vk+aySyboD5QF61I/1WeTwu+deCbgKMGbUijeXhtfbxSxm6JwGrXrhBdofTsbKRUsrN1WoNgUa8uqN1Vx6WAJw1JHPhglEGGHea6QICwJOAr/6mrui/oB7pkaWKHj3z7d1IC4KWLtY47elvjbaTlkN04Kc/5LFEirorGYVbt15kAUlqGM65pk6ZBxtaO3+30LVlORZkxOh+LKL/BvbZ/iRNhItLqNyieoQj/uh/7Iv4uyH/cV/0b4WDSd3DptigWq84lJubb9t/DnZlrJazxyDCulTmKdOR7vs9gMTo+uoIrPSb8ScTtvw65+odKAlBj59dhnVp9zd7QUojOpXlL62Aw56U4oO+FALuevvMjiWeavKhJqlR7i5n9srYcrNV7ttmDw7kf/97P5zauIhxcjX+xHv4M=",
}

func e01GitSshConfigFile(deploymentUUID string) string {
	return "/root/.ssh/coolify_git_" + deploymentUUID + ".config"
}

func e01GitKnownHostsFile(deploymentUUID string) string {
	return "/root/.ssh/coolify_git_" + deploymentUUID + ".known_hosts"
}

// e01GitPinnedHosts lists the host names of the pinned keys, without brackets or
// ports, in order of appearance.
func e01GitPinnedHosts() []string {
	hosts := []string{}
	seen := map[string]bool{}
	for _, line := range e01GitPinnedHostKeys {
		for _, host := range e01KnownHostsLineHosts(line) {
			if !seen[host] {
				seen[host] = true
				hosts = append(hosts, host)
			}
		}
	}

	return hosts
}

// e01KnownHostsLineHosts is gitKnownHostsLineHosts().
func e01KnownHostsLineHosts(line string) []string {
	field := line
	if index := strings.IndexAny(field, " \t"); index >= 0 {
		field = field[:index]
	}
	hosts := []string{}
	for _, host := range strings.Split(field, ",") {
		host = strings.ToLower(host)
		if strings.HasPrefix(host, "[") {
			if end := strings.LastIndex(host, "]"); end > 0 {
				host = host[1:end]
			}
		}
		hosts = append(hosts, host)
	}

	return hosts
}

// e01GitSshSetupCommand is e01GitSshSetupCommand(): the SSH config and known_hosts
// that git uses inside the helper container.
func e01GitSshSetupCommand(deploymentUUID string) string {
	knownHostsFile := e01GitKnownHostsFile(deploymentUUID)
	pinnedHosts := strings.Join(e01GitPinnedHosts(), " ")
	config := strings.Join([]string{
		"Host " + pinnedHosts,
		"    StrictHostKeyChecking yes",
		"Host *",
		"    StrictHostKeyChecking accept-new",
		"    UserKnownHostsFile " + knownHostsFile,
		"    HashKnownHosts no",
		"    Include ~/.ssh/config /etc/ssh/ssh_config",
	}, "\n") + "\n"
	knownHosts := strings.Join(e01GitPinnedHostKeys, "\n") + "\n"
	write := func(content string, file string) string {
		return "echo '" + e01Base64Of(content) + "' | base64 -d | tee " + file + " > /dev/null"
	}

	return "mkdir -p /root/.ssh && " + write(knownHosts, knownHostsFile) + " && " + write(config, e01GitSshConfigFile(deploymentUUID))
}

// e01NewKnownHostsLines are the valid lines that SSH added on first use and that
// the application does not have yet, without the pinned provider keys.
func e01NewKnownHostsLines(savedOutput string, current []string) []string {
	currentKeys := map[string]bool{}
	for _, line := range current {
		currentKeys[e01HostAndKeyType(line)] = true
	}
	pinned := map[string]bool{}
	for _, line := range e01GitPinnedHostKeys {
		pinned[line] = true
	}

	seen := map[string]bool{}
	added := []string{}
	for _, line := range strings.Split(savedOutput, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" || pinned[line] || !e01IsValidKnownHostsLine(line) {
			continue
		}
		key := e01HostAndKeyType(line)
		if currentKeys[key] || seen[key] {
			continue
		}
		seen[key] = true
		added = append(added, line)
	}

	return added
}

func e01HostAndKeyType(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return line
	}

	return fields[0] + " " + fields[1]
}

// e01IsValidKnownHostsLine accepts `host[,host] key-type key`, the only shape that
// Coolify saves.
func e01IsValidKnownHostsLine(line string) bool {
	fields := strings.Fields(line)
	if len(fields) != 3 {
		return false
	}
	switch fields[1] {
	case "ssh-ed25519", "ssh-rsa", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521",
		"sk-ssh-ed25519@openssh.com", "sk-ecdsa-sha2-nistp256@openssh.com":
		return true
	}

	return false
}

// e01ApplyPreviewSuffix is addPreviewDeploymentSuffix().
func e01ApplyPreviewSuffix(value string, pullRequestID int32) string {
	if pullRequestID == 0 {
		return value
	}

	return fmt.Sprintf("%s-pr-%d", value, pullRequestID)
}
