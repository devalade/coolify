package deploy

import (
	"regexp"
	"strings"
)

var (
	e01MkdirOwnershipPattern = regexp.MustCompile(`(?s)^(sudo mkdir -p ([^\s;&|<>]+))(\s*(?:(?:&&|;).*)?)$`)
	e01SystemPathPrefixes    = []string{
		"/var", "/etc", "/usr", "/opt", "/sys", "/proc", "/dev",
		"/bin", "/sbin", "/lib", "/lib64", "/boot", "/root",
		"/home", "/media", "/mnt", "/srv", "/run",
	}
)

// SudoLineForCommand is the sudo prefix of one execute_remote_command() item:
// a `docker exec` line gets one sudo before the command, everything else goes
// through e01ParseLineForSudo().
func SudoLineForCommand(command string, user string) string {
	if strings.HasPrefix(strings.TrimSpace(command), "docker exec") {
		return "sudo " + command
	}

	return e01ParseLineForSudo(command, user)
}

// e01ParseLineForSudo is e01ParseLineForSudo(): the sudo prefixes of one command that
// execute_remote_command sends. It differs from the batch parser by the space
// after `sudo`: `&&` becomes `&& sudo `, which keeps the space of the command
// that follows.
func e01ParseLineForSudo(command string, user string) string {
	if !strings.HasPrefix(command, "cd") && !strings.HasPrefix(command, "command") {
		command = "sudo " + command
	}
	command = e01AddOwnershipAfterMkdir(command, user)
	if e01IsSingleSudoShellScript(command) {
		return command
	}
	if strings.Contains(command, "$(") || strings.Contains(command, "`") {
		command = strings.ReplaceAll(command, "$(", "$(sudo ")
		command = strings.ReplaceAll(command, "`", "`sudo ")
	}
	if strings.Contains(command, "||") {
		command = strings.ReplaceAll(command, "||", "|| sudo ")
	}
	if strings.Contains(command, "&&") {
		command = strings.ReplaceAll(command, "&&", "&& sudo ")
	}

	return e01AddSudoAfterUnquotedPipes(command)
}

// e01IsSingleSudoShellScript reports whether one `sudo sh -c '...'` call already
// runs completely as root.
func e01IsSingleSudoShellScript(line string) bool {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "sudo bash -c '") && !strings.HasPrefix(trimmed, "sudo sh -c '") {
		return false
	}

	return strings.HasSuffix(trimmed, "'")
}

// e01AddOwnershipAfterMkdir is e01AddOwnershipAfterMkdir(): the SSH user gets the
// files that Coolify created as root under its own directories.
func e01AddOwnershipAfterMkdir(line string, user string) string {
	match := e01MkdirOwnershipPattern.FindStringSubmatch(line)
	if match == nil || !e01ShouldChangeOwnership(match[2]) {
		return line
	}

	return match[1] + " && " + e01OwnershipCommand(match[2], user) + match[3]
}

func e01ShouldChangeOwnership(path string) bool {
	path = strings.TrimSpace(path)
	for _, prefix := range e01SystemPathPrefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return false
		}
	}

	return strings.HasPrefix(path, "/data/coolify") || strings.HasPrefix(path, "/tmp/coolify")
}

func e01OwnershipCommand(path string, user string) string {
	return "find " + path + " -user root -exec chown -h " + user + ":" + user + " {} + && chmod o-rwx " + path
}

// e01AddSudoAfterUnquotedPipes is e01AddSudoAfterUnquotedPipes(): each pipe stage is
// its own process, so a stage without sudo writes as the SSH user.
func e01AddSudoAfterUnquotedPipes(line string) string {
	var result strings.Builder
	var quote byte
	length := len(line)
	for i := 0; i < length; i++ {
		char := line[i]
		if quote == 0 && strings.HasPrefix(line[i:], " | ") {
			if strings.HasPrefix(line[i+3:], "sudo ") {
				result.WriteString(" | ")
			} else {
				result.WriteString(" | sudo ")
			}
			i += 2

			continue
		}
		result.WriteByte(char)
		if char == '\\' && quote != '\'' && i+1 < length {
			i++
			result.WriteByte(line[i])
		} else if quote == 0 && (char == '\'' || char == '"') {
			quote = char
		} else if char == quote {
			quote = 0
		}
	}

	return result.String()
}
