package deploy

import (
	"context"
	"fmt"
	"strings"
)

const (
	e03BuildTimeEnvPath         = "/artifacts/build-time.env"
	e03BuildTimeShellEnvPath    = "/artifacts/build-time-shell.env"
	e03BuildTimeEnvLauncherPath = "/artifacts/run-with-build-time-env"
	e03HelperDockerConfig       = "/root/.docker"
)

// e03BuildtimeEnvironmentVariables is generate_buildtime_environment_variables()
// for the Railpack build pack: the Coolify variables first, then the build-time
// variables of the user, in order and once each.
func (e *Engine) e03BuildtimeEnvironmentVariables() []string {
	order := []string{}
	values := map[string]string{}
	put := func(key, value string) {
		if _, exists := values[key]; !exists {
			order = append(order, key)
		}
		values[key] = value
	}

	for _, pair := range e.generateCoolifyEnvVariables(true) {
		put(pair.key, e03EscapeBashEnvValue(pair.value))
	}

	for _, variable := range e.App.EnvironmentVariables {
		if !variable.IsBuildtime || e03IsBuildpackControlVariable(variable.Key) {
			continue
		}
		if variable.Value == "" {
			continue
		}
		if e03IsReservedDockerClientEnvKey(variable.Key) {
			continue
		}
		if variable.IsLiteral {
			put(variable.Key, e03EscapeBashEnvValue(strings.Trim(variable.Value, "'")))
		} else {
			put(variable.Key, e03EscapeBashDoubleQuoted(variable.Value))
		}
	}

	lines := make([]string, 0, len(order))
	for _, key := range order {
		lines = append(lines, key+"="+values[key])
	}

	return lines
}

// e03IsBuildpackControlVariable is withoutBuildpackControlVariables().
func e03IsBuildpackControlVariable(key string) bool {
	return strings.HasPrefix(key, "NIXPACKS_") || strings.HasPrefix(key, "RAILPACK_")
}

// e03SaveBuildtimeEnvironmentVariables is save_buildtime_environment_variables():
// the variables go to a file outside the build context, so a shell can source
// them without putting them in the image.
func (e *Engine) e03SaveBuildtimeEnvironmentVariables(ctx context.Context) error {
	variables := e.e03BuildtimeEnvironmentVariables()
	shellVariables := []string{}
	dottedVariables := []string{}
	for _, line := range variables {
		key, _, _ := strings.Cut(line, "=")
		if e03IsShellEnvironmentVariableKey(key) {
			shellVariables = append(shellVariables, line)
		} else {
			dottedVariables = append(dottedVariables, line)
		}
	}

	if len(dottedVariables) == 0 {
		e.e03UseBuildtimeEnvironmentLauncher = false
		if len(variables) == 0 {
			if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "touch "+e03BuildTimeEnvPath)); err != nil {
				return fmt.Errorf("create the build-time environment file: %w", err)
			}

			return nil
		}
		if err := e.e03WriteArtifact(ctx, e03BuildTimeEnvPath, strings.Join(variables, "\n")); err != nil {
			return err
		}

		return nil
	}

	e.e03UseBuildtimeEnvironmentLauncher = true
	launcher := []string{
		"#!/bin/bash",
		"set -a",
		"source " + e03BuildTimeShellEnvPath,
		"set +a",
		"exec env \\",
	}
	for _, variable := range dottedVariables {
		launcher = append(launcher, "    "+variable+" \\")
	}
	launcher = append(launcher, "    \"$@\"")

	for _, file := range []struct {
		path     string
		contents string
	}{
		{path: e03BuildTimeEnvPath, contents: strings.Join(variables, "\n")},
		{path: e03BuildTimeShellEnvPath, contents: strings.Join(shellVariables, "\n")},
		{path: e03BuildTimeEnvLauncherPath, contents: strings.Join(launcher, "\n") + "\n"},
	} {
		if err := e.e03WriteArtifact(ctx, file.path, file.contents); err != nil {
			return err
		}
	}
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "chmod 700 "+e03BuildTimeEnvLauncherPath)); err != nil {
		return fmt.Errorf("make the build-time launcher executable: %w", err)
	}

	return nil
}

// e03WriteArtifact writes a file in the helper container through base64, so a
// value with quotes or newlines survives the shell.
func (e *Engine) e03WriteArtifact(ctx context.Context, path, contents string) error {
	encoded := e01Base64Of(contents)
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "echo '"+encoded+"' | base64 -d | tee "+path+" > /dev/null")); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return nil
}

// e03IsShellEnvironmentVariableKey is SHELL_ENVIRONMENT_VARIABLE_KEY_PATTERN.
func e03IsShellEnvironmentVariableKey(key string) bool {
	if key == "" {
		return false
	}
	for index, char := range key {
		switch {
		case char == '_':
		case char >= 'A' && char <= 'Z':
		case char >= 'a' && char <= 'z':
		case char >= '0' && char <= '9':
			if index == 0 {
				return false
			}
		default:
			return false
		}
	}

	return true
}

// e03EscapeBashEnvValue is escapeBashEnvValue(): single quotes, so a sourced
// file keeps the value literal.
func e03EscapeBashEnvValue(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// e03EscapeBashDoubleQuoted is escapeBashDoubleQuoted(): double quotes, so a
// sourced file still expands $VARIABLE references.
func e03EscapeBashDoubleQuoted(value string) string {
	if value == "" {
		return `""`
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`").Replace(value)
	escaped = e03EscapeUnsafeDollarSigns(escaped)

	return `"` + escaped + `"`
}

// e03EscapeUnsafeDollarSigns keeps $NAME, ${NAME} and $0..$9 and escapes the
// other dollar signs, as escapeBashDoubleQuoted() does.
func e03EscapeUnsafeDollarSigns(value string) string {
	var builder strings.Builder
	for index := 0; index < len(value); index++ {
		char := value[index]
		if char != '$' {
			builder.WriteByte(char)

			continue
		}
		if index+1 >= len(value) {
			builder.WriteString(`\$`)

			continue
		}
		next := value[index+1]
		switch {
		case next == '{':
			builder.WriteByte('$')
		case next >= '0' && next <= '9':
			builder.WriteByte('$')
		case next == '_' || (next >= 'A' && next <= 'Z') || (next >= 'a' && next <= 'z'):
			builder.WriteByte('$')
		default:
			builder.WriteString(`\$`)
		}
	}

	return builder.String()
}
