package deploy

import (
	"context"
	"fmt"
	"strings"
)

type keyValue struct {
	key   string
	value string
}

// generateCoolifyEnvVariables is generate_coolify_env_variables().
func (e *Engine) generateCoolifyEnvVariables(forBuildTime bool) []keyValue {
	envs := []keyValue{}
	defined := map[string]bool{}
	for _, variable := range e.App.EnvironmentVariables {
		defined[variable.Key] = true
	}
	put := func(key string, value string) {
		envs = append(envs, keyValue{key: key, value: value})
	}

	if !forBuildTime || e.App.Settings.IncludeSourceCommitInBuild {
		if !defined["SOURCE_COMMIT"] {
			put("SOURCE_COMMIT", e.Deployment.Commit)
		}
	}
	if !defined["COOLIFY_FQDN"] {
		if e.App.ComposeParsingVersion >= 3 {
			put("COOLIFY_URL", e.fqdnValue())
		} else {
			put("COOLIFY_FQDN", e.fqdnValue())
		}
	}
	if !defined["COOLIFY_URL"] {
		if e.App.ComposeParsingVersion >= 3 {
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
		if !defined["COOLIFY_CONTAINER_NAME"] && !forBuildTime {
			put("COOLIFY_CONTAINER_NAME", e.containerName)
		}
	} else if !defined["COOLIFY_RESOURCE_UUID"] {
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

// generateRuntimeEnvironmentVariables is generate_runtime_environment_variables().
func (e *Engine) generateRuntimeEnvironmentVariables() []string {
	lines := []string{}
	defined := map[string]bool{}
	for _, variable := range e.App.EnvironmentVariables {
		defined[variable.Key] = true
	}

	for _, pair := range e.generateCoolifyEnvVariables(false) {
		lines = append(lines, pair.key+"="+e01EscapeComposeEnvFileValue(pair.value))
	}

	for _, variable := range e.App.EnvironmentVariables {
		if !variable.IsRuntime {
			continue
		}
		lines = append(lines, variable.Key+"="+variable.Value)
	}

	ports := e.mainPorts()
	if e.App.BuildPack != "dockercompose" && !defined["PORT"] && len(ports) > 0 {
		lines = append(lines, "PORT="+ports[0])
	}
	if !defined["HOST"] {
		lines = append(lines, "HOST=0.0.0.0")
	}

	return lines
}

// saveRuntimeEnvironmentVariables is save_runtime_environment_variables().
func (e *Engine) saveRuntimeEnvironmentVariables(ctx context.Context) error {
	lines := e.generateRuntimeEnvironmentVariables()
	if len(lines) == 0 {
		if e.App.BuildPack != "dockercompose" && e.App.BuildPack != "dockerimage" {
			if _, err := e.runOne(ctx, "rm -f "+e.configurationDir+"/.env"); err != nil {
				return err
			}

			return nil
		}
		e.log("Creating empty .env file (no environment variables defined).")
		if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "rm -f "+e.workdir+"/.env && touch "+e.workdir+"/.env")); err != nil {
			return err
		}
		if _, err := e.runOne(ctx, "rm -f "+e.configurationDir+"/.env"); err != nil {
			return err
		}
		if _, err := e.runOne(ctx, "touch "+e.configurationDir+"/.env"); err != nil {
			return err
		}

		return nil
	}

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
