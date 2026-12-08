package models_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.laravel.com/crypt"

	"app/models"
)

func TestM06EnvironmentVariableKeyValidation(t *testing.T) {
	valid := []string{"KEY", "_private", "a.b.c", "SERVICE_FQDN_WEB_3000", "NIXPACKS_NODE_VERSION"}
	for _, key := range valid {
		if !models.IsValidEnvironmentVariableKey(key) {
			t.Errorf("%q is not a valid key", key)
		}
	}
	invalid := []string{"", "1KEY", "KEY-WITH-DASH", "KEY WITH SPACE", "KEY\n"}
	for _, key := range invalid {
		if models.IsValidEnvironmentVariableKey(key) {
			t.Errorf("%q is a valid key", key)
		}
	}

	if got := models.NormalizeEnvironmentVariableKey("  KEY  "); got != "KEY" {
		t.Fatalf("the normalized key is %q", got)
	}
}

func TestM06EnvironmentVariableCreatingRefusesBadInput(t *testing.T) {
	broken := models.EnvironmentVariable{Key: "KEY", Value: &crypt.Encrypted[string]{Value: "a\x00b"}}
	if err := broken.Creating(context.Background()); !errors.Is(err, models.ErrEnvironmentVariableValueHasNUL) {
		t.Fatalf("a NUL value returned %v", err)
	}

	invalid := models.EnvironmentVariable{Key: "1KEY"}
	if err := invalid.Creating(context.Background()); !errors.Is(err, models.ErrInvalidEnvironmentVariableKey) {
		t.Fatalf("an invalid key returned %v", err)
	}
}

func TestM06EnvironmentVariableCreatingAppliesSetters(t *testing.T) {
	variable := models.EnvironmentVariable{
		Key:   "  APP_NAME  ",
		Value: &crypt.Encrypted[string]{Value: "  value  \r\n"},
	}
	if err := variable.Creating(context.Background()); err != nil {
		t.Fatalf("create the variable: %v", err)
	}
	if variable.Key != "APP_NAME" || variable.PlainValue() != "  value  " {
		t.Fatalf("the setters gave key %q and value %q", variable.Key, variable.PlainValue())
	}
	if variable.UUID == "" || variable.Version == "" {
		t.Fatalf("the row has uuid %q and version %q", variable.UUID, variable.Version)
	}

	multiline := models.EnvironmentVariable{
		Key:   "FILE",
		Value: &crypt.Encrypted[string]{Value: "line one\nline two\r\n"},
	}
	if err := multiline.Creating(context.Background()); err != nil {
		t.Fatalf("create the multiline variable: %v", err)
	}
	if multiline.PlainValue() != "line one\nline two\r\n" {
		t.Fatalf("a multiline value lost its edge line breaks: %q", multiline.PlainValue())
	}
}

func TestM06SharedVariableReferences(t *testing.T) {
	cases := map[string]bool{
		"{{team.DATABASE_PASSWORD}}": true,
		"{{ project.KEY }}":          true,
		"{{environment.KEY}}":        true,
		"{{server.KEY}}":             true,
		"{{unknown.KEY}}":            false,
		"prefix {{team.KEY}}":        false,
		"{{team.KEY}}\n":             true,
		"plain":                      false,
		"":                           false,
	}

	for value, want := range cases {
		if got := models.IsSharedVariableReference(&value); got != want {
			t.Errorf("IsSharedVariableReference(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestM06MagicVariableCommands(t *testing.T) {
	cases := map[string]bool{
		"SERVICE_PASSWORD_DB":       true,
		"SERVICE_BASE64_64_DB":      true,
		"SERVICE_USER_API":          true,
		"SERVICE_FQDN_WEB_3000":     false,
		"SERVICE_URL_WEB":           false,
		"PLAIN_KEY":                 false,
		"SERVICE_UNKNOWNCOMMAND_DB": false,
	}

	for key, want := range cases {
		variable := models.EnvironmentVariable{Key: key}
		if got := variable.IsGeneratedMagicVariable(); got != want {
			t.Errorf("IsGeneratedMagicVariable(%q) = %v, want %v", key, got, want)
		}
		if variable.IsCoolify() != strings.HasPrefix(key, "SERVICE_") {
			t.Errorf("IsCoolify(%q) is %v", key, variable.IsCoolify())
		}
	}
}

func TestM06LocalFileVolumePathAndHash(t *testing.T) {
	volume := models.LocalFileVolume{FsPath: "config/app.conf", IsPreviewSuffixEnabled: true}
	if err := volume.Creating(context.Background()); err != nil {
		t.Fatalf("create the file volume: %v", err)
	}
	if volume.FsPathHash != m06PathHash("config/app.conf") {
		t.Fatalf("the path hash is %q", volume.FsPathHash)
	}
	if volume.UUID == "" {
		t.Fatal("the file volume has no public id")
	}

	workdir := "/data/coolify/applications/app-uuid"
	if got := volume.ResolvedFsPath(workdir); got != workdir+"/config/app.conf" {
		t.Fatalf("the relative path resolved to %q", got)
	}
	if got := volume.ForPullRequest(12).ResolvedFsPath(workdir); got != workdir+"/config/app.conf-pr-12" {
		t.Fatalf("the preview path resolved to %q", got)
	}
	volume.IsPreviewSuffixEnabled = false
	if got := volume.ForPullRequest(12).ResolvedFsPath(workdir); got != workdir+"/config/app.conf" {
		t.Fatalf("the path without a preview suffix resolved to %q", got)
	}

	absolute := models.LocalFileVolume{FsPath: "/etc/ssl", IsDirectory: true}
	if got := absolute.ResolvedFsPath(workdir); got != "/etc/ssl" {
		t.Fatalf("the absolute path resolved to %q", got)
	}
	if absolute.HasContentToWrite() {
		t.Fatal("a directory has content to write")
	}

	dotRelative := models.LocalFileVolume{FsPath: "./data/../file"}
	if got := dotRelative.ResolvedFsPath(workdir); got != workdir+"/data/../file" {
		t.Fatalf("a ./ path resolved to %q", got)
	}
}

func TestM06LocalFileVolumeContentLimit(t *testing.T) {
	within := strings.Repeat("a", models.LocalFileVolumeMaxContentSize)
	if got := models.LocalFileVolumeContentFromBoundedRead(&within); got != within {
		t.Fatalf("a value within the limit became %q", got)
	}

	over := strings.Repeat("a", models.LocalFileVolumeMaxContentSize+1)
	if got := models.LocalFileVolumeContentFromBoundedRead(&over); got != models.LocalFileVolumeTooLargePlaceholder {
		t.Fatalf("a value over the limit became %q", got)
	}
	if got := models.LocalFileVolumeContentFromBoundedRead(nil); got != "" {
		t.Fatalf("a missing value became %q", got)
	}
}

func TestM06LocalPersistentVolumeSetters(t *testing.T) {
	host := "  mnt/data  "
	volume := models.LocalPersistentVolume{Name: "  data  ", MountPath: " var/lib/data ", HostPath: &host}
	if err := volume.Creating(context.Background()); err != nil {
		t.Fatalf("create the persistent volume: %v", err)
	}
	if volume.Name != "  data  " || volume.MountPath != "/var/lib/data" || volume.HostPath == nil || *volume.HostPath != "/mnt/data" {
		t.Fatalf("the setters gave %+v", volume)
	}
	if volume.UUID == "" {
		t.Fatal("the persistent volume has no public id")
	}

	empty := ""
	volume.SetHostPath(&empty)
	if volume.HostPath == nil || *volume.HostPath != "" {
		t.Fatalf("an empty host path became %v", volume.HostPath)
	}
	volume.SetMountPath("")
	if volume.MountPath != "/" {
		t.Fatalf("an empty mount path became %q", volume.MountPath)
	}
	volume.SetMountPath("/already")
	if volume.MountPath != "/already" {
		t.Fatalf("a path with a slash became %q", volume.MountPath)
	}
}

func TestM06SecretManagerSourceSummary(t *testing.T) {
	cases := []struct {
		provider string
		settings map[string]any
		want     string
	}{
		{models.IntegrationProviderDoppler, map[string]any{"project": "shop", "config": "dev"}, "shop/dev"},
		{models.IntegrationProviderDoppler, map[string]any{}, "token scope"},
		{models.IntegrationProviderInfisical, map[string]any{"project_id": "p", "environment": "prod"}, "p/prod/"},
		{models.IntegrationProviderInfisical, map[string]any{"project_id": "p", "environment": "prod", "secret_path": "/app"}, "p/prod/app"},
		{models.IntegrationProviderVault, map[string]any{"path": "apps/shop"}, "secret/apps/shop"},
		{models.IntegrationProviderVault, map[string]any{"mount": "kv", "path": "apps"}, "kv/apps"},
		{"unknown", map[string]any{}, ""},
	}

	for _, test := range cases {
		if got := models.SecretManagerSourceSummary(test.provider, test.settings); got != test.want {
			t.Errorf("SecretManagerSourceSummary(%q, %v) = %q, want %q", test.provider, test.settings, got, test.want)
		}
	}
}
