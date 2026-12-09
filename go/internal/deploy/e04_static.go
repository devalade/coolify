package deploy

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// E-04: the static build pack. The pipeline prepares the helper, imports the
// repository, writes the build-time environment, and copies the checkout into a
// web server image with a generated Dockerfile and nginx configuration. Then it
// runs the same rolling update as the other build packs.

// e04StaticImageNginxAlpine is the only static image that StaticImageTypes
// accepts.
const e04StaticImageNginxAlpine = "nginx:alpine"

// e04DefaultNginxConfiguration is defaultNginxConfiguration().
func e04DefaultNginxConfiguration(spa bool) string {
	if spa {
		return `server {
    absolute_redirect off;

    location / {
        root /usr/share/nginx/html;
        index index.html;
        try_files $uri $uri/ /index.html;
    }

    # Handle 404 errors
    error_page 404 /404.html;
    location = /404.html {
        root /usr/share/nginx/html;
        internal;
    }

    # Handle server errors (50x)
    error_page 500 502 503 504 /50x.html;
    location = /50x.html {
        root /usr/share/nginx/html;
        internal;
    }
}`
	}

	return `server {
    absolute_redirect off;

    location / {
        root /usr/share/nginx/html;
        index index.html index.htm;
        try_files $uri $uri.html $uri/ =404;
    }

    # Handle 404 errors
    error_page 404 /404.html;
    location = /404.html {
        root /usr/share/nginx/html;
        internal;
    }

    # Handle server errors (50x)
    error_page 500 502 503 504 /50x.html;
    location = /50x.html {
        root /usr/share/nginx/html;
        internal;
    }
}`
}

// e04DeployStaticBuildPack is deploy_static_buildpack().
func (e *Engine) e04DeployStaticBuildPack(ctx context.Context) error {
	e.log("Starting deployment of " + e.App.GitRepository + ":" + e.App.GitBranch + " to " + e.Server.Name + ".")

	if err := e.prepareBuilderImage(ctx); err != nil {
		return err
	}
	if err := e.e03CheckGitIfBuildNeeded(ctx); err != nil {
		return err
	}
	e.e03GenerateImageNames()
	if !e.Deployment.ForceRebuild {
		local, err := e.e03CheckImageLocallyOrRemotely(ctx)
		if err != nil {
			return err
		}
		if skip, err := e.e03ShouldSkipBuild(ctx, local); err != nil || skip {
			return err
		}
	}
	saveKnownHosts := func(lines []string) error {
		if e.Hooks.SaveGitSSHKnownHosts == nil {
			return nil
		}

		return e.Hooks.SaveGitSSHKnownHosts(ctx, lines)
	}
	if err := e.CloneRepository(ctx, e.e03GitImporter(), saveKnownHosts); err != nil {
		return err
	}
	if err := e.e03CleanupGit(ctx); err != nil {
		return err
	}
	if err := e.generateComposeFile(ctx); err != nil {
		return err
	}
	if err := e.e03SaveBuildtimeEnvironmentVariables(ctx); err != nil {
		return err
	}
	if err := e.e04BuildStaticImage(ctx); err != nil {
		return err
	}
	if err := e.saveRuntimeEnvironmentVariables(ctx); err != nil {
		return err
	}
	if err := e.e03PushToDockerRegistry(); err != nil {
		return err
	}

	return e.rollingUpdate(ctx)
}

// e04StaticImage is staticImage(): a stored value that Coolify no longer
// supports stops the deployment instead of building with another image.
func (e *Engine) e04StaticImage() (string, error) {
	if e.App.StaticImage == e04StaticImageNginxAlpine {
		return e04StaticImageNginxAlpine, nil
	}

	return "", e01NewDeploymentError(
		"The static image '%s' is not supported. Select a supported web server (%s) in the application settings and deploy again.",
		e.App.StaticImage,
		e04StaticImageNginxAlpine,
	)
}

// e04NginxWorkerProcessesStep is staticNginxWorkerProcessesStep(): the stock
// nginx.conf starts one worker per host CPU, not per container limit. Each
// worker reserves Linux AIO events, so the step uses the CPU limit (rounded up),
// or 2 without a limit.
func (e *Engine) e04NginxWorkerProcessesStep() string {
	workers := 2
	if limit, err := strconv.ParseFloat(strings.TrimSpace(e.App.LimitsCpus), 64); err == nil && limit > 0 {
		workers = int(math.Ceil(limit))
	}

	return fmt.Sprintf("RUN sed -i 's/^worker_processes.*/worker_processes %d;/' /etc/nginx/nginx.conf", workers)
}

// e04BuildStaticImage is build_static_image(): write the Dockerfile, the nginx
// configuration and the build script, then build the image from the checkout.
func (e *Engine) e04BuildStaticImage(ctx context.Context) error {
	image, err := e.e04StaticImage()
	if err != nil {
		return err
	}
	e.log("----------------------------------------")
	e.log("Static deployment. Copying static assets to the image.")
	if e.App.StaticImage != "" {
		e.log("Pulling latest image (" + image + ") from the registry.")
		if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "docker pull "+e01EscapeShellValue(image))); err != nil {
			return fmt.Errorf("pull the static image %s: %w", image, err)
		}
	}

	dockerfile := "FROM " + image + `
        WORKDIR /usr/share/nginx/html/
        LABEL coolify.deploymentId=` + e.Deployment.UUID + `
        COPY . .
        RUN rm -f /usr/share/nginx/html/nginx.conf
        RUN rm -f /usr/share/nginx/html/Dockerfile
        RUN rm -f /usr/share/nginx/html/docker-compose.yaml
        RUN rm -f /usr/share/nginx/html/.env
        COPY ./nginx.conf /etc/nginx/conf.d/default.conf
` + e.e04NginxWorkerProcessesStep()

	nginxConfig := e.App.CustomNginxConfiguration
	if nginxConfig == "" {
		nginxConfig = e04DefaultNginxConfiguration(e.App.Settings.IsSPA)
	}

	buildCommand := e.e04BuildCommand()
	base64BuildCommand := e01Base64Of(buildCommand)

	commands := []string{
		"echo '" + e01Base64Of(dockerfile) + "' | base64 -d | tee " + e.workdir + "/Dockerfile > /dev/null",
		"echo '" + e01Base64Of(nginxConfig) + "' | base64 -d | tee " + e.workdir + "/nginx.conf > /dev/null",
		"echo '" + base64BuildCommand + "' | base64 -d | tee " + e03BuildScriptPath + " > /dev/null",
		"cat " + e03BuildScriptPath,
		"bash " + e03BuildScriptPath,
	}
	for _, command := range commands {
		if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, command)); err != nil {
			return fmt.Errorf("build the static image: %w", err)
		}
	}
	e.log("Building docker image completed.")

	return nil
}

// e04BuildCommand is the docker build that copies the checkout into the image.
func (e *Engine) e04BuildCommand() string {
	if e.buildKitSupported {
		return "DOCKER_BUILDKIT=1 docker build " + e.addHosts +
			" --network host -f " + e.workdir + "/Dockerfile" +
			" --progress plain -t " + e.productionImageName + " " + e.workdir
	}

	return "docker build " + e.addHosts +
		" --network host -f " + e.workdir + "/Dockerfile" +
		" -t " + e.productionImageName + " " + e.workdir
}
