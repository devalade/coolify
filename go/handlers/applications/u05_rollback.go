package applications

// U-05: the rollback screen of App\Livewire\Project\Application\Rollback and
// App\Actions\Application\GetRollbackImages.

import (
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/containerfiles"
	"app/internal/docker"
	"app/internal/ssh"
	"app/models"
)

// u05RegistryDeploymentLimit is GetRollbackImages::REGISTRY_DEPLOYMENTS_LIMIT.
const u05RegistryDeploymentLimit = 10

// u05RollbackImage is one image that the application can roll back to.
type u05RollbackImage struct {
	Tag           string  `json:"tag"`
	CreatedAt     *string `json:"createdAt"`
	IsCurrent     bool    `json:"isCurrent"`
	Source        string  `json:"source"`
	Rollbackable  bool    `json:"rollbackable"`
	IsPullRequest bool    `json:"isPullRequest"`
	IsCommit      bool    `json:"isCommit"`
}

// u05RollbackView is the rollback page.
type u05RollbackView struct {
	Images            []u05RollbackImage `json:"images"`
	Current           *string            `json:"current"`
	ImagesToKeep      int32              `json:"imagesToKeep"`
	RetentionDisabled bool               `json:"retentionDisabled"`
	CanUpdate         bool               `json:"canUpdate"`
	CanDeploy         bool               `json:"canDeploy"`
	LoadError         string             `json:"loadError"`
}

// U05Rollback answers GET .../application/{application}/rollback.
func U05Rollback(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	canUpdate, err := u05Allows(r, page, "update")
	if err != nil {
		return web.Fail(err)
	}
	canDeploy, err := u05Allows(r, page, "deploy")
	if err != nil {
		return web.Fail(err)
	}
	imagesToKeep := int32(2)
	if page.Application.Settings != nil && page.Application.Settings.DockerImagesToKeep > 0 {
		imagesToKeep = page.Application.Settings.DockerImagesToKeep
	}
	retentionDisabled := page.Server != nil && page.Server.Settings != nil && page.Server.Settings.DisableApplicationImageRetention

	current, images, loadError := u05RollbackImages(r, page)
	view := u05RollbackView{
		Current:           current,
		ImagesToKeep:      imagesToKeep,
		RetentionDisabled: retentionDisabled,
		CanUpdate:         canUpdate,
		CanDeploy:         canDeploy,
		LoadError:         loadError,
		Images:            images,
	}

	return inertia.Render("Project/Application/Rollback", inertia.Props{
		"screen":   page.Screen,
		"rollback": view,
	})
}

// u05RollbackImages lists the images of the server and of the registry, as
// GetRollbackImages::handle does.
func u05RollbackImages(r *web.Request, page *u05Page) (*string, []u05RollbackImage, string) {
	images := []u05RollbackImage{}
	seen := map[string]bool{}
	var current *string
	loadError := ""
	repositories := u05ImageRepositories(page.Application)

	if page.Server != nil && page.Server.IsFunctional() {
		target, err := containerfiles.TargetForServer(r.Context(), page.Server)
		if err == nil {
			runner := ssh.NewRunner(ssh.DefaultOptions())
			current = u05CurrentTag(r, runner, target, page)
			result, err := runner.Run(r.Context(), target, []string{"docker images --format '{{.Repository}}#{{.Tag}}#{{.CreatedAt}}'"}, ssh.RunOptions{})
			if err != nil {
				loadError = "The images of the server could not be listed."
			} else {
				for _, line := range strings.Split(result.Stdout, "\n") {
					parts := strings.Split(strings.TrimSpace(line), "#")
					if len(parts) < 2 || parts[1] == "" {
						continue
					}
					if !u05MatchesRepository(repositories, parts[0]) {
						continue
					}
					if seen[parts[1]] {
						continue
					}
					seen[parts[1]] = true
					created := parts[2]
					images = append(images, u05RollbackImageOf(parts[1], &created, "local", current))
				}
			}
		}
	}
	for _, image := range u05RegistryRollbackImages(r, page, current) {
		if !seen[image.Tag] {
			seen[image.Tag] = true
			images = append(images, image)
		}
	}

	return current, images, loadError
}

// u05ImageRepositories is the image name of an application without Compose.
func u05ImageRepositories(application *models.Application) []string {
	if application.BuildPack == models.BuildPackDockerCompose {
		return []string{application.UUID + "_"}
	}
	if application.DockerRegistryImageName != nil && *application.DockerRegistryImageName != "" {
		return []string{*application.DockerRegistryImageName}
	}

	return []string{application.UUID}
}

// u05MatchesRepository keeps the images of the application only, so a similar
// name does not appear in the list.
func u05MatchesRepository(repositories []string, repository string) bool {
	for _, candidate := range repositories {
		if strings.HasSuffix(candidate, "_") {
			if strings.HasPrefix(repository, candidate) {
				return true
			}

			continue
		}
		if repository == candidate {
			return true
		}
	}

	return false
}

// u05CurrentTag is the image tag of the running production containers.
func u05CurrentTag(r *web.Request, runner *ssh.Runner, target ssh.Target, page *u05Page) *string {
	result, err := runner.Run(r.Context(), target, docker.DockerPsByOwnerCommands("application", page.Application.UUID, nil, "{{json .}}", false, nil), ssh.RunOptions{})
	if err != nil {
		return nil
	}
	repositories := u05ImageRepositories(page.Application)
	tags := []string{}
	for _, container := range docker.ParseContainerJSONLines(result.Stdout) {
		image, _ := container["Image"].(string)
		if image == "" || !u05MatchesRepository(repositories, strings.SplitN(image, ":", 2)[0]) {
			continue
		}
		tag := u05ImageTag(image)
		if tag == nil {
			continue
		}
		found := false
		for _, existing := range tags {
			if existing == *tag {
				found = true
			}
		}
		if !found {
			tags = append(tags, *tag)
		}
	}
	if len(tags) != 1 {
		return nil
	}

	return &tags[0]
}

// u05ImageTag is GetRollbackImages::imageTag().
func u05ImageTag(reference string) *string {
	if strings.Contains(reference, "@") {
		return nil
	}
	lastColon := strings.LastIndex(reference, ":")
	lastSlash := strings.LastIndex(reference, "/")
	if lastColon < 0 || (lastSlash >= 0 && lastColon < lastSlash) {
		return nil
	}
	tag := reference[lastColon+1:]
	if tag == "" {
		return nil
	}

	return &tag
}

// u05RegistryRollbackImages are the commits of the recent successful
// production deployments that pushed an image to the registry.
func u05RegistryRollbackImages(r *web.Request, page *u05Page, current *string) []u05RollbackImage {
	application := page.Application
	if application.DockerRegistryImageName == nil || *application.DockerRegistryImageName == "" ||
		application.BuildPack == models.BuildPackDockerImage ||
		application.BuildPack == models.BuildPackDockerCompose ||
		(application.Dockerfile != nil && *application.Dockerfile != "") {
		return nil
	}
	type commitRow struct {
		Commit     string  `db:"commit"`
		DeployedAt *string `db:"deployed_at"`
	}
	rows, err := db.Table("application_deployment_queues").
		WhereEq("application_id", fmt.Sprint(application.ID)).
		WhereEq("status", string(models.DeploymentFinished)).
		WhereEq("pull_request_id", 0).
		WhereNotNull("commit").
		WhereNe("commit", "HEAD").
		SelectRaw("commit, max(updated_at) as deployed_at").
		GroupBy("commit").
		OrderByDesc("deployed_at").
		Limit(u05RegistryDeploymentLimit).
		Get[commitRow](r)
	if err != nil {
		return nil
	}
	images := make([]u05RollbackImage, 0, len(rows))
	for _, row := range rows {
		tag := row.Commit
		if len(tag) > 128 {
			tag = tag[:128]
		}
		images = append(images, u05RollbackImageOf(tag, row.DeployedAt, "registry", current))
	}

	return images
}

// u05RollbackImageOf is one image row with its rollback eligibility.
func u05RollbackImageOf(tag string, createdAt *string, source string, current *string) u05RollbackImage {
	isCommit := u05CommitPattern.MatchString(tag)
	isPullRequest := u05PullRequestTag.MatchString(tag)
	isCurrent := current != nil && *current == tag

	return u05RollbackImage{
		Tag:           tag,
		CreatedAt:     createdAt,
		IsCurrent:     isCurrent,
		Source:        source,
		Rollbackable:  isCommit || isPullRequest,
		IsPullRequest: isPullRequest,
		IsCommit:      isCommit,
	}
}

// U05RollbackSettings answers POST .../rollback/settings: images to keep.
func U05RollbackSettings(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireUpdate(r, page); failure != nil {
		return failure
	}
	var form struct {
		DockerImagesToKeep string `json:"docker_images_to_keep"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	value, err := strconv.Atoi(strings.TrimSpace(form.DockerImagesToKeep))
	if err != nil || value < 0 || value > 100 {
		return web.Invalid("docker_images_to_keep", "The images to keep must be a whole number between 0 and 100.")
	}
	if page.Application.Settings == nil {
		return web.Fail(fmt.Errorf("application %d has no settings row", page.Application.ID))
	}
	if err := model.Update(r, page.Application.Settings, db.Values{"docker_images_to_keep": int32(value)}); err != nil {
		return web.Fail(fmt.Errorf("save the image retention of application %d: %w", page.Application.ID, err))
	}
	u04FlashToast(r, "success", "Settings saved.")

	return web.Back()
}

// U05RollbackImage answers POST .../rollback/image: roll back to an image tag.
func U05RollbackImage(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireDeploy(r, page); failure != nil {
		return failure
	}
	var form struct {
		Tag string `json:"tag"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	tag := strings.TrimSpace(form.Tag)
	if tag == "" || (!u05CommitPattern.MatchString(tag) && !u05PullRequestTag.MatchString(tag)) {
		u04FlashToast(r, "error", "Rollback did not start.")

		return web.Back()
	}

	allowed, err := u05AllowsRollbackTo(r, page, tag)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		u04FlashToast(r, "error", "Rollback did not start. The commit is not a rollback image or a successful deployment of this application.")

		return web.Back()
	}
	deploymentUUID, err := u05NewID()
	if err != nil {
		return web.Fail(err)
	}
	result, err := u05QueueDeployment(r.Context(), page.Application, u05QueueOptions{
		DeploymentUUID: deploymentUUID,
		Commit:         tag,
		Rollback:       true,
	})
	if err != nil {
		return web.Fail(err)
	}
	if result == "queue_full" {
		u04FlashToast(r, "error", "Deployment queue full")

		return web.Back()
	}

	return web.Redirect(page.DeploymentHref(deploymentUUID))
}

// u05AllowsRollbackTo is GetRollbackImages::allowsRollbackTo(): the tag is a
// listed rollback image, or the commit of a successful production deployment.
func u05AllowsRollbackTo(r *web.Request, page *u05Page, tag string) (bool, error) {
	deployed, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(page.Application.ID)).
		WhereEq("status", string(models.DeploymentFinished)).
		WhereEq("pull_request_id", 0).
		WhereEq("rollback", false).
		WhereEq("commit", tag).
		Exists(r)
	if err != nil {
		return false, fmt.Errorf("look for a deployment of commit %s: %w", tag, err)
	}
	if deployed {
		return true, nil
	}
	_, images, _ := u05RollbackImages(r, page)
	for _, image := range images {
		if image.Tag == tag {
			return true, nil
		}
	}

	return false, nil
}
