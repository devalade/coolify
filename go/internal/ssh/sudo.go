package ssh

import (
	"regexp"
	"strings"
)

// bashKeywords are the shell constructs that must not receive a sudo prefix.
// A word boundary keeps "do" from matching "docker".
var bashKeywords = []string{
	"cd", "command", "declare", "echo", "export", "local", "readonly",
	"return", "true", "if", "fi", "for", "done", "while", "until",
	"case", "esac", "select", "then", "else", "elif", "break", "continue", "do",
}

var (
	keywordPatterns = compileKeywordPatterns()
	negationPattern = regexp.MustCompile(`^(\s*(?:!\s+)+)`)
	ifPattern       = regexp.MustCompile(`^(\s*if\s+(?:!\s+)*)`)
	mkdirPattern    = regexp.MustCompile(`(?s)^(sudo mkdir -p ([^\s;&|<>]+))(\s*(?:(?:&&|;).*)?)$`)
	sudoShellScript = regexp.MustCompile(`^\s*sudo (?:ba)?sh -c '(?:[^']|'\\'')*'\s*$`)
)

// SudoLines prefixes every command that needs it with sudo for a non-root SSH
// user. Shell keywords, comments, and commands that already run as root are
// left alone.
func SudoLines(lines []string, user string) []string {
	result := make([]string, 0, len(lines))
	for _, line := range lines {
		line = sudoPrefixLine(line)
		line = addOwnershipAfterMkdir(line, user)
		result = append(result, sudoRestOfLine(line))
	}

	return result
}

func sudoPrefixLine(line string) string {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "#") {
		return line
	}
	if negationPattern.MatchString(line) {
		return negationPattern.ReplaceAllString(line, `${1}sudo `)
	}
	for index, keyword := range bashKeywords {
		if !keywordPatterns[index].MatchString(trimmed) {
			continue
		}
		if keyword == "if" {
			return ifPattern.ReplaceAllString(line, `${1}sudo `)
		}

		return line
	}

	return "sudo " + line
}

// addOwnershipAfterMkdir gives the SSH user the Coolify-created (root-owned)
// files of a fresh directory. A line with more commands keeps them after the
// ownership step; other forms are left as they are.
func addOwnershipAfterMkdir(line, user string) string {
	match := mkdirPattern.FindStringSubmatch(line)
	if match == nil || !shouldChangeOwnership(match[2]) {
		return line
	}

	return match[1] + " && " + ownershipCommand(match[2], user) + match[3]
}

func shouldChangeOwnership(path string) bool {
	path = strings.TrimSpace(path)
	systemPaths := []string{
		"/var", "/etc", "/usr", "/opt", "/sys", "/proc", "/dev",
		"/bin", "/sbin", "/lib", "/lib64", "/boot", "/root",
		"/home", "/media", "/mnt", "/srv", "/run",
	}
	for _, systemPath := range systemPaths {
		if path == systemPath || strings.HasPrefix(path, systemPath+"/") {
			return false
		}
	}

	return strings.HasPrefix(path, "/data/coolify") || strings.HasPrefix(path, "/tmp/coolify")
}

func ownershipCommand(path, user string) string {
	return "find " + path + " -user root -exec chown -h " + user + ":" + user + " {} + && chmod o-rwx " + path
}

// sudoRestOfLine adds sudo inside substitutions, lists, and pipes. A shell
// script that already runs completely as root is not touched: adding sudo
// inside it fails where root is not in sudoers (Alpine).
func sudoRestOfLine(line string) string {
	if sudoShellScript.MatchString(line) {
		return line
	}

	complexPipeCommand := strings.Contains(line, " | sh") ||
		strings.Contains(line, " | bash") ||
		strings.Contains(line, " sh -c ") ||
		(strings.Contains(line, " | ") && (strings.Contains(line, "||") || strings.Contains(line, "&&")))

	if complexPipeCommand && strings.HasPrefix(line, "sudo ") {
		withoutSudo := strings.TrimPrefix(line, "sudo ")
		escaped := strings.ReplaceAll(withoutSudo, "'", `'\''`)

		return "sudo bash -c '" + escaped + "'"
	}

	line = strings.ReplaceAll(line, "$(", "$(sudo ")
	if !complexPipeCommand {
		line = strings.ReplaceAll(line, "||", "|| sudo")
		line = strings.ReplaceAll(line, "&&", "&& sudo")
		line = addSudoAfterUnquotedPipes(line)
	}

	return line
}

// addSudoAfterUnquotedPipes puts sudo after each ` | ` that the shell sees as
// a pipe. Pipes inside single or double quotes (a Go template, an `sh -c "..."`
// script) are text and stay unchanged; a stage that already starts with sudo is
// not given a second one.
func addSudoAfterUnquotedPipes(line string) string {
	var builder strings.Builder
	var quote byte

	for index := 0; index < len(line); index++ {
		if quote == 0 && strings.HasPrefix(line[index:], " | ") {
			if strings.HasPrefix(line[index+3:], "sudo ") {
				builder.WriteString(" | ")
			} else {
				builder.WriteString(" | sudo ")
			}
			index += 2

			continue
		}

		char := line[index]
		builder.WriteByte(char)

		if char == '\\' && quote != '\'' && index+1 < len(line) {
			index++
			builder.WriteByte(line[index])
		} else if quote == 0 && (char == '\'' || char == '"') {
			quote = char
		} else if char == quote {
			quote = 0
		}
	}

	return builder.String()
}

func compileKeywordPatterns() []*regexp.Regexp {
	patterns := make([]*regexp.Regexp, len(bashKeywords))
	for index, keyword := range bashKeywords {
		patterns[index] = regexp.MustCompile(`^` + regexp.QuoteMeta(keyword) + `(\s|;|$)`)
	}

	return patterns
}
