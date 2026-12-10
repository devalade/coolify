package feature_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/handlers/destinationui"
	"app/models"
)

// u23FakeServerOps replaces the SSH seam with a recorder.
func u23FakeServerOps(t *testing.T, failure error) *[]string {
	t.Helper()

	var commands []string
	previous := destinationui.U23RunOnServer
	destinationui.U23RunOnServer = func(_ context.Context, server *models.Server, run []string) error {
		for _, command := range run {
			commands = append(commands, server.UUID+": "+command)
		}

		return failure
	}
	t.Cleanup(func() { destinationui.U23RunOnServer = previous })

	return &commands
}

func u23SeedDestination(t *testing.T, app u23Fixture, id, serverID int64, uuid, name, network string) {
	t.Helper()

	if err := db.Table("standalone_dockers").Insert(app.client.Context(), db.Values{
		"id": id, "uuid": uuid, "name": name, "network": network, "server_id": serverID,
	}); err != nil {
		t.Fatalf("seed destination %s: %v", name, err)
	}
}

func u23SeedAttachedApplication(t *testing.T, app u23Fixture, destinationID int64) {
	t.Helper()

	if err := db.Table("applications").Insert(app.client.Context(), db.Values{
		"id": 1, "uuid": "u23-application-1", "name": "Attached App", "git_repository": "https://example.com/app.git",
		"git_branch": "main", "build_pack": "dockerfile", "environment_id": 1,
		"destination_type": models.StandaloneDockerMorphName, "destination_id": destinationID,
	}); err != nil {
		t.Fatalf("seed the application: %v", err)
	}
}

func u23DestinationName(t *testing.T, app u23Fixture, id int64) (string, bool) {
	t.Helper()

	name, err := db.Table("standalone_dockers").WhereEq("id", id).Value[string](app.client.Context(), "name")
	if db.IsNotFound(err) {
		return "", false
	}
	if err != nil {
		t.Fatalf("read destination %d: %v", id, err)
	}

	return name, true
}

func u23DestinationForm(serverUUID, name, network string) map[string]any {
	return map[string]any{"serverUuid": serverUUID, "name": name, "network": network}
}

func TestU23DestinationIndexListsTheTeamOnly(t *testing.T) {
	app := u23App(t)
	u23SeedWorld(t, app)
	u23SeedDestination(t, app, 1, 1, "u23-destination-1", "Team destination", "net-one")
	u23SeedDestination(t, app, 2, 2, "u23-destination-2", "Foreign destination", "net-two")

	page := app.client.ActingAs(app.owner).Get("/destinations").AssertOK().AssertInertia("Destination/Index")
	page.AssertProp("canCreate", true)
	if !strings.Contains(page.Body, "Team destination") || strings.Contains(page.Body, "Foreign destination") {
		t.Fatal("the list must show the destinations of the team only")
	}
	app.client.ActingAs(app.member).Get("/destinations").AssertOK().AssertInertia("Destination/Index").AssertProp("canCreate", false)
}

func TestU23DestinationCreateRunsTheNetworkOnTheServer(t *testing.T) {
	app := u23App(t)
	u23SeedWorld(t, app)
	commands := u23FakeServerOps(t, nil)
	owner := app.client.ActingAs(app.owner)

	response := owner.WithoutRedirects().PostJSON("/destinations", u23DestinationForm("u23-server-1", "web-net", "web-net"))
	created, err := model.Query[models.StandaloneDocker]().WhereEq("network", "web-net").First(app.client.Context())
	if err != nil {
		t.Fatalf("the destination was not saved: %v", err)
	}
	response.AssertRedirect("/destination/" + created.UUID)
	if created.ServerID != 1 || created.Name != "web-net" {
		t.Fatalf("destination = %+v, want web-net on server 1", created)
	}
	if len(*commands) != 2 || !strings.Contains((*commands)[0], "docker network create") || !strings.Contains((*commands)[1], "coolify-proxy") {
		t.Fatalf("commands = %v, want the ensure and proxy connect commands", *commands)
	}

	// The same network again, a bad name, and a server of another team.
	owner.PostJSON("/destinations", u23DestinationForm("u23-server-1", "again", "web-net")).AssertUnprocessable()
	owner.PostJSON("/destinations", u23DestinationForm("u23-server-1", "bad", "-bad net")).AssertUnprocessable()
	owner.PostJSON("/destinations", u23DestinationForm("u23-server-2", "foreign", "foreign-net")).AssertNotFound()
	if n, _ := model.Query[models.StandaloneDocker]().Count(app.client.Context()); n != 1 {
		t.Fatalf("destinations = %d, want only the first one saved", n)
	}
	if len(*commands) != 2 {
		t.Fatalf("commands = %v, want no command for a refused destination", *commands)
	}

	app.client.ActingAs(app.member).PostJSON("/destinations", u23DestinationForm("u23-server-1", "member", "member-net")).AssertForbidden()
	app.client.ActingAs(app.other).PostJSON("/destinations", u23DestinationForm("u23-server-1", "other", "other-net")).AssertNotFound()
	if n, _ := model.Query[models.StandaloneDocker]().Count(app.client.Context()); n != 1 {
		t.Fatalf("destinations = %d, want a member and another team to create nothing", n)
	}
}

func TestU23DestinationCreateOnSwarmServerSkipsDocker(t *testing.T) {
	app := u23App(t)
	u23SeedWorld(t, app)
	if _, err := db.Table("server_settings").WhereEq("server_id", 1).Update(app.client.Context(), db.Values{"is_swarm_manager": true}); err != nil {
		t.Fatalf("make the server a swarm manager: %v", err)
	}
	commands := u23FakeServerOps(t, nil)

	app.client.ActingAs(app.owner).WithoutRedirects().PostJSON("/destinations", u23DestinationForm("u23-server-1", "swarm-net", "swarm-net")).
		AssertRedirectContains("/destination/")
	swarm, err := model.Query[models.SwarmDocker]().WhereEq("network", "swarm-net").First(app.client.Context())
	if err != nil || swarm.ServerID != 1 {
		t.Fatalf("swarm destination = %+v (%v), want one on server 1", swarm, err)
	}
	if len(*commands) != 0 {
		t.Fatalf("commands = %v, want a swarm destination to run no Docker command", *commands)
	}
}

func TestU23DestinationRenameAndDefaultRow(t *testing.T) {
	app := u23App(t)
	u23SeedWorld(t, app)
	u23SeedDestination(t, app, 0, 1, "u23-destination-0", "Default", "coolify")
	u23SeedDestination(t, app, 1, 1, "u23-destination-1", "Team destination", "net-one")
	u23SeedDestination(t, app, 2, 2, "u23-destination-2", "Foreign destination", "net-two")
	owner := app.client.ActingAs(app.owner)

	owner.From("/destination/u23-destination-1").PatchJSON("/destination/u23-destination-1", map[string]any{"name": "Renamed"}).AssertRedirectBack()
	if name, _ := u23DestinationName(t, app, 1); name != "Renamed" {
		t.Fatalf("name = %q, want Renamed", name)
	}
	// Row 0 is written through the id 0 helper.
	owner.From("/destination/u23-destination-0").PatchJSON("/destination/u23-destination-0", map[string]any{"name": "Coolify network"}).AssertRedirectBack()
	if name, _ := u23DestinationName(t, app, 0); name != "Coolify network" {
		t.Fatalf("default name = %q, want Coolify network", name)
	}
	owner.PatchJSON("/destination/u23-destination-1", map[string]any{"name": ""}).AssertUnprocessable()

	// A member cannot rename; another team is sent to the list and changes nothing.
	app.client.ActingAs(app.member).PatchJSON("/destination/u23-destination-1", map[string]any{"name": "Member"}).AssertForbidden()
	app.client.ActingAs(app.other).WithoutRedirects().PatchJSON("/destination/u23-destination-1", map[string]any{"name": "Other"}).AssertRedirect("/destinations")
	if name, _ := u23DestinationName(t, app, 1); name != "Renamed" {
		t.Fatalf("name = %q, want it untouched by a member and another team", name)
	}
	app.client.ActingAs(app.other).WithoutRedirects().Get("/destination/u23-destination-1").AssertRedirect("/destinations")
	app.client.ActingAs(app.other).WithoutRedirects().Get("/destination/u23-destination-1/danger").AssertRedirect("/destinations")
	app.client.ActingAs(app.other).WithoutRedirects().Get("/destination/u23-destination-1/resources").AssertRedirect("/destinations")

	page := owner.Get("/destination/u23-destination-0").AssertOK().AssertInertia("Destination/Show")
	page.AssertProp("destination.isDefault", true)
}

func TestU23DestinationDelete(t *testing.T) {
	app := u23App(t)
	u23SeedWorld(t, app)
	u23SeedDestination(t, app, 0, 1, "u23-destination-0", "Default", "coolify")
	u23SeedDestination(t, app, 1, 1, "u23-destination-1", "Team destination", "net-one")
	u23SeedDestination(t, app, 2, 1, "u23-destination-3", "Busy destination", "net-busy")
	u23SeedDestination(t, app, 3, 2, "u23-destination-2", "Foreign destination", "net-two")
	u23SeedAttachedApplication(t, app, 2)
	commands := u23FakeServerOps(t, nil)
	owner := app.client.ActingAs(app.owner)

	// Resources attached, the default network, a member, and another team: nothing runs.
	owner.From("/destination/u23-destination-3/danger").Delete("/destination/u23-destination-3").AssertRedirectBack()
	owner.From("/destination/u23-destination-0/danger").Delete("/destination/u23-destination-0").AssertRedirectBack()
	app.client.ActingAs(app.member).Delete("/destination/u23-destination-1").AssertForbidden()
	app.client.ActingAs(app.other).WithoutRedirects().Delete("/destination/u23-destination-1").AssertRedirect("/destinations")
	owner.WithoutRedirects().Delete("/destination/u23-destination-2").AssertRedirect("/destinations")
	if len(*commands) != 0 {
		t.Fatalf("commands = %v, want a refused delete to leave Docker alone", *commands)
	}
	for _, id := range []int64{0, 1, 2, 3} {
		if _, ok := u23DestinationName(t, app, id); !ok {
			t.Fatalf("destination %d was deleted", id)
		}
	}

	// A failed network removal keeps the row.
	failing := u23FakeServerOps(t, errors.New("docker is down"))
	owner.From("/destination/u23-destination-1/danger").Delete("/destination/u23-destination-1").AssertRedirectBack()
	if _, ok := u23DestinationName(t, app, 1); !ok {
		t.Fatal("the destination was deleted although its network could not be removed")
	}
	if len(*failing) != 2 {
		t.Fatalf("commands = %v, want the disconnect and the remove", *failing)
	}

	ok := u23FakeServerOps(t, nil)
	owner.WithoutRedirects().Delete("/destination/u23-destination-1").AssertRedirect("/destinations")
	if _, found := u23DestinationName(t, app, 1); found {
		t.Fatal("the destination is still there")
	}
	if len(*ok) != 2 || !strings.Contains((*ok)[0], "docker network disconnect 'net-one' coolify-proxy") || !strings.Contains((*ok)[1], "docker network rm") && strings.Contains((*ok)[1], "net-one") {
		t.Fatalf("commands = %v, want the disconnect and the remove of net-one", *ok)
	}
}

func TestU23DestinationResources(t *testing.T) {
	app := u23App(t)
	u23SeedWorld(t, app)
	u23SeedDestination(t, app, 1, 1, "u23-destination-1", "Team destination", "net-one")
	u23SeedAttachedApplication(t, app, 1)
	owner := app.client.ActingAs(app.owner)

	page := owner.Get("/destination/u23-destination-1/resources").AssertOK().AssertInertia("Destination/Show")
	page.AssertProp("resources.0.name", "Attached App")
	page.AssertProp("resources.0.url", "/project/u23-project-1/environment/u23-environment-1/application/u23-application-1")

	if err := db.Table("swarm_dockers").Insert(app.client.Context(), db.Values{"id": 1, "uuid": "u23-swarm-1", "name": "Swarm", "network": "swarm-net", "server_id": 1}); err != nil {
		t.Fatalf("seed the swarm destination: %v", err)
	}
	owner.WithoutRedirects().Get("/destination/u23-swarm-1/resources").AssertRedirect("/destination/u23-swarm-1")
}
