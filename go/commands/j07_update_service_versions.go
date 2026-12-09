package commands

// J-07: services:update-versions is App\Console\Commands\UpdateServiceVersions.
// It reads the image tag of every template, asks the registry for the newest
// release of the same branch, and rewrites the image line while keeping the
// comments of the file.

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.yaml.in/yaml/v3"

	"app/internal/versions"
)

// The registry endpoints the command reads. They are variables so a test can
// point them at a local server.
var (
	j07DockerHubBase = "https://hub.docker.com/v2/repositories/"
	j07GitHubAPIBase = "https://api.github.com/users/"
	j07QuayBase      = "https://quay.io/api/v1/repository/"
	j07CodebergBase  = "https://codeberg.org/api/packages/"
)

var (
	j07SemverTag       = regexp.MustCompile(`^v?\d+\.\d+(\.\d+)?(\.\d+)?$`)
	j07PrereleaseTag   = regexp.MustCompile(`(?i)-(rc|beta|alpha|dev|test|pre|snapshot)`)
	j07DateTag         = regexp.MustCompile(`^\d{4}\.\d{2}\.(\d{2}|\d)`)
	j07ReleaseTag      = regexp.MustCompile(`^RELEASE\.\d{4}-\d{2}-\d{2}`)
	j07SimpleSemver    = regexp.MustCompile(`^\d+\.\d+(\.\d+)?$`)
	j07MajorOnlyTag    = regexp.MustCompile(`^\d+$`)
	j07DateStartTag    = regexp.MustCompile(`^\d{4}\.\d{2}\.\d{2}`)
	j07MajorTagPrefix  = regexp.MustCompile(`^v?(\d+)\.`)
	j07DateParts       = regexp.MustCompile(`^(\d{4})\.(\d{2})\.(\d{1,2})`)
	j07ReleaseParts    = regexp.MustCompile(`^RELEASE\.(\d{4})-(\d{2})-(\d{2})T(\d{2})-(\d{2})-(\d{2})Z`)
	j07ServicesHeader  = regexp.MustCompile(`^services:`)
	j07ServiceHeader   = regexp.MustCompile(`^  ([\w-]+):`)
	j07ImageLine       = regexp.MustCompile(`^(\s+)image:\s*(.+)$`)
	j07NonIndentedLine = regexp.MustCompile(`^\S`)
)

// j07CustomRegistries are the registries the command cannot query.
var j07CustomRegistries = []string{
	"docker.elastic.co/",
	"docker.n8n.io/",
	"docker.flipt.io/",
	"docker.getoutline.com/",
	"cr.weaviate.io/",
	"downloads.unstructured.io/",
	"budibase.docker.scarf.sh/",
	"calcom.docker.scarf.sh/",
	"code.forgejo.org/",
	"registry.supertokens.io/",
	"registry.rocket.chat/",
	"nabo.codimd.dev/",
	"gcr.io/",
}

// j07Tag is one tag of a registry, with the digest that groups its aliases.
type j07Tag struct {
	Name   string
	Digest string
}

// j07MajorUpdate is a template whose image has a higher major version.
type j07MajorUpdate struct {
	Repository     string
	Current        string
	CurrentMajor   int
	AvailableMajor int
	RegistryURL    string
}

// j07VersionStats counts the templates of one run.
type j07VersionStats struct {
	total   int
	updated int
	failed  int
	skipped int
}

// UpdateServiceVersions refreshes the image tags of the service templates.
type UpdateServiceVersions struct {
	service string
	dryRun  bool
	// registry is part of the PHP signature; the PHP command never filters by
	// it, so neither does this port.
	registry string

	stats               j07VersionStats
	registryCache       map[string][]j07Tag
	majorVersionUpdates []j07MajorUpdate
	client              *http.Client
}

func (*UpdateServiceVersions) Name() string { return "services:update-versions" }

func (*UpdateServiceVersions) Description() string {
	return "Update service template files with latest Docker image versions from registries"
}

func (c *UpdateServiceVersions) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.service, "service", "", "Update one service template")
	flags.BoolVar(&c.dryRun, "dry-run", false, "Show what would be updated without making changes")
	flags.StringVar(&c.registry, "registry", "", "Filter by registry (dockerhub, ghcr, quay, codeberg)")
}

func (c *UpdateServiceVersions) Run(ctx context.Context, con *console.Console) error {
	con.Info("Starting service version update...")

	files, err := c.templateFiles(ctx)
	if err != nil {
		return err
	}

	c.stats = j07VersionStats{total: len(files)}
	c.registryCache = map[string][]j07Tag{}
	c.majorVersionUpdates = nil
	if c.client == nil {
		c.client = &http.Client{Timeout: 50 * time.Second}
	}

	for _, file := range files {
		c.processTemplate(ctx, con, file)
	}

	con.NewLine()
	c.displayStats(con)

	return nil
}

// templateFiles lists templates/compose/*.yaml, or the one template the
// --service option names.
func (c *UpdateServiceVersions) templateFiles(ctx context.Context) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(j07BasePath(ctx), "templates", "compose", "*.yaml"))
	if err != nil {
		return nil, fmt.Errorf("list the service templates: %w", err)
	}
	if c.service == "" {
		return files, nil
	}

	filtered := make([]string, 0, 1)
	for _, file := range files {
		if filepath.Base(file) == c.service+".yaml" {
			filtered = append(filtered, file)
		}
	}

	return filtered, nil
}

// processTemplate updates one template in place, or reports why it could not.
func (c *UpdateServiceVersions) processTemplate(ctx context.Context, con *console.Console, filePath string) {
	filename := filepath.Base(filePath)
	con.Infof("Processing: %s", filename)

	content, err := os.ReadFile(filePath)
	if err != nil {
		con.Errorf("  Failed: %v", err)
		c.stats.failed++
		con.NewLine()

		return
	}

	images, err := j07ServiceImages(string(content))
	if err != nil {
		con.Errorf("  Failed: %v", err)
		c.stats.failed++
		con.NewLine()

		return
	}
	if len(images) == 0 {
		con.Warnf("  No services found in %s", filename)
		c.stats.skipped++
		con.NewLine()

		return
	}

	updatedImages := map[string]string{}
	updated := false
	for _, service := range images {
		currentImage := service.Image
		if strings.Contains(currentImage, ":latest") {
			con.Warnf("  %s: %s (using 'latest' tag)", service.Name, currentImage)
			if registryURL := j07RegistryURL(currentImage); registryURL != "" {
				con.Linef("    → Manual review: %s", registryURL)
			}
		}

		latestVersion := c.getLatestVersion(ctx, con, currentImage)
		if latestVersion != "" && latestVersion != currentImage {
			con.Linef("  %s: %s → %s", service.Name, currentImage, latestVersion)
			updatedImages[service.Name] = latestVersion
			updated = true
			continue
		}

		con.Linef("  %s: %s (up to date)", service.Name, currentImage)
	}

	if !updated {
		c.stats.skipped++
		con.NewLine()

		return
	}

	if c.dryRun {
		con.Warn("  [DRY RUN] Would update this file")
		c.stats.updated++
		con.NewLine()

		return
	}

	if err := j07UpdateYAMLFile(filePath, string(content), updatedImages); err != nil {
		con.Errorf("  Failed: %v", err)
		c.stats.failed++

		return
	}

	c.stats.updated++
	con.NewLine()
}

// j07ServiceImage is one service entry of a template, in file order.
type j07ServiceImage struct {
	Name  string
	Image string
}

// j07ServiceImages reads the image of every service, keeping the order of the
// YAML document.
func j07ServiceImages(content string) ([]j07ServiceImage, error) {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(content), &document); err != nil {
		return nil, err
	}
	if len(document.Content) == 0 {
		return nil, nil
	}

	root := document.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, nil
	}

	services := j07MappingValue(root, "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return nil, nil
	}

	images := make([]j07ServiceImage, 0, len(services.Content)/2)
	for index := 0; index+1 < len(services.Content); index += 2 {
		name := services.Content[index]
		config := services.Content[index+1]
		if config.Kind != yaml.MappingNode {
			continue
		}
		image := j07MappingValue(config, "image")
		if image == nil || image.Kind != yaml.ScalarNode {
			continue
		}

		images = append(images, j07ServiceImage{Name: name.Value, Image: image.Value})
	}

	return images, nil
}

// j07MappingValue returns the value of key in a YAML mapping node, or nil.
func j07MappingValue(node *yaml.Node, key string) *yaml.Node {
	for index := 0; index+1 < len(node.Content); index += 2 {
		if node.Content[index].Value == key {
			return node.Content[index+1]
		}
	}

	return nil
}

// getLatestVersion asks the registry that owns the image for its newest tag.
func (c *UpdateServiceVersions) getLatestVersion(ctx context.Context, con *console.Console, image string) string {
	repository, currentTag := j07ParseImage(image)

	var tags []j07Tag
	var err error
	switch {
	case strings.HasPrefix(repository, "ghcr.io/"):
		tags, err = c.githubTags(ctx, repository)
	case strings.HasPrefix(repository, "quay.io/"):
		tags, err = c.quayTags(ctx, repository)
	case strings.HasPrefix(repository, "codeberg.org/"):
		tags, err = c.codebergTags(ctx, repository)
	case strings.HasPrefix(repository, "lscr.io/"):
		tags, err = c.dockerHubTags(ctx, con, repository)
	case j07IsCustomRegistry(repository):
		con.Warnf("  Skipping custom registry: %s", repository)

		return ""
	default:
		tags, err = c.dockerHubTags(ctx, con, repository)
	}

	if err != nil {
		con.Warnf("  Registry API error for %s: %v", repository, err)

		return ""
	}

	return c.findBestTag(tags, currentTag, repository)
}

// j07ParseImage splits an image into its repository and tag. A variable tag
// falls back to latest, as the PHP command does.
func j07ParseImage(image string) (string, string) {
	repository := image
	tag := "latest"
	if index := strings.Index(image, ":"); index >= 0 {
		repository = image[:index]
		tag = image[index+1:]
	}
	if strings.Contains(tag, "$") {
		tag = "latest"
	}

	return repository, tag
}

// j07IsCustomRegistry reports a registry without a public tag API.
func j07IsCustomRegistry(repository string) bool {
	for _, registry := range j07CustomRegistries {
		if strings.HasPrefix(repository, registry) {
			return true
		}
	}

	return false
}

// j07RegistryURL is the registry page a person reviews a latest tag on.
func j07RegistryURL(image string) string {
	repository, _ := j07ParseImage(image)

	if strings.HasPrefix(repository, "ghcr.io/") {
		parts := strings.Split(strings.TrimPrefix(repository, "ghcr.io/"), "/")
		if len(parts) >= 2 {
			return "https://github.com/" + parts[0] + "/" + parts[1] + "/pkgs/container/" + parts[1]
		}
	}

	if strings.HasPrefix(repository, "quay.io/") {
		return "https://quay.io/repository/" + strings.TrimPrefix(repository, "quay.io/") + "?tab=tags"
	}

	if strings.HasPrefix(repository, "codeberg.org/") {
		parts := strings.Split(strings.TrimPrefix(repository, "codeberg.org/"), "/")
		if len(parts) >= 2 {
			return "https://codeberg.org/" + parts[0] + "/-/packages/container/" + parts[1]
		}
	}

	clean := repository
	clean = strings.ReplaceAll(clean, "index.docker.io/", "")
	clean = strings.ReplaceAll(clean, "docker.io/", "")
	clean = strings.ReplaceAll(clean, "lscr.io/", "")
	if !strings.Contains(clean, "/") {
		return "https://hub.docker.com/_/" + clean + "/tags"
	}

	return "https://hub.docker.com/r/" + clean + "/tags"
}

// dockerHubTags reads the newest tags of Docker Hub.
func (c *UpdateServiceVersions) dockerHubTags(ctx context.Context, con *console.Console, repository string) ([]j07Tag, error) {
	if cached, ok := c.registryCache[repository+"_tags"]; ok {
		con.Linef("    [cached] Using cached tags for %s", repository)

		return cached, nil
	}

	clean := repository
	clean = strings.ReplaceAll(clean, "index.docker.io/", "")
	clean = strings.ReplaceAll(clean, "docker.io/", "")
	clean = strings.ReplaceAll(clean, "lscr.io/", "")
	if !strings.Contains(clean, "/") {
		clean = "library/" + clean
	}

	endpoint := j07DockerHubBase + clean + "/tags?page_size=100&ordering=last_updated"
	var response struct {
		Results []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
			Images []struct {
				Digest string `json:"digest"`
			} `json:"images"`
		} `json:"results"`
	}
	if err := c.getJSON(ctx, endpoint, nil, &response); err != nil {
		return nil, err
	}

	tags := make([]j07Tag, 0, len(response.Results))
	for _, result := range response.Results {
		digest := result.Digest
		if digest == "" && len(result.Images) > 0 {
			digest = result.Images[0].Digest
		}
		tags = append(tags, j07Tag{Name: result.Name, Digest: digest})
	}

	c.registryCache[repository+"_tags"] = tags

	return tags, nil
}

// githubTags reads the published versions of a GHCR package.
func (c *UpdateServiceVersions) githubTags(ctx context.Context, repository string) ([]j07Tag, error) {
	parts := strings.Split(strings.TrimPrefix(repository, "ghcr.io/"), "/")
	if len(parts) < 2 {
		return nil, nil
	}

	endpoint := j07GitHubAPIBase + url.PathEscape(parts[0]) + "/packages/container/" + url.PathEscape(parts[1]) + "/versions?per_page=100"
	var response []struct {
		Name     string `json:"name"`
		Metadata struct {
			Container struct {
				Tags []string `json:"tags"`
			} `json:"container"`
		} `json:"metadata"`
	}
	if err := c.getJSON(ctx, endpoint, map[string]string{"Accept": "application/vnd.github.v3+json"}, &response); err != nil {
		return nil, err
	}

	tags := make([]j07Tag, 0, len(response))
	for _, version := range response {
		for _, tag := range version.Metadata.Container.Tags {
			tags = append(tags, j07Tag{Name: tag, Digest: version.Name})
		}
	}

	return tags, nil
}

// quayTags reads the tags of a Quay repository.
func (c *UpdateServiceVersions) quayTags(ctx context.Context, repository string) ([]j07Tag, error) {
	if cached, ok := c.registryCache[repository+"_tags"]; ok {
		return cached, nil
	}

	endpoint := j07QuayBase + strings.TrimPrefix(repository, "quay.io/") + "/tag/?limit=100"
	var response struct {
		Tags []struct {
			Name string `json:"name"`
		} `json:"tags"`
	}
	if err := c.getJSON(ctx, endpoint, nil, &response); err != nil {
		return nil, err
	}

	tags := make([]j07Tag, 0, len(response.Tags))
	for _, tag := range response.Tags {
		tags = append(tags, j07Tag{Name: tag.Name})
	}

	c.registryCache[repository+"_tags"] = tags

	return tags, nil
}

// codebergTags reads the tags of a Codeberg package.
func (c *UpdateServiceVersions) codebergTags(ctx context.Context, repository string) ([]j07Tag, error) {
	if cached, ok := c.registryCache[repository+"_tags"]; ok {
		return cached, nil
	}

	parts := strings.Split(strings.TrimPrefix(repository, "codeberg.org/"), "/")
	if len(parts) < 2 {
		return nil, nil
	}

	endpoint := j07CodebergBase + url.PathEscape(parts[0]) + "/container/" + url.PathEscape(parts[1])
	var response struct {
		Versions []struct {
			Name string `json:"name"`
		} `json:"versions"`
	}
	if err := c.getJSON(ctx, endpoint, nil, &response); err != nil {
		return nil, err
	}

	tags := make([]j07Tag, 0, len(response.Versions))
	for _, version := range response.Versions {
		if version.Name != "" {
			tags = append(tags, j07Tag{Name: version.Name})
		}
	}

	c.registryCache[repository+"_tags"] = tags

	return tags, nil
}

// getJSON reads a registry response into target.
func (c *UpdateServiceVersions) getJSON(ctx context.Context, endpoint string, headers map[string]string, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	response, err := c.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("%s answered %d", endpoint, response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return err
	}

	return json.Unmarshal(body, target)
}

// findBestTag is findBestTag(): the newest tag that keeps the branch of the
// current one.
func (c *UpdateServiceVersions) findBestTag(tags []j07Tag, currentTag, repository string) string {
	if len(tags) == 0 {
		return ""
	}

	if currentTag == "latest" {
		return c.bestTagForLatest(tags, repository)
	}

	c.checkForMajorVersionUpdate(tags, currentTag, repository)

	if j07MajorOnlyTag.MatchString(currentTag) {
		major := currentTag
		pattern := regexp.MustCompile("^" + regexp.QuoteMeta(major) + `(\.\d+)?(\.\d+)?$`)
		names := make([]string, 0, len(tags))
		for _, tag := range tags {
			if pattern.MatchString(tag.Name) {
				names = append(names, tag.Name)
			}
		}
		if len(names) > 0 {
			if best := j07PreferShorterVersion(names); best != "" && best != currentTag {
				return repository + ":" + best
			}
		}
	}

	if j07DateStartTag.MatchString(currentTag) {
		names := make([]string, 0, len(tags))
		for _, tag := range tags {
			if j07DateStartTag.MatchString(tag.Name) {
				names = append(names, tag.Name)
			}
		}
		if len(names) > 0 {
			sorted := j07SortSemanticVersions(names)
			if sorted[0] != currentTag {
				return repository + ":" + sorted[0]
			}
		}

		return ""
	}

	if j07SimpleSemver.MatchString(currentTag) {
		parts := strings.Split(currentTag, ".")
		majorMinor := parts[0] + "." + parts[1]
		names := make([]string, 0, len(tags))
		for _, tag := range tags {
			if strings.HasPrefix(tag.Name, majorMinor) {
				names = append(names, tag.Name)
			}
		}
		if len(names) > 0 {
			best := j07PreferShorterVersion(names)
			if best != "" && versions.AtLeast(best, currentTag) && best != currentTag {
				return repository + ":" + best
			}
		}
	}

	if currentTag == "stable" || currentTag == "lts" || currentTag == "edge" {
		for _, tag := range tags {
			if tag.Name == currentTag {
				return ""
			}
		}
	}

	return ""
}

// bestTagForLatest resolves what the latest tag points to.
func (c *UpdateServiceVersions) bestTagForLatest(tags []j07Tag, repository string) string {
	var latestDigest string
	for _, tag := range tags {
		if tag.Name == "latest" {
			latestDigest = tag.Digest
			break
		}
	}

	if latestDigest != "" {
		versionTags := make([]string, 0, 4)
		for _, tag := range tags {
			if tag.Digest == latestDigest && j07SimpleSemver.MatchString(tag.Name) {
				versionTags = append(versionTags, tag.Name)
			}
		}
		if len(versionTags) > 0 {
			return repository + ":" + j07PreferShorterVersion(versionTags)
		}
	}

	if semver := j07FilterSemanticVersionTags(tags); len(semver) > 0 {
		return repository + ":" + j07PreferShorterVersion(semver)
	}

	return ""
}

// filterSemanticVersionTags keeps released versions and dates, newest first.
func j07FilterSemanticVersionTags(tags []j07Tag) []string {
	names := make([]string, 0, len(tags))
	for _, tag := range tags {
		name := tag.Name
		if j07SemverTag.MatchString(name) {
			if j07PrereleaseTag.MatchString(name) {
				continue
			}
			names = append(names, name)

			continue
		}
		if j07DateTag.MatchString(name) || j07ReleaseTag.MatchString(name) {
			names = append(names, name)
		}
	}

	return j07SortSemanticVersions(names)
}

// sortSemanticVersions sorts descending, dates by their padded date and other
// versions by version_compare.
func j07SortSemanticVersions(values []string) []string {
	sorted := append([]string{}, values...)
	sort.SliceStable(sorted, func(left, right int) bool {
		a, b := sorted[left], sorted[right]

		dateA := j07DateParts.FindStringSubmatch(a)
		dateB := j07DateParts.FindStringSubmatch(b)
		if dateA != nil && dateB != nil {
			return j07PaddedDate(dateA) > j07PaddedDate(dateB)
		}

		releaseA := j07ReleaseParts.FindStringSubmatch(a)
		releaseB := j07ReleaseParts.FindStringSubmatch(b)
		if releaseA != nil && releaseB != nil {
			return strings.Join(releaseA[1:], "") > strings.Join(releaseB[1:], "")
		}

		return versions.Higher(strings.TrimPrefix(a, "v"), strings.TrimPrefix(b, "v"))
	})

	return sorted
}

// j07PaddedDate is YYYYMMDD for a parsed date tag.
func j07PaddedDate(parts []string) string {
	day, _ := strconv.Atoi(parts[3])

	return parts[1] + parts[2] + fmt.Sprintf("%02d", day)
}

// preferShorterVersion picks major.minor or major when the registry also
// publishes it, so a tag does not carry a patch nobody pins.
func j07PreferShorterVersion(values []string) string {
	if len(values) == 0 {
		return ""
	}

	highest := j07SortSemanticVersions(values)[0]
	parts := strings.Split(highest, ".")

	if len(parts) == 3 {
		majorMinor := parts[0] + "." + parts[1]
		for _, value := range values {
			if value == majorMinor {
				return majorMinor
			}
		}
	}
	if len(parts) >= 2 {
		major := parts[0]
		for _, value := range values {
			if value == major {
				return major
			}
		}
	}

	return highest
}

// updateYAMLFile rewrites the image lines of the template and keeps the rest
// of the file byte for byte.
func j07UpdateYAMLFile(path, content string, images map[string]string) error {
	lines := strings.Split(content, "\n")
	updated := make([]string, 0, len(lines))
	inServices := false
	currentService := ""

	for _, line := range lines {
		if j07ServicesHeader.MatchString(line) {
			inServices = true
			updated = append(updated, line)

			continue
		}

		if inServices {
			if matches := j07ServiceHeader.FindStringSubmatch(line); matches != nil {
				currentService = matches[1]
				updated = append(updated, line)

				continue
			}
		}

		if currentService != "" {
			if matches := j07ImageLine.FindStringSubmatch(line); matches != nil {
				image := matches[2]
				if replacement, ok := images[currentService]; ok {
					image = replacement
				}
				updated = append(updated, matches[1]+"image: "+image)

				continue
			}
		}

		if inServices && j07NonIndentedLine.MatchString(line) && !j07ServicesHeader.MatchString(line) {
			inServices = false
			currentService = ""
		}

		updated = append(updated, line)
	}

	if err := os.WriteFile(path, []byte(strings.Join(updated, "\n")), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return nil
}

// checkForMajorVersionUpdate records a higher major version for the summary.
func (c *UpdateServiceVersions) checkForMajorVersionUpdate(tags []j07Tag, currentTag, repository string) {
	matches := j07MajorTagPrefix.FindStringSubmatch(currentTag)
	if matches == nil {
		return
	}

	currentMajor, _ := strconv.Atoi(matches[1])
	highestMajor := currentMajor
	for _, version := range j07FilterSemanticVersionTags(tags) {
		parts := j07MajorTagPrefix.FindStringSubmatch(version)
		if parts == nil {
			continue
		}
		major, _ := strconv.Atoi(parts[1])
		if major > highestMajor {
			highestMajor = major
		}
	}

	if highestMajor <= currentMajor {
		return
	}

	c.majorVersionUpdates = append(c.majorVersionUpdates, j07MajorUpdate{
		Repository:     repository,
		Current:        currentTag,
		CurrentMajor:   currentMajor,
		AvailableMajor: highestMajor,
		RegistryURL:    j07RegistryURL(repository + ":" + currentTag),
	})
}

// displayStats prints the run summary and the major version notices.
func (c *UpdateServiceVersions) displayStats(con *console.Console) {
	con.Info("Summary:")
	con.Table([]string{"Metric", "Count"}, [][]string{
		{"Total Templates", strconv.Itoa(c.stats.total)},
		{"Updated", strconv.Itoa(c.stats.updated)},
		{"Skipped (up to date)", strconv.Itoa(c.stats.skipped)},
		{"Failed", strconv.Itoa(c.stats.failed)},
	})

	if len(c.majorVersionUpdates) == 0 {
		return
	}

	con.NewLine()
	con.Warn("⚠ Services with available MAJOR version updates:")
	con.NewLine()

	rows := make([][]string, 0, len(c.majorVersionUpdates))
	for _, update := range c.majorVersionUpdates {
		rows = append(rows, []string{
			update.Repository,
			fmt.Sprintf("v%d.x", update.CurrentMajor),
			fmt.Sprintf("v%d.x", update.AvailableMajor),
			update.RegistryURL,
		})
	}

	con.Table([]string{"Repository", "Current", "Available", "Registry URL"}, rows)
	con.NewLine()
	con.Line("💡 Major version updates may include breaking changes. Review before upgrading.")
}
