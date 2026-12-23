package jobs

// U-14c: a deployment of a Caddy application writes the labels that
// U14bRegenerateReadonlyLabels stores, with the traffic analytics, HTTP basic
// auth and noindex parameters of PHP's generateLabelsApplication().

import (
	"context"
	"encoding/base64"
	"regexp"
	"sort"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/deploy"
	"app/models"
)

const (
	u14cCaddyProxy = `{"type":"CADDY","status":"running","last_saved_proxy_configuration":"services:\n  caddy:\n    image: lucaslorentz/caddy-docker-proxy:%s\n"}`
)

var u14cPasswordHash = regexp.MustCompile(`\$(2y\$\d+\$[./A-Za-z0-9]{53}|argon2id\$[^"\s]+)`)

// u14cSeedCaddyApplication turns the application of the E-01d fixture into a
// Caddy site with analytics, basic auth, noindex and a port override.
func u14cSeedCaddyApplication(t *testing.T, ctx context.Context, image string, algorithm string) {
	t.Helper()

	e01dSeedApplication(t, ctx)
	if _, err := db.Exec(ctx, `update servers set proxy = ?::json where id = 1`, strings.Replace(u14cCaddyProxy, "%s", image, 1)); err != nil {
		t.Fatalf("set the Caddy proxy: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": true, "is_usable": true, "is_traffic_analytics_enabled": true,
	}); err != nil {
		t.Fatalf("insert the server settings: %v", err)
	}
	password, err := crypt.EncryptString(ctx, "s3cret")
	if err != nil {
		t.Fatalf("encrypt the password: %v", err)
	}
	if _, err := db.Table("applications").WhereEq("id", 1).Update(ctx, db.Values{
		"fqdn":                                 "https://app.example.com,https://www.example.org/docs",
		"ports_exposes":                        "3000",
		"redirect":                             "www",
		"is_http_basic_auth_enabled":           true,
		"http_basic_auth_username":             "admin",
		"http_basic_auth_password":             password,
		"http_basic_auth_hash_algorithm":       algorithm,
		"http_basic_auth_bcrypt_cost":          6,
		"http_basic_auth_argon2id_memory_cost": 8,
		"http_basic_auth_argon2id_time_cost":   1,
		"noindex_domains":                      `["https://app.example.com"]`,
		"domain_port_overrides":                `{"https://www.example.org/docs":8080}`,
	}); err != nil {
		t.Fatalf("update the application: %v", err)
	}
	if _, err := db.Table("application_settings").WhereEq("application_id", 1).Update(ctx, db.Values{
		"is_container_label_readonly_enabled": true,
		"is_container_label_escape_enabled":   false,
		"is_force_https_enabled":              true,
		"is_permanent_redirect_enabled":       true,
	}); err != nil {
		t.Fatalf("update the application settings: %v", err)
	}
}

type u14cLabels struct {
	deployment []string
	regenerate []string
}

// u14cCollect returns the proxy labels of a deployment of application 1 and
// the labels that the regeneration stored for it.
func u14cCollect(t *testing.T, ctx context.Context) u14cLabels {
	t.Helper()

	row := e01dSeedDeployment(t, ctx, "u14c-deployment", models.DeploymentInProgress)
	previous := E01BTransportFactory
	E01BTransportFactory = func(*models.Server) (deploy.Transport, error) { return nil, nil }
	t.Cleanup(func() { E01BTransportFactory = previous })

	view, err := e01bBuildView(ctx, &row)
	if err != nil {
		t.Fatalf("build the deployment: %v", err)
	}
	result := u14cLabels{}
	for _, label := range view.Engine.ApplicationLabels() {
		if !strings.HasPrefix(label, "coolify.") {
			result.deployment = append(result.deployment, label)
		}
	}

	server, err := model.Query[models.Server]().With("settings").Find(ctx, 1)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	if err := U14bRegenerateReadonlyLabels(ctx, &server); err != nil {
		t.Fatalf("regenerate the labels: %v", err)
	}
	application, err := model.Query[models.Application]().Find(ctx, 1)
	if err != nil || application.CustomLabels == nil {
		t.Fatalf("the regeneration stored no labels: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(*application.CustomLabels)
	if err != nil {
		t.Fatalf("decode the stored labels: %v", err)
	}
	result.regenerate = strings.Split(string(decoded), "\n")

	return result
}

func u14cNormalized(labels []string) []string {
	result := make([]string, len(labels))
	for index, label := range labels {
		result[index] = u14cPasswordHash.ReplaceAllString(label, "<HASH>")
	}
	sort.Strings(result)

	return result
}

func u14cJoined(labels []string) string {
	return strings.Join(labels, "\n")
}

func TestU14CCaddyDeploymentWritesTheLabelsOfTheRegeneration(t *testing.T) {
	ctx, _, _ := e01dDatabase(t)
	u14cSeedCaddyApplication(t, ctx, "2.11", "argon2id")

	labels := u14cCollect(t, ctx)

	deployed, stored := u14cNormalized(labels.deployment), u14cNormalized(labels.regenerate)
	if u14cJoined(deployed) != u14cJoined(stored) {
		t.Fatalf("the deployment and the regeneration differ\ndeployment: %q\nregenerate: %q", deployed, stored)
	}
	all := u14cJoined(deployed)
	for _, want := range []string{
		"caddy_0.log_append=coolify_app_id goldenapp0000000000001",
		"caddy_0.basic_auth=argon2id",
		`caddy_0.basic_auth.admin="<HASH>"`,
		`caddy_0.header.1_X-Robots-Tag="noindex, nofollow"`,
		"caddy_1.header=-Server",
		"caddy_1.handle_path.1_reverse_proxy={{upstreams 8080}}",
		"caddy_0.redir=https://www.app.example.com{uri} permanent",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("the labels have no %q:\n%s", want, all)
		}
	}
	if !strings.Contains(u14cJoined(labels.deployment), `basic_auth.admin="$argon2id$v=19$m=8,t=1,p=1$`) {
		t.Errorf("the deployment does not hash the password with the Argon2id options of the application:\n%s", u14cJoined(labels.deployment))
	}
}

func TestU14CCaddyBeforeLogAppendKeepsTheOldDirectives(t *testing.T) {
	ctx, _, _ := e01dDatabase(t)
	u14cSeedCaddyApplication(t, ctx, "2.8", "argon2id")

	labels := u14cCollect(t, ctx)

	if u14cJoined(u14cNormalized(labels.deployment)) != u14cJoined(u14cNormalized(labels.regenerate)) {
		t.Fatal("the deployment and the regeneration differ")
	}
	all := u14cJoined(labels.deployment)
	if strings.Contains(all, "log_append") || strings.Contains(all, "caddy_0.basic_auth") || strings.Contains(all, "argon2id") {
		t.Errorf("Caddy 2.8 got directives that it rejects:\n%s", all)
	}
	if !strings.Contains(all, `caddy_0.basicauth.admin="$2y$06$`) {
		t.Errorf("no bcrypt basicauth label for the old Caddy:\n%s", all)
	}
}
