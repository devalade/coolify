package models_test

import (
	"context"
	"reflect"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"

	"app/models"
)

func TestM05ApplicationCreating(t *testing.T) {
	application := models.Application{
		Name:                     "Fresh",
		BuildPack:                models.BuildPackNixpacks,
		GitRepository:            "  acme/fresh  ",
		GitBranch:                " main ",
		GitCommitSha:             " HEAD ",
		FQDN:                     m05StringPointer("https://Fresh.Example.com:443,https://www.fresh.example.com"),
		Status:                   "running (healthy)",
		InstallCommand:           m05StringPointer("  npm ci  "),
		BuildCommand:             m05StringPointer("   "),
		StartCommand:             m05StringPointer(" node server.js "),
		BaseDirectory:            "app",
		PublishDirectory:         m05StringPointer("dist/"),
		CustomNginxConfiguration: m05StringPointer("server {}"),
		CustomNetworkAliases:     m05StringPointer("web, api, web"),
		WatchPaths:               m05StringPointer("/apps/\n! /apps/docs/"),
	}

	if err := application.Creating(context.Background()); err != nil {
		t.Fatalf("create the application: %v", err)
	}

	if application.UUID == "" {
		t.Fatal("the creating hook did not give the application a UUID")
	}
	for name, secret := range map[string]*string{
		"github":    m05PlainSecret(application.ManualWebhookSecretGithub),
		"gitlab":    m05PlainSecret(application.ManualWebhookSecretGitlab),
		"bitbucket": m05PlainSecret(application.ManualWebhookSecretBitbucket),
		"gitea":     m05PlainSecret(application.ManualWebhookSecretGitea),
	} {
		if secret == nil || len(*secret) != 40 {
			t.Fatalf("the %s webhook secret is %v", name, secret)
		}
	}
	if application.ComposeParsingVersion != models.ApplicationParserVersion {
		t.Fatalf("the parser version is %q", application.ComposeParsingVersion)
	}
	if application.GitRepository != "acme/fresh" || application.GitBranch != "main" || application.GitCommitSha != "HEAD" {
		t.Fatalf("the Git fields are %q %q %q", application.GitRepository, application.GitBranch, application.GitCommitSha)
	}
	if application.InstallCommand == nil || *application.InstallCommand != "npm ci" {
		t.Fatalf("the install command is %v", application.InstallCommand)
	}
	if application.BuildCommand != nil {
		t.Fatalf("a blank build command is %v", application.BuildCommand)
	}
	if application.StartCommand == nil || *application.StartCommand != "node server.js" {
		t.Fatalf("the start command is %v", application.StartCommand)
	}
	if application.BaseDirectory != "/app" {
		t.Fatalf("the base directory is %q", application.BaseDirectory)
	}
	if application.PublishDirectory == nil || *application.PublishDirectory != "/dist/" {
		t.Fatalf("the publish directory is %v", application.PublishDirectory)
	}
	if application.FQDN == nil || *application.FQDN != "https://Fresh.Example.com,https://www.fresh.example.com" {
		t.Fatalf("the domains are %v", application.FQDN)
	}
	if application.DomainPortOverrides == nil || application.DomainPortOverrides.V["https://Fresh.Example.com"] != 443 {
		t.Fatalf("the port overrides are %+v", application.DomainPortOverrides)
	}
	if application.Status != "running:healthy" || application.LastOnlineAt.IsZero() {
		t.Fatalf("the status is %q at %v", application.Status, application.LastOnlineAt)
	}
	if application.NginxConfiguration() == nil || *application.NginxConfiguration() != "server {}" {
		t.Fatalf("the Nginx configuration is %v", application.NginxConfiguration())
	}
	if aliases := application.CustomNetworkAliasesList(); !reflect.DeepEqual(aliases, []string{"web", "api"}) {
		t.Fatalf("the aliases are %v", aliases)
	}
	if application.WatchPaths == nil || *application.WatchPaths != "apps/\n!apps/docs/" {
		t.Fatalf("the watch paths are %v", application.WatchPaths)
	}

	dockerfile := models.Application{BuildPack: models.BuildPackDockerfile}
	if err := dockerfile.Creating(context.Background()); err != nil {
		t.Fatalf("create the Dockerfile application: %v", err)
	}
	if dockerfile.DockerfileLocation == nil || *dockerfile.DockerfileLocation != "/Dockerfile" {
		t.Fatalf("the default Dockerfile location is %v", dockerfile.DockerfileLocation)
	}
	if dockerfile.DockerComposeLocation == nil || *dockerfile.DockerComposeLocation != "/docker-compose.yaml" {
		t.Fatalf("the default Compose location is %v", dockerfile.DockerComposeLocation)
	}
}

func TestM05ApplicationUpdating(t *testing.T) {
	application := models.Application{
		BuildPack:             models.BuildPackDockerCompose,
		FQDN:                  m05StringPointer("https://shop.example.com,https://old.example.com"),
		DomainPortOverrides:   m05JSONPtr(map[string]int{"https://old.example.com": 8443}),
		NoindexDomains:        m05JSONPtr([]string{"https://shop.example.com", "https://removed.example.com"}),
		ComposeParsingVersion: "5",
	}

	values := db.Values{
		"name":                       "Renamed",
		"fqdn":                       "https://Shop.Example.com:9443",
		"status":                     "exited (unhealthy)",
		"install_command":            "  echo hi  ",
		"base_directory":             "app",
		"publish_directory":          "dist/",
		"custom_nginx_configuration": "server { listen 8080; }",
		"custom_network_aliases":     "lead dev, api, lead dev",
		"watch_paths":                "/src/\n !/docs/",
		"dockerfile_location":        "/app/Dockerfile/",
		"build_pack":                 models.BuildPackNixpacks,
		"docker_compose_raw":         "services: {}",
		"docker_compose_domains":     "{}",
	}
	if err := application.Updating(context.Background(), values); err != nil {
		t.Fatalf("update the application: %v", err)
	}

	if values["install_command"] != "echo hi" {
		t.Fatalf("the install command is %v", values["install_command"])
	}
	if values["base_directory"] != "/app" {
		t.Fatalf("the base directory is %v", values["base_directory"])
	}
	if publish, _ := values["publish_directory"].(*string); publish == nil || *publish != "/dist/" {
		t.Fatalf("the publish directory is %v", values["publish_directory"])
	}
	if values["custom_nginx_configuration"] == "server { listen 8080; }" {
		t.Fatal("the Nginx configuration was not encoded")
	}
	decoded := models.Application{CustomNginxConfiguration: m05StringPtrFromValue(t, values["custom_nginx_configuration"])}
	if decoded.NginxConfiguration() == nil || *decoded.NginxConfiguration() != "server { listen 8080; }" {
		t.Fatalf("the Nginx configuration decodes to %v", decoded.NginxConfiguration())
	}
	if aliases, _ := values["custom_network_aliases"].(*string); aliases == nil || *aliases != `["lead-dev","api"]` {
		t.Fatalf("the aliases are %v", values["custom_network_aliases"])
	}
	if paths, _ := values["watch_paths"].(*string); paths == nil || *paths != "src/\n!docs/" {
		t.Fatalf("the watch paths are %v", values["watch_paths"])
	}
	if location, _ := values["dockerfile_location"].(*string); location == nil || *location != "/app/Dockerfile" {
		t.Fatalf("the Dockerfile location is %v", values["dockerfile_location"])
	}
	if values["status"] != "exited:unhealthy" {
		t.Fatalf("the status is %v", values["status"])
	}
	if values["domain_port_overrides"] == nil {
		t.Fatal("the port overrides were not written")
	}
	if fqdn, _ := values["fqdn"].(*string); fqdn == nil || *fqdn != "https://Shop.Example.com" {
		t.Fatalf("the domains are %v", values["fqdn"])
	}
	if noindex, _ := values["noindex_domains"].(*db.JSON[[]string]); noindex == nil || !reflect.DeepEqual(noindex.V, []string{"https://shop.example.com"}) {
		t.Fatalf("the noindex domains are %v", values["noindex_domains"])
	}
	if values["docker_compose_raw"] != nil || values["docker_compose_domains"] != nil {
		t.Fatalf("the Compose data of the old build pack is %v %v", values["docker_compose_raw"], values["docker_compose_domains"])
	}
	if _, ok := values["last_online_at"]; !ok {
		t.Fatal("a status change did not refresh last_online_at")
	}

	if aliases := models.NormalizeCustomNetworkAliases(m05StringPointer(`["a b","a b","c"]`)); aliases == nil || *aliases != `["a-b","c"]` {
		t.Fatalf("the JSON aliases normalize to %v", aliases)
	}
	if models.NormalizeCustomNetworkAliases(m05StringPointer(" , ")) != nil {
		t.Fatal("blank aliases normalize to a value")
	}
}

func TestM05WatchPaths(t *testing.T) {
	for _, testCase := range []struct {
		pattern, path string
		want          bool
	}{
		{"src/*", "src/main.go", true},
		{"src/*", "src/cmd/main.go", false},
		{"src/**", "src/cmd/main.go", true},
		{"**/*.go", "cmd/main.go", true},
		{"file?.txt", "file1.txt", true},
		{"file?.txt", "file10.txt", false},
		{"[ab].txt", "b.txt", true},
		{"[!a].txt", "a.txt", false},
		{"README.md", "README.md", true},
		{"README.md", "docs/README.md", false},
	} {
		if got := models.GlobMatch(testCase.pattern, testCase.path); got != testCase.want {
			t.Errorf("GlobMatch(%q, %q) = %v, want %v", testCase.pattern, testCase.path, got, testCase.want)
		}
	}

	files := []string{"README.md", "CHANGELOG.md", "src/main.go", "docs/guide.md"}
	if got := models.MatchWatchPaths(files, []string{"*.md", "!CHANGELOG.md"}); !reflect.DeepEqual(got, []string{"README.md"}) {
		t.Fatalf("the included files are %v", got)
	}
	if got := models.MatchWatchPaths(files, []string{"!*.md"}); !reflect.DeepEqual(got, []string{"src/main.go", "docs/guide.md"}) {
		t.Fatalf("the exclusion-only files are %v", got)
	}
	if got := models.MatchWatchPaths(files, nil); got != nil {
		t.Fatalf("an empty pattern list keeps %v", got)
	}

	application := models.Application{WatchPaths: m05StringPointer("src/**\n!src/docs/**")}
	if !application.IsWatchPathsTriggered([]string{"src/main.go"}) {
		t.Fatal("a matching file does not trigger the deployment")
	}
	if application.IsWatchPathsTriggered([]string{"src/docs/guide.md", "README.md"}) {
		t.Fatal("an excluded file triggers the deployment")
	}

	if paths := models.NormalizeWatchPaths(" /a/ \n!\n b "); paths == nil || *paths != "a/\n!\nb" {
		t.Fatalf("the normalized watch paths are %v", paths)
	}
}

func TestM05Statuses(t *testing.T) {
	for _, testCase := range []struct {
		status string
		want   string
	}{
		{"running (healthy)", "running:healthy"},
		{"exited", "exited:unhealthy"},
		{"degraded:unhealthy", "degraded:unhealthy"},
		{"running", "running:unhealthy"},
	} {
		application := models.Application{Status: testCase.status}
		if got := application.NormalizedStatus(); got != testCase.want {
			t.Errorf("NormalizedStatus(%q) = %q, want %q", testCase.status, got, testCase.want)
		}
	}

	application := models.Application{Status: "running:healthy"}
	if got := application.NormalizedStatusWith([]string{"running:healthy", "exited:unhealthy"}); got != "degraded:unhealthy" {
		t.Fatalf("the degraded status is %q", got)
	}
	if got := application.NormalizedStatusWith([]string{"running:healthy"}); got != "running:healthy" {
		t.Fatalf("the agreeing status is %q", got)
	}

	running := models.Application{Status: "running:healthy"}
	if !running.IsRunning() || running.IsExited() {
		t.Fatal("the running flags are wrong")
	}
}

func TestM05SettingsHelpers(t *testing.T) {
	stop := int32(45)
	drain := int32(400)
	settings := models.ApplicationSetting{
		StopGracePeriod:              &stop,
		RollingUpdateDrainSeconds:    drain,
		IsPreviewDeploymentsEnabled:  true,
		IsPrDeploymentsPublicEnabled: true,
		GpuDriver:                    "nvidia",
		GpuDeviceIds:                 m05StringPointer("0, 1"),
	}
	if settings.StopGracePeriodSeconds() != 45 {
		t.Fatalf("the stop grace is %d", settings.StopGracePeriodSeconds())
	}
	if settings.RollingUpdateDrain() != models.MaxRollingUpdateDrainSeconds {
		t.Fatalf("the drain is %d", settings.RollingUpdateDrain())
	}
	if !settings.HasPublicPrDeployments() {
		t.Fatal("public PR deployments are off")
	}

	invalid := int32(0)
	settings.StopGracePeriod = &invalid
	if settings.StopGracePeriodSeconds() != models.DefaultStopGracePeriodSeconds {
		t.Fatalf("an out-of-range stop grace is %d", settings.StopGracePeriodSeconds())
	}
	settings.StopGracePeriod = nil
	if settings.DeploymentStopGracePeriodSeconds(true) != models.MinStopGracePeriodSeconds {
		t.Fatal("the development stop grace is not the minimum")
	}
	if settings.DeploymentStopGracePeriodSeconds(false) != models.DefaultStopGracePeriodSeconds {
		t.Fatal("the default stop grace is wrong")
	}
	settings.IsPreviewDeploymentsEnabled = false
	if settings.HasPublicPrDeployments() {
		t.Fatal("public PR deployments are on while previews are off")
	}

	all := "all"
	settings.GpuCount = &all
	settings.GpuOptions = m05StringPointer("driver=opengl")
	device := settings.GpuDeviceReservation()
	if device.Count != "all" || device.Driver != "nvidia" || device.Options["driver"] != "opengl" || device.DeviceIDs != nil {
		t.Fatalf("the GPU reservation is %+v", device)
	}

	settings.GpuCount = nil
	device = settings.GpuDeviceReservation()
	if !reflect.DeepEqual(device.DeviceIDs, []string{"0", "1"}) || device.Count != nil {
		t.Fatalf("the device reservation is %+v", device)
	}

	options, ok := models.ParseGpuOptions(m05StringPointer("driver: opengl\ncount: 2\nenabled: true"))
	if !ok || options["driver"] != "opengl" || options["count"] != "2" || options["enabled"] != "true" {
		t.Fatalf("the YAML options are %+v, %v", options, ok)
	}
	if _, ok := models.ParseGpuOptions(m05StringPointer("a=1\ninvalid")); ok {
		t.Fatal("a non-mapping option list parsed")
	}
	if options, ok := models.ParseGpuOptions(nil); !ok || len(options) != 0 {
		t.Fatalf("the empty options are %+v, %v", options, ok)
	}
}

func TestM05PreviewAndQueueHelpers(t *testing.T) {
	preview := models.ApplicationPreview{
		Status:              "exited:unhealthy",
		RestartLimitReached: true,
		MaxRestartCount:     3,
	}
	if !preview.StoppedAfterRestartLimit() {
		t.Fatal("a preview at its restart limit did not stop")
	}
	if preview.RestartLimitMaximum() != 3 {
		t.Fatalf("the preview restart limit is %d", preview.RestartLimitMaximum())
	}
	preview.Application = &models.Application{MaxRestartCount: 4}
	if preview.RestartLimitMaximum() != 4 {
		t.Fatalf("the application restart limit is %d", preview.RestartLimitMaximum())
	}
	if models.DeploymentQueued.IsFinal() || !models.DeploymentFinished.IsFinal() ||
		!models.DeploymentFailed.IsFinal() || !models.DeploymentCancelledByUser.IsFinal() ||
		!models.DeploymentSkipped.IsFinal() {
		t.Fatal("the final statuses are wrong")
	}

	deployment := models.ApplicationDeploymentQueue{
		Logs:           m05StringPointer(`[{"name":"build","output":"line one"},{"name":"deploy","output":"done"}]`),
		ScanGateResult: m05JSONPtr(map[string]any{"blocked": true, "error": "critical CVE"}),
		CommitMessage:  m05StringPointer(""),
	}
	if output := deployment.GetOutput("build"); output == nil || *output != "line one" {
		t.Fatalf("the build output is %v", output)
	}
	if output := deployment.GetOutput("missing"); output != nil {
		t.Fatalf("a missing output is %v", output)
	}
	if !deployment.IsImageScanBlocked() || deployment.IsImageScanSkipped() {
		t.Fatalf("the blocked flags are blocked=%v skipped=%v", deployment.IsImageScanBlocked(), deployment.IsImageScanSkipped())
	}
	if deployment.CommitMessageValue() != nil {
		t.Fatal("an empty commit message returns a value")
	}
	deployment.ScanGateResult = m05JSONPtr(map[string]any{"error": "scanner down"})
	if deployment.IsImageScanBlocked() || !deployment.IsImageScanSkipped() {
		t.Fatalf("the skipped flags are blocked=%v skipped=%v", deployment.IsImageScanBlocked(), deployment.IsImageScanSkipped())
	}
	deployment.ScanGateResult = nil
	if deployment.IsImageScanBlocked() || deployment.IsImageScanSkipped() {
		t.Fatal("a deployment without a scan gate is blocked or skipped")
	}
}

func m05PlainSecret(secret *crypt.Encrypted[string]) *string {
	if secret == nil {
		return nil
	}

	return &secret.Value
}

func m05JSONPtr[T any](value T) *db.JSON[T] {
	column := db.NewJSON(value)

	return &column
}

func m05StringPtrFromValue(t *testing.T, value any) *string {
	t.Helper()

	text, ok := value.(string)
	if !ok {
		t.Fatalf("the value %v is not a string", value)
	}

	return &text
}
