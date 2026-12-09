package imagescan

import (
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"app/models"
)

// E21dResourceTypes are the resource types of a security page URL.
var E21dResourceTypes = []string{"application", "service", "database"}

var e21dAdvisoryIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// E21dIsScanTarget is true for an application or database of a service, or a
// standalone database, whose image Coolify scans.
func E21dIsScanTarget(owner E21dOwner) bool {
	return !owner.ExcludedFromStatus && strings.TrimSpace(owner.Image) != ""
}

// E21dConfiguredImage is the image of a database or a service application or
// database, with the Coolify variables of the service resolved when they set
// it.
func E21dConfiguredImage(owner E21dOwner) string {
	image := strings.TrimSpace(owner.Image)
	if !E21dHasComposeVariable(image) || !owner.IsServiceMember() {
		return image
	}
	values := map[string]string{}
	for _, key := range E21dComposeImageKeys(image) {
		if value, ok := owner.Environment[key]; ok {
			values[key] = value
		}
	}
	resolved, ok := E21dInterpolateComposeImage(image, values)
	if !ok {
		return image
	}

	return resolved
}

// E21dRunsOtherImage is true when the resource now runs another image than the
// scanned one. It is decided from the configuration and the deployments,
// without a call to the server.
func E21dRunsOtherImage(scan *models.ImageScan, owner E21dOwner) bool {
	if scan == nil {
		return false
	}
	if owner.IsApplication() {
		switch owner.BuildPack {
		case "dockercompose":
			return false
		case "dockerimage":
			return !e21dSameImage(e21dDockerImageRef(owner), scan.ImageRef)
		default:
			return e21dBuiltCommitChanged(owner, scan)
		}
	}

	return !e21dSameImage(E21dConfiguredImage(owner), scan.ImageRef)
}

// E21dCurrentImageRef is the image an application runs now, named like the
// deploy job names it. Nil when Coolify cannot tell.
func E21dCurrentImageRef(owner E21dOwner) *string {
	var ref *string
	switch {
	case owner.BuildPack == "dockercompose":
		return nil
	case owner.BuildPack == "dockerimage":
		value := e21dDockerImageRef(owner)
		ref = &value
	case owner.Dockerfile != nil && strings.TrimSpace(*owner.Dockerfile) != "":
		name := owner.UUID
		if owner.DockerRegistryImageName != nil && *owner.DockerRegistryImageName != "" {
			name = *owner.DockerRegistryImageName
		}
		value := name + ":latest"
		ref = &value
	default:
		ref = e21dBuiltImageRef(owner)
	}
	if ref == nil {
		return nil
	}
	if _, err := ParseImageRef(*ref); err != nil {
		return nil
	}

	return ref
}

func e21dDockerImageRef(owner E21dOwner) string {
	name := ""
	if owner.DockerRegistryImageName != nil {
		name = strings.TrimSpace(*owner.DockerRegistryImageName)
	}
	if name == "" {
		return ""
	}
	tag := "latest"
	if owner.DockerRegistryImageTag != nil && strings.TrimSpace(*owner.DockerRegistryImageTag) != "" {
		tag = strings.TrimSpace(*owner.DockerRegistryImageTag)
	}
	if strings.HasPrefix(tag, "sha256-") {
		return name + "@sha256:" + strings.TrimPrefix(tag, "sha256-")
	}

	return name + ":" + tag
}

func e21dBuiltImageRef(owner E21dOwner) *string {
	commit := e21dUsableCommit(owner.LatestDeploymentCommit)
	if commit == nil {
		return nil
	}
	name := owner.UUID
	if owner.DockerRegistryImageName != nil && *owner.DockerRegistryImageName != "" {
		name = *owner.DockerRegistryImageName
	}
	tag := *commit
	if len(tag) > 128 {
		tag = tag[:128]
	}
	value := name + ":" + tag

	return &value
}

func e21dBuiltCommitChanged(owner E21dOwner, scan *models.ImageScan) bool {
	deployed := e21dUsableCommit(owner.LatestDeploymentCommit)
	var scanned *string
	if scan.DeploymentQueue != nil {
		scanned = e21dUsableCommit(e21dOptionalStringField(map[string]any{"commit": scan.DeploymentQueue.Commit}, "commit"))
	}
	if scanned == nil {
		if parsed, err := ParseImageRef(scan.ImageRef); err == nil {
			scanned = parsed.Tag
		}
	}
	if deployed == nil || scanned == nil || *scanned == "latest" {
		return false
	}

	return !strings.HasPrefix(*deployed, *scanned) && !strings.HasPrefix(*scanned, *deployed)
}

func e21dUsableCommit(commit *string) *string {
	if commit == nil {
		return nil
	}
	text := strings.TrimSpace(*commit)
	if text == "" || text == "HEAD" {
		return nil
	}

	return &text
}

// E21dStoredFixedCount is the relevant findings of a scan that an action fixes,
// from its stored security status.
func E21dStoredFixedCount(scan *models.ImageScan) int {
	return e21dInt(e21dDataGet(e21dDataGet(e21dSummaryValue(scan), "security"), "facts.counts.relevant_fixed"))
}

// E21dSummaryFor is the summary of a scan before its security status is added:
// the number of ignored findings, the end-of-life OS, and whether the report
// was cut.
func E21dSummaryFor(findings []Finding, ignores *IgnoreMatcher, eol *E21dEOL, truncated bool) map[string]any {
	ignored := 0
	for _, finding := range findings {
		if ignores != nil && ignores.Matches(finding) != nil {
			ignored++
		}
	}
	var eolValue any
	if eol != nil {
		eolValue = map[string]any{"name": eol.Name, "version": eol.Version}
	}

	return map[string]any{
		"ignored":    ignored,
		"eol_distro": eolValue,
		"truncated":  truncated,
	}
}

// E21dAdvisoryURL is a link to the advisory: NVD for CVE IDs, GitHub for GHSA
// IDs, else nil.
func E21dAdvisoryURL(id string) *string {
	if !E21dIsAdvisoryID(id) {
		return nil
	}
	switch {
	case strings.HasPrefix(id, "CVE-"):
		value := "https://nvd.nist.gov/vuln/detail/" + id

		return &value
	case strings.HasPrefix(id, "GHSA-"):
		value := "https://github.com/advisories/" + id

		return &value
	default:
		return nil
	}
}

// E21dIsAdvisoryID is true for an ID Coolify may put in a link.
func E21dIsAdvisoryID(id string) bool {
	return e21dAdvisoryIDPattern.MatchString(id)
}

// E21dExploitLikelihood is low, medium, or high from the EPSS score.
func E21dExploitLikelihood(epss *float64) *string {
	if epss == nil {
		return nil
	}
	var value string
	switch {
	case *epss < 0.1:
		value = "low"
	case *epss < 0.5:
		value = "medium"
	default:
		value = "high"
	}

	return &value
}

// E21dComposeImagePair is one service of a compose file and the image it starts.
type E21dComposeImagePair struct {
	Service string
	Image   string
}

// E21dComposeServiceNames is the Compose service of each image name of the
// stored Compose file, the first service when several use the image.
func E21dComposeServiceNames(owner E21dOwner) map[string]string {
	names := map[string]string{}
	for _, pair := range e21dComposeImagePairs(owner) {
		name := E21dImageName(pair.Image)
		if _, ok := names[name]; !ok {
			names[name] = pair.Service
		}
	}

	return names
}

// e21dComposeImagePairs are the images that the services of the stored Compose
// file start, in file order.
func e21dComposeImagePairs(owner E21dOwner) []E21dComposeImagePair {
	if !owner.IsCompose() {
		return nil
	}
	services, err := parseComposeYAML(owner.ComposeYAML)
	if err != nil {
		return nil
	}
	images := map[string]string{}
	for name, raw := range services {
		service, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		image, ok := service["image"].(string)
		if ok && strings.TrimSpace(image) != "" {
			images[name] = strings.TrimSpace(image)
		}
	}
	resolved := E21dResolveComposeImages(owner, images)
	pairs := make([]E21dComposeImagePair, 0, len(resolved))
	for _, name := range composeServiceOrder(owner.ComposeYAML) {
		if image, ok := resolved[name]; ok {
			pairs = append(pairs, E21dComposeImagePair{Service: name, Image: image})
		}
	}

	return pairs
}

// e21dComposeImages are the images that the services of the stored Compose file
// start, keyed by service name.
func e21dComposeImages(owner E21dOwner) map[string]string {
	images := map[string]string{}
	for _, pair := range e21dComposeImagePairs(owner) {
		images[pair.Service] = pair.Image
	}

	return images
}

// composeServiceOrder reads the service names of a compose file in file order.
func composeServiceOrder(yamlText string) []string {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(yamlText), &document); err != nil || len(document.Content) == 0 {
		return nil
	}
	root := document.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(root.Content); index += 2 {
		if root.Content[index].Value != "services" {
			continue
		}
		services := root.Content[index+1]
		if services.Kind != yaml.MappingNode {
			return nil
		}
		names := make([]string, 0, len(services.Content)/2)
		for serviceIndex := 0; serviceIndex+1 < len(services.Content); serviceIndex += 2 {
			names = append(names, services.Content[serviceIndex].Value)
		}

		return names
	}

	return nil
}

// E21dResolveComposeImages is the images that Compose services of the owner
// start. Each variable in an image gets the value of the environment variable,
// else its default.
func E21dResolveComposeImages(owner E21dOwner, images map[string]string) map[string]string {
	resolved := map[string]string{}
	for name, image := range images {
		ref, ok := E21dInterpolateComposeImage(image, owner.Environment)
		if !ok {
			continue
		}
		ref = strings.TrimSpace(ref)
		if ref != "" && !E21dHasComposeVariable(ref) {
			resolved[name] = ref
		}
	}

	return resolved
}

// E21dImageName is the image name without its tag or digest.
func E21dImageName(imageRef string) string {
	name := strings.ToLower(strings.TrimSpace(strings.SplitN(imageRef, "@", 2)[0]))
	if index := strings.LastIndex(name, ":"); index >= 0 && index > strings.LastIndex(name, "/") {
		name = name[:index]
	}

	return name
}

// E21dUncheckedImage is one image of a Compose app without a completed result.
type E21dUncheckedImage struct {
	Name *string `json:"name"`
	Ref  string  `json:"ref"`
}

// E21dUncheckedComposeRefs are the images of a Compose application without a
// completed result in its current deployment.
func E21dUncheckedComposeRefs(owner E21dOwner, currentScans []*models.ImageScan, deploymentRows []*models.ImageScan) []E21dUncheckedImage {
	if !owner.IsCompose() {
		return []E21dUncheckedImage{}
	}

	var deploymentID *int64
	if len(currentScans) > 0 {
		deploymentID = currentScans[0].DeploymentQueueID
	}
	rows := currentScans
	if deploymentID != nil && deploymentRows != nil {
		rows = deploymentRows
	}

	pairs := e21dComposeImagePairs(owner)
	unchecked := []E21dUncheckedImage{}

	if deploymentID != nil {
		for _, row := range rows {
			if row.Status == models.ImageScanCompleted {
				continue
			}
			ref := row.ImageRef
			var name *string
			for _, pair := range pairs {
				if E21dImageName(pair.Image) == E21dImageName(ref) {
					service := pair.Service
					name = &service

					break
				}
			}
			unchecked = append(unchecked, E21dUncheckedImage{Name: name, Ref: ref})
		}
	}

	rowNames := []string{}
	for _, row := range rows {
		name := E21dImageName(row.ImageRef)
		if !containsString(rowNames, name) {
			rowNames = append(rowNames, name)
		}
	}
	for _, pair := range pairs {
		imageName := E21dImageName(pair.Image)
		if containsString(rowNames, imageName) {
			continue
		}
		name := pair.Service
		unchecked = append(unchecked, E21dUncheckedImage{Name: &name, Ref: pair.Image})
	}

	return unchecked
}

// E21dUncheckedComposeImages is the number of images of a Compose app without a
// completed result in its current deployment.
func E21dUncheckedComposeImages(owner E21dOwner, currentScans []*models.ImageScan, deploymentRows []*models.ImageScan) int {
	return len(E21dUncheckedComposeRefs(owner, currentScans, deploymentRows))
}

// parseComposeYAML reads the services of a compose file.
func parseComposeYAML(yamlText string) (map[string]any, error) {
	if strings.TrimSpace(yamlText) == "" {
		return nil, e21dErrorf("empty compose file")
	}
	var document map[string]any
	if err := yaml.Unmarshal([]byte(yamlText), &document); err != nil {
		return nil, err
	}
	services, ok := document["services"].(map[string]any)
	if !ok {
		return nil, e21dErrorf("compose file without services")
	}

	return services, nil
}
