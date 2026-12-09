package deploy

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// E-02: the build-time environment of the Dockerfile build pack. The values are
// written to /artifacts/build-time.env, sourced by the build script, and the
// keys go to `docker build --build-arg` and to the generated Dockerfile.

const (
	e02BuildTimeEnvPath   = "/artifacts/build-time.env"
	e02BuildScriptPath    = "/artifacts/build.sh"
	e02HelperDockerConfig = "/root/.docker"
)

var (
	e02EnvironmentVariableKeyPattern = regexp.MustCompile(`\A[A-Za-z0-9_]+\z`)
	e02EscapeDirectivePattern        = regexp.MustCompile("(?i)^#\\s*escape\\s*=\\s*([\\\\`])\\s*$")
	e02HeredocPattern                = regexp.MustCompile(`(^|[^<])<<-?(["']?)([A-Za-z_][A-Za-z0-9_]*)(["']?)`)
)

// e02BuildVariable is one build value. A normal variable keeps its $VAR
// references, a literal one is a fixed value.
type e02BuildVariable struct {
	key          string
	value        string
	doubleQuoted bool
}

// e02BuildVariables is generate_env_variables(): the Coolify variables of the
// build, then the build-time variables of the application. A key that appears
// twice keeps its first position and takes the last value.
func (e *Engine) e02BuildVariables() []e02BuildVariable {
	variables := []e02BuildVariable{}
	index := map[string]int{}
	put := func(variable e02BuildVariable) {
		if position, ok := index[variable.key]; ok {
			variables[position] = variable

			return
		}
		index[variable.key] = len(variables)
		variables = append(variables, variable)
	}

	for _, pair := range e.generateCoolifyEnvVariables(true) {
		if pair.value != "" {
			put(e02BuildVariable{key: pair.key, value: pair.value})
		}
	}
	for _, variable := range e.App.EnvironmentVariables {
		if !variable.IsBuildtime {
			continue
		}
		put(e02BuildVariable{
			key:          variable.Key,
			value:        e02StripLiteralQuotes(variable),
			doubleQuoted: !variable.IsLiteral,
		})
	}

	return variables
}

func e02StripLiteralQuotes(variable EnvironmentVariable) string {
	if !variable.IsLiteral {
		return variable.Value
	}

	return strings.TrimSuffix(strings.TrimPrefix(variable.Value, "'"), "'")
}

// e02EscapeBashEnvValue is escapeBashEnvValue(): a value for a file that bash
// sources.
func e02EscapeBashEnvValue(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// e02EscapeBashDoubleQuoted is escapeBashDoubleQuoted(): a value for a bash
// double-quoted string, which still expands $VAR and ${VAR}.
func e02EscapeBashDoubleQuoted(value string) string {
	if value == "" {
		return `""`
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`").Replace(value)
	escaped = e02EscapeBareDollars(escaped)

	return `"` + escaped + `"`
}

// e02EscapeBareDollars escapes a $ that does not start a variable reference, so
// the sourced file keeps the value literal.
func e02EscapeBareDollars(value string) string {
	var out strings.Builder
	for index := 0; index < len(value); index++ {
		if value[index] != '$' {
			out.WriteByte(value[index])

			continue
		}
		if index+1 >= len(value) || !e02StartsVariable(value[index+1]) {
			out.WriteString(`\$`)

			continue
		}
		out.WriteByte('$')
	}

	return out.String()
}

func e02StartsVariable(char byte) bool {
	isLetter := (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z')
	isDigit := char >= '0' && char <= '9'

	return isLetter || isDigit || char == '_' || char == '{'
}

// e02SaveBuildtimeEnvironmentVariables is save_buildtime_environment_variables():
// the build sees these values before it starts, so they are not repeated for
// every RUN step.
func (e *Engine) e02SaveBuildtimeEnvironmentVariables(ctx context.Context) error {
	variables := e.e02BuildVariables()
	if len(variables) == 0 {
		if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "touch "+e02BuildTimeEnvPath)); err != nil {
			return fmt.Errorf("create the empty build-time environment file: %w", err)
		}

		return nil
	}

	lines := make([]string, 0, len(variables))
	for _, variable := range variables {
		escaped := e02EscapeBashEnvValue(variable.value)
		if variable.doubleQuoted {
			escaped = e02EscapeBashDoubleQuoted(variable.value)
		}
		lines = append(lines, variable.key+"="+escaped)
	}
	e.logHidden("Creating build-time .env file in /artifacts (outside Docker context).")
	encoded := e01Base64Of(strings.Join(lines, "\n"))
	command := e01ExecuteInDocker(e.Deployment.UUID, "echo '"+encoded+"' | base64 -d | tee "+e02BuildTimeEnvPath+" > /dev/null")
	if _, err := e.runOne(ctx, command); err != nil {
		return fmt.Errorf("write the build-time environment file: %w", err)
	}

	return nil
}

// e02BuildArgs is generate_build_env_variables(): the --build-arg flags of the
// build. Docker reads the values from the sourced build-time environment.
func (e *Engine) e02BuildArgs() []string {
	variables := e.e02BuildVariables()
	args := make([]string, 0, len(variables)+1)
	pairs := make([]keyValue, 0, len(variables))
	for _, variable := range variables {
		pairs = append(pairs, keyValue{key: variable.key, value: variable.value})
		args = append(args, "--build-arg "+e01EscapeShellValue(variable.key))
	}
	if len(pairs) == 0 {
		return args
	}
	hash := e.e02SecretsHash(pairs)
	args = append(args, "--build-arg "+e01EscapeShellValue("COOLIFY_BUILD_SECRETS_HASH="+hash))

	return args
}

// e02SecretsHash is generate_secrets_hash(): a hash of the build values, which
// Docker ignores for the build cache, so a changed value rebuilds the image.
func (e *Engine) e02SecretsHash(variables []keyValue) string {
	sorted := make([]keyValue, len(variables))
	copy(sorted, variables)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].key < sorted[j].key })

	parts := make([]string, 0, len(sorted))
	for _, pair := range sorted {
		parts = append(parts, pair.key+"="+pair.value)
	}
	mac := hmac.New(sha256.New, []byte(e.SecretsHashKey))
	_, _ = mac.Write([]byte(strings.Join(parts, "|")))

	return hex.EncodeToString(mac.Sum(nil))
}

// e02AddBuildEnvVariablesToDockerfile is add_build_env_variables_to_dockerfile():
// the ARG declarations go after every FROM, so the build reads the values.
func (e *Engine) e02AddBuildEnvVariablesToDockerfile(ctx context.Context) error {
	if !e.App.Settings.InjectBuildArgsToDockerfile {
		e.logHidden("Skipping Dockerfile ARG injection (disabled in settings).")

		return nil
	}

	dockerfilePath := e.workdir + e.App.DockerfileLocation
	output, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "cat "+dockerfilePath))
	if err != nil {
		// The read is best effort, like the PHP job's ignore_errors: a Dockerfile
		// that cannot be read just keeps no generated ARG declarations.
		e.logHidden("Could not read the Dockerfile " + dockerfilePath + ": " + err.Error())

		return nil
	}

	lines := e02SplitDockerfile(output)
	args := e.e02DockerfileArgs()
	fromLines := e02FromInstructionLines(lines)
	if len(args) == 0 || len(fromLines) == 0 {
		return nil
	}
	// Insert in reverse order, so the line numbers of the FROMs that come next
	// do not move.
	for position := len(fromLines) - 1; position >= 0; position-- {
		for index := len(args) - 1; index >= 0; index-- {
			lines = e02InsertLine(lines, fromLines[position]+1, args[index])
		}
	}

	encoded := e01Base64Of(strings.Join(lines, "\n"))
	write := e01ExecuteInDocker(e.Deployment.UUID, "echo '"+encoded+"' | base64 -d | tee "+dockerfilePath+" > /dev/null")
	if _, err := e.runOne(ctx, write); err != nil {
		return fmt.Errorf("write the Dockerfile with its ARG declarations: %w", err)
	}

	return nil
}

// e02DockerfileArgs is the list of ARG instructions: the build-time variables of
// the application, the Coolify variables with their values, and the build
// secrets hash.
func (e *Engine) e02DockerfileArgs() []string {
	args := []string{}
	for _, variable := range e.App.EnvironmentVariables {
		if !variable.IsBuildtime || !e02EnvironmentVariableKeyPattern.MatchString(variable.Key) {
			continue
		}
		args = append(args, "ARG "+variable.Key)
	}
	for _, assignment := range strings.Split(strings.TrimSpace(e.coolifyVariables), " ") {
		if assignment == "" {
			continue
		}
		args = append(args, "ARG "+e02ShellAssignmentForDockerfileArg(assignment))
	}
	if len(args) == 0 {
		return args
	}

	variables := []keyValue{}
	for _, variable := range e.App.EnvironmentVariables {
		if !variable.IsBuildtime {
			continue
		}
		variables = append(variables, keyValue{key: variable.Key, value: e02StripLiteralQuotes(variable)})
	}
	args = append(args, "ARG COOLIFY_BUILD_SECRETS_HASH="+e.e02SecretsHash(variables))

	return args
}

// e02ShellAssignmentForDockerfileArg is shellAssignmentForDockerfileArg(): the
// ARG form of a `KEY='value'` assignment.
func e02ShellAssignmentForDockerfileArg(assignment string) string {
	key, value, found := strings.Cut(assignment, "=")
	if !found {
		return assignment
	}
	if strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'") {
		value = strings.ReplaceAll(value[1:len(value)-1], `'\''`, "'")
	}

	return key + "=" + value
}

// e02SplitDockerfile trims the file and splits it into lines, as the PHP job
// does before it inserts the ARGs.
func e02SplitDockerfile(content string) []string {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return []string{}
	}

	return strings.Split(trimmed, "\n")
}

func e02InsertLine(lines []string, at int, line string) []string {
	lines = append(lines, "")
	copy(lines[at+1:], lines[at:])
	lines[at] = line

	return lines
}

// e02Instruction is one instruction of a Dockerfile: its keyword and the index
// of its last line, so an ARG can go directly after a FROM that spans lines.
type e02Instruction struct {
	keyword string
	end     int
}

// e02FromInstructionLines is findFromInstructionLines(): the last line of every
// FROM instruction.
func e02FromInstructionLines(lines []string) []int {
	fromLines := []int{}
	for _, instruction := range e02DockerfileInstructions(lines) {
		if instruction.keyword == "FROM" {
			fromLines = append(fromLines, instruction.end)
		}
	}

	return fromLines
}

// e02DockerfileInstructions splits a Dockerfile into instructions with their last
// line: comments and continuation lines belong to the instruction above them,
// and so do the bodies of heredocs.
func e02DockerfileInstructions(lines []string) []e02Instruction {
	escape := `\`
	instructions := []e02Instruction{}
	continues := false
	heredocTerminators := []string{}

	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if len(heredocTerminators) > 0 {
			instructions[len(instructions)-1].end = index
			if trimmed == heredocTerminators[0] {
				heredocTerminators = heredocTerminators[1:]
			}

			continue
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			if len(instructions) == 0 {
				if match := e02EscapeDirectivePattern.FindStringSubmatch(trimmed); match != nil {
					escape = match[1]
				}
			}

			continue
		}
		if continues {
			instructions[len(instructions)-1].end = index
		} else {
			keyword := trimmed
			if space := strings.IndexAny(keyword, " \t"); space >= 0 {
				keyword = keyword[:space]
			}
			instructions = append(instructions, e02Instruction{keyword: strings.ToUpper(keyword), end: index})
		}
		continues = strings.HasSuffix(trimmed, escape)

		keyword := instructions[len(instructions)-1].keyword
		if keyword == "RUN" || keyword == "COPY" || keyword == "ADD" {
			// A heredoc body is part of the instruction, so `from app import x`
			// inside it is not read as a FROM. The lookbehind of the PHP pattern
			// becomes a captured preceding character here.
			for _, match := range e02HeredocPattern.FindAllStringSubmatch(line, -1) {
				if match[2] != match[4] {
					continue
				}
				heredocTerminators = append(heredocTerminators, match[3])
			}
		}
	}

	return instructions
}
