package deploy

import (
	"context"
	"fmt"
	"strings"
)

// E-05: the environment files of a Compose deployment. The build-time file
// gives `docker compose build` the variables of the build sections, and the
// runtime file gives `docker compose up` the variables of the services.

// e05CoolifyEnvironmentVariables is generate_coolify_env_variables(): the
// COOLIFY_* variables, in the order that PHP adds them.
func (e *Engine) e05CoolifyEnvironmentVariables(forBuildTime bool) []keyValue {
	envs := []keyValue{}
	defined := map[string]bool{}
	for _, variable := range e.App.EnvironmentVariables {
		defined[variable.Key] = true
	}
	put := func(key string, value string) {
		envs = append(envs, keyValue{key: key, value: value})
	}
	modernCompose := e.App.ComposeParsingVersion >= 3

	if !forBuildTime || e.App.Settings.IncludeSourceCommitInBuild {
		if !defined["SOURCE_COMMIT"] {
			put("SOURCE_COMMIT", e.Deployment.Commit)
		}
	}
	if !defined["COOLIFY_FQDN"] {
		if modernCompose {
			put("COOLIFY_URL", e.fqdnValue())
		} else {
			put("COOLIFY_FQDN", e.fqdnValue())
		}
	}
	if !defined["COOLIFY_URL"] {
		if modernCompose {
			put("COOLIFY_FQDN", e.hostsFromFqdn())
		} else {
			put("COOLIFY_URL", e.hostsFromFqdn())
		}
	}

	if e.App.BuildPack != "dockercompose" || e.App.ComposeParsingVersion <= 2 {
		if !defined["COOLIFY_BRANCH"] {
			put("COOLIFY_BRANCH", e.App.GitBranch)
		}
		if !defined["COOLIFY_RESOURCE_UUID"] {
			put("COOLIFY_RESOURCE_UUID", e.App.UUID)
		}
		if !forBuildTime && !defined["COOLIFY_CONTAINER_NAME"] {
			put("COOLIFY_CONTAINER_NAME", e.containerName)
		}
	} else if !forBuildTime && !defined["COOLIFY_RESOURCE_UUID"] {
		// The parser writes COOLIFY_RESOURCE_UUID into each service; Docker
		// Compose reads it from .env for the references in the file.
		put("COOLIFY_RESOURCE_UUID", e.App.UUID)
	}

	if e.App.Settings.IncludeCoolifyDefaultVariables && !forBuildTime {
		for _, pair := range []keyValue{
			{key: "COOLIFY_APP_NAME", value: e.App.Name},
			{key: "COOLIFY_PROJECT_NAME", value: e.App.Environment.ProjectName},
			{key: "COOLIFY_ENVIRONMENT_NAME", value: e.App.Environment.Name},
			{key: "COOLIFY_SERVER_IP", value: e.Server.IP},
		} {
			if !defined[pair.key] {
				put(pair.key, pair.value)
			}
		}
	}

	return envs
}

// e05BuildtimeEnvironmentVariables is generate_buildtime_environment_variables().
// The SERVICE_FQDN and SERVICE_URL variables of Compose domains are not
// generated yet; the parser writes the domains of each service itself.
func (e *Engine) e05BuildtimeEnvironmentVariables() []keyValue {
	order := []string{}
	values := map[string]string{}
	put := func(key string, value string) {
		if _, exists := values[key]; !exists {
			order = append(order, key)
		}
		values[key] = value
	}

	for _, pair := range e.e05CoolifyEnvironmentVariables(true) {
		put(pair.key, e03EscapeBashEnvValue(pair.value))
	}
	for _, serviceName := range e.e05State().services {
		put("SERVICE_NAME_"+e05ServiceVariableSuffix(serviceName), e03EscapeBashEnvValue(serviceName))
	}
	for _, pair := range e.e01dComposeServiceURLVariables() {
		put(pair.key, e03EscapeBashEnvValue(pair.value))
	}
	for _, variable := range e.App.EnvironmentVariables {
		if !variable.IsBuildtime || e03IsBuildpackControlVariable(variable.Key) {
			continue
		}
		if e.e05IsGeneratedServiceVariable(variable.Key) {
			continue
		}
		if variable.Value == "" {
			continue
		}
		if variable.IsLiteral {
			put(variable.Key, e03EscapeBashEnvValue(strings.Trim(variable.Value, "'")))
		} else {
			put(variable.Key, e03EscapeBashDoubleQuoted(variable.Value))
		}
	}

	variables := make([]keyValue, 0, len(order))
	for _, key := range order {
		variables = append(variables, keyValue{key: key, value: values[key]})
	}

	return variables
}

// e05BuildtimeEnvironmentLines is the KEY=VALUE form that the build-time file
// carries.
func e05BuildtimeEnvironmentLines(variables []keyValue) []string {
	lines := make([]string, 0, len(variables))
	for _, variable := range variables {
		lines = append(lines, variable.key+"="+variable.value)
	}

	return lines
}

// e05SaveBuildtimeEnvironmentVariables is save_buildtime_environment_variables().
func (e *Engine) e05SaveBuildtimeEnvironmentVariables(ctx context.Context) error {
	lines := e05BuildtimeEnvironmentLines(e.e05State().buildEnvironment)
	shellLines := []string{}
	dottedLines := []string{}
	for _, line := range lines {
		key, _, _ := strings.Cut(line, "=")
		if e03IsShellEnvironmentVariableKey(key) {
			shellLines = append(shellLines, line)
		} else {
			dottedLines = append(dottedLines, line)
		}
	}

	if len(dottedLines) == 0 {
		e.e03UseBuildtimeEnvironmentLauncher = false
		if len(lines) == 0 {
			if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "touch "+e03BuildTimeEnvPath)); err != nil {
				return fmt.Errorf("create the build-time environment file: %w", err)
			}

			return nil
		}

		return e.e03WriteArtifact(ctx, e03BuildTimeEnvPath, strings.Join(lines, "\n"))
	}

	e.e03UseBuildtimeEnvironmentLauncher = true
	launcher := []string{
		"#!/bin/bash",
		"set -a",
		"source " + e03BuildTimeShellEnvPath,
		"set +a",
		"exec env \\",
	}
	for _, line := range dottedLines {
		launcher = append(launcher, "    "+line+" \\")
	}
	launcher = append(launcher, `    "$@"`)

	for _, file := range []struct {
		path     string
		contents string
	}{
		{path: e03BuildTimeEnvPath, contents: strings.Join(lines, "\n")},
		{path: e03BuildTimeShellEnvPath, contents: strings.Join(shellLines, "\n")},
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

// e05RuntimeEnvironmentVariables is generate_runtime_environment_variables().
func (e *Engine) e05RuntimeEnvironmentVariables() []string {
	lines := []string{}
	defined := map[string]bool{}
	for _, variable := range e.App.EnvironmentVariables {
		defined[variable.Key] = true
	}

	for _, pair := range e.e05CoolifyEnvironmentVariables(false) {
		lines = append(lines, pair.key+"="+e01EscapeComposeEnvFileValue(pair.value))
	}
	for _, pair := range e.e01dComposeServiceURLVariables() {
		lines = append(lines, pair.key+"="+e01EscapeComposeEnvFileValue(pair.value))
	}
	for _, serviceName := range e.e05State().services {
		lines = append(lines, "SERVICE_NAME_"+e05ServiceVariableSuffix(serviceName)+"="+serviceName)
	}
	for _, variable := range e.App.EnvironmentVariables {
		if !variable.IsRuntime || e.e05IsGeneratedServiceVariable(variable.Key) {
			continue
		}
		lines = append(lines, variable.Key+"="+variable.Value)
	}
	if !defined["HOST"] {
		lines = append(lines, "HOST=0.0.0.0")
	}

	return lines
}

// e05SaveRuntimeEnvironmentVariables is save_runtime_environment_variables().
func (e *Engine) e05SaveRuntimeEnvironmentVariables(ctx context.Context) error {
	lines := e.e05RuntimeEnvironmentVariables()
	encoded := e01Base64Of(strings.Join(lines, "\n"))

	target := e.workdir + "/.env"
	e.logHidden("Creating .env file with runtime variables for container.")
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "rm -f "+target+" && echo '"+encoded+"' | base64 -d | tee "+target+" > /dev/null")); err != nil {
		return fmt.Errorf("write the runtime environment file in the helper: %w", err)
	}

	configurationTarget := e.configurationDir + "/.env"
	if _, err := e.runOne(ctx, "rm -f "+configurationTarget); err != nil {
		return err
	}
	if _, err := e.runOne(ctx, "echo '"+encoded+"' | base64 -d | tee "+configurationTarget+" > /dev/null"); err != nil {
		return fmt.Errorf("write the runtime environment file in the configuration directory: %w", err)
	}

	return nil
}
