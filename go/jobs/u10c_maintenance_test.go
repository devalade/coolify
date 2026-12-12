package jobs

// U-10c: each place that PHP calls syncMaintenancePage() from (the delete
// job, the service start, the deployment) writes the maintenance pages with
// the exact files and commands of Server::setupMaintenancePages().

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/serveractions"
	"app/models"
)

// u10cRemote records the batches and the staged files of the servers.
type u10cRemote struct {
	mu      sync.Mutex
	batches [][]string
	uploads map[string]string
	err     error
}

func (r *u10cRemote) Execute(_ context.Context, commands []string, _ serveractions.ExecOptions) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.batches = append(r.batches, append([]string{}, commands...))

	return "", r.err
}

func (r *u10cRemote) Upload(_ context.Context, remotePath, contents string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.uploads == nil {
		r.uploads = map[string]string{}
	}
	r.uploads[remotePath] = contents

	return nil
}

func (r *u10cRemote) commands() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	lines := []string{}
	for _, batch := range r.batches {
		lines = append(lines, batch...)
	}

	return lines
}

// uploaded returns what `mv -f <staged> <path>` moved into place.
func (r *u10cRemote) uploaded(path string) (string, bool) {
	for _, command := range r.commands() {
		if strings.HasPrefix(command, "mv -f /tmp/coolify-upload-") && strings.HasSuffix(command, " "+path) {
			r.mu.Lock()
			contents, ok := r.uploads[strings.Fields(command)[2]]
			r.mu.Unlock()

			return contents, ok
		}
	}

	return "", false
}

func (r *u10cRemote) has(command string) bool {
	for _, candidate := range r.commands() {
		if candidate == command {
			return true
		}
	}

	return false
}

func u10cUseRemote(t *testing.T) *u10cRemote {
	t.Helper()
	remote := &u10cRemote{}
	MaintenanceExecutorOverride = func(context.Context, *models.Server) (serveractions.Executor, error) { return remote, nil }
	t.Cleanup(func() { MaintenanceExecutorOverride = nil })

	return remote
}

const (
	u10cPages    = "/data/coolify/proxy/error-pages"
	u10cConfig   = "/data/coolify/proxy//dynamic/coolify-maintenance.yaml"
	u10cKeepNone = "find " + u10cPages + " -maxdepth 1 -name 'maintenance-*.html' -delete"
	u10cRemoveCt = "docker rm -f coolify-proxy-error-pages >/dev/null 2>&1 || true"
)

// u10cServer makes the seeded server a Traefik server with a redirect, so the
// error page container is used by maintenance pages only.
func u10cServer(t *testing.T, ctx context.Context, proxy string) {
	t.Helper()
	if _, err := db.Table("servers").WhereEq("id", 1).Update(ctx, db.Values{"proxy": proxy}); err != nil {
		t.Fatalf("set the proxy: %v", err)
	}
}

func u10cApplication(t *testing.T, ctx context.Context, id int64, uuid, fqdn string, maintenance bool) {
	t.Helper()
	e26Insert(t, ctx, "applications", db.Values{
		"id": id, "uuid": uuid, "name": uuid, "git_repository": "", "git_branch": "", "build_pack": "dockerfile",
		"environment_id": 1, "destination_id": 1, "destination_type": models.StandaloneDockerMorphName,
		"fqdn": fqdn, "is_maintenance_enabled": maintenance,
	})
	e26Insert(t, ctx, "application_settings", db.Values{"id": id, "application_id": id, "is_force_https_enabled": true})
}

func u10cFixture(t *testing.T) context.Context {
	t.Helper()
	ctx := e26Database(t)
	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	e17bSeedDestination(t, ctx, serverID, "coolify")
	e17bSeedEnvironment(t, ctx)
	u10cServer(t, ctx, `{"type":"TRAEFIK","redirect_url":"https://example.com"}`)

	return ctx
}

func TestDeletingAnApplicationInMaintenanceModeRemovesItsRoute(t *testing.T) {
	ctx := u10cFixture(t)
	u10cApplication(t, ctx, 1, "goldenapp0000000000001", "https://gone.example.com", true)
	u10cApplication(t, ctx, 2, "goldenapp0000000000002", "https://stay.example.com", true)
	remote := u10cUseRemote(t)

	job := DeleteResource{Kind: "application", ID: 1, Options: &DeleteResourceOptions{DeleteFromCoolifyOnly: true}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if !remote.has("find " + u10cPages + " -maxdepth 1 -name 'maintenance-*.html' ! -name 'maintenance-goldenapp0000000000002.html' -delete") {
		t.Fatalf("the page of the deleted application is not removed:\n%s", strings.Join(remote.commands(), "\n"))
	}
	if _, ok := remote.uploaded(u10cPages + "/maintenance-goldenapp0000000000001.html"); ok {
		t.Fatal("the page of the deleted application was written again")
	}
	if _, ok := remote.uploaded(u10cPages + "/maintenance-goldenapp0000000000002.html"); !ok {
		t.Fatal("the page of the other application in maintenance mode was not kept")
	}
	configuration, ok := remote.uploaded(u10cConfig)
	if !ok {
		t.Fatalf("the Traefik configuration was not written:\n%s", strings.Join(remote.commands(), "\n"))
	}
	if strings.Contains(configuration, "gone.example.com") || !strings.Contains(configuration, "Host(`stay.example.com`) && PathPrefix(`/`)") {
		t.Fatalf("the configuration still routes the deleted application:\n%s", configuration)
	}
	if remote.has(u10cRemoveCt) {
		t.Fatal("the error page container must stay while an application is in maintenance mode")
	}
}

func TestDeletingTheLastApplicationInMaintenanceModeRemovesTheContainer(t *testing.T) {
	ctx := u10cFixture(t)
	u10cApplication(t, ctx, 1, "goldenapp0000000000001", "https://gone.example.com", true)
	remote := u10cUseRemote(t)

	job := DeleteResource{Kind: "application", ID: 1, Options: &DeleteResourceOptions{DeleteFromCoolifyOnly: true}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("delete: %v", err)
	}

	for _, want := range []string{u10cKeepNone, "rm -f " + u10cConfig, u10cRemoveCt} {
		if !remote.has(want) {
			t.Fatalf("missing command %q:\n%s", want, strings.Join(remote.commands(), "\n"))
		}
	}
}

func TestDeletingAnApplicationOutsideMaintenanceModeTouchesNoProxyFile(t *testing.T) {
	ctx := u10cFixture(t)
	u10cApplication(t, ctx, 1, "goldenapp0000000000001", "https://app.example.com", false)
	remote := u10cUseRemote(t)

	job := DeleteResource{Kind: "application", ID: 1, Options: &DeleteResourceOptions{DeleteFromCoolifyOnly: true}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if commands := remote.commands(); len(commands) != 0 {
		t.Fatalf("a resource outside maintenance mode ran proxy commands:\n%s", strings.Join(commands, "\n"))
	}
}

func TestAFailedMaintenanceCleanupDoesNotFailTheDeletion(t *testing.T) {
	ctx := u10cFixture(t)
	u10cApplication(t, ctx, 1, "goldenapp0000000000001", "https://gone.example.com", true)
	remote := u10cUseRemote(t)
	remote.err = errors.New("ssh: connection refused")

	job := DeleteResource{Kind: "application", ID: 1, Options: &DeleteResourceOptions{DeleteFromCoolifyOnly: true}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("delete: %v", err)
	}
	count, err := db.Table("applications").Count(ctx)
	if err != nil || count != 0 {
		t.Fatalf("the application row must be gone: %d %v", count, err)
	}
}

func u10cService(t *testing.T, ctx context.Context, maintenance bool) {
	t.Helper()
	e26SeedService(t, ctx, 1, 1, 1)
	if _, err := db.Table("services").WhereEq("id", 1).Update(ctx, db.Values{"is_maintenance_enabled": maintenance, "maintenance_page": "<h1>Service back soon</h1>"}); err != nil {
		t.Fatalf("set maintenance mode: %v", err)
	}
	if _, err := db.Table("service_applications").WhereEq("id", 1).Update(ctx, db.Values{"fqdn": "https://svc.example.com,http://svc2.example.com"}); err != nil {
		t.Fatalf("set the domains: %v", err)
	}
}

func TestDeletingAServiceInMaintenanceModeRemovesItsRoute(t *testing.T) {
	ctx := u10cFixture(t)
	u10cService(t, ctx, true)
	remote := u10cUseRemote(t)

	job := DeleteResource{Kind: "service", ID: 1, Options: &DeleteResourceOptions{DeleteFromCoolifyOnly: true}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("delete: %v", err)
	}
	for _, want := range []string{u10cKeepNone, "rm -f " + u10cConfig, u10cRemoveCt} {
		if !remote.has(want) {
			t.Fatalf("missing command %q:\n%s", want, strings.Join(remote.commands(), "\n"))
		}
	}
}

func TestStartingAServiceInMaintenanceModeWritesItsPageAndRoutes(t *testing.T) {
	ctx := u10cFixture(t)
	u10cService(t, ctx, true)
	remote := u10cUseRemote(t)

	job := A12bServiceLifecycle{ServiceID: 1, Action: "start", Exec: &a12bTransport{}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("start the service: %v", err)
	}

	page, ok := remote.uploaded(u10cPages + "/maintenance-goldenservice0000000001.html")
	if !ok || page != "<h1>Service back soon</h1>" {
		t.Fatalf("the custom page of the service was not written: %q (%v)", page, ok)
	}
	configuration, ok := remote.uploaded(u10cConfig)
	if !ok {
		t.Fatalf("the Traefik configuration was not written:\n%s", strings.Join(remote.commands(), "\n"))
	}
	want := "coolify-maintenance-goldenservice0000000001-0-https:\n"
	if !strings.Contains(configuration, want) || !strings.Contains(configuration, "Host(`svc2.example.com`) && PathPrefix(`/`)") {
		t.Fatalf("the configuration does not route the domains of the service:\n%s", configuration)
	}
}

func TestStartingAServiceOutsideMaintenanceModeTouchesNoProxyFile(t *testing.T) {
	ctx := u10cFixture(t)
	u10cService(t, ctx, false)
	remote := u10cUseRemote(t)

	job := A12bServiceLifecycle{ServiceID: 1, Action: "start", Exec: &a12bTransport{}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("start the service: %v", err)
	}
	if commands := remote.commands(); len(commands) != 0 {
		t.Fatalf("a service outside maintenance mode ran proxy commands:\n%s", strings.Join(commands, "\n"))
	}
}

func TestADeploymentOfAnApplicationInMaintenanceModeRewritesItsRoutes(t *testing.T) {
	ctx := u10cFixture(t)
	u10cApplication(t, ctx, 1, "goldenapp0000000000001", "https://new.example.com", true)
	remote := u10cUseRemote(t)

	application, err := model.Query[models.Application]().With("settings").Find(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := e01dMaintenancePage(&application)(ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}
	configuration, ok := remote.uploaded(u10cConfig)
	if !ok || !strings.Contains(configuration, "Host(`new.example.com`) && PathPrefix(`/`)") {
		t.Fatalf("the new domain is not routed to the maintenance page:\n%s", configuration)
	}
	if _, ok := remote.uploaded(u10cPages + "/maintenance-goldenapp0000000000001.html"); !ok {
		t.Fatal("the maintenance page was not written")
	}

	remote.batches = nil
	application.IsMaintenanceEnabled = false
	if err := e01dMaintenancePage(&application)(ctx); err != nil || len(remote.commands()) != 0 {
		t.Fatalf("an application outside maintenance mode ran proxy commands: %v\n%s", err, strings.Join(remote.commands(), "\n"))
	}
}
