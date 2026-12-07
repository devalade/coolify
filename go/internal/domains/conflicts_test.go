package domains_test

import (
	"testing"

	"app/internal/domains"
)

func TestFindDomainConflicts(t *testing.T) {
	app := domains.Resource{
		UUID: "app-1",
		Name: "My App",
		Type: "application",
		Link: "/project/x/application/app-1",
		Domains: []domains.DomainEntry{
			{Domain: "https://app.example.com"},
			{Domain: "https://api.example.com", ServiceName: "api"},
		},
	}
	service := domains.Resource{
		UUID: "svc-1",
		Name: "My Stack",
		Type: "service",
		Link: "/project/x/service/svc-1",
		Domains: []domains.DomainEntry{
			{Domain: "https://db.example.com/"},
		},
	}

	t.Run("matches a domain regardless of scheme port and trailing slash", func(t *testing.T) {
		conflicts, has := domains.FindDomainConflicts(
			[]string{"http://app.example.com:3000/", "https://db.example.com"},
			[]domains.Resource{app, service},
			"",
			"",
		)

		if !has || len(conflicts) != 2 {
			t.Fatalf("got %d conflicts, want 2: %+v", len(conflicts), conflicts)
		}
		if conflicts[0].Message != "Domain https://app.example.com is already in use by application 'My App'" {
			t.Errorf("unexpected application message: %q", conflicts[0].Message)
		}
		if conflicts[0].ResourceUUID == nil || *conflicts[0].ResourceUUID != "app-1" {
			t.Errorf("application uuid not reported: %+v", conflicts[0])
		}
		if conflicts[1].Message != "Domain https://db.example.com is already in use by service 'My Stack'" {
			t.Errorf("unexpected service message: %q", conflicts[1].Message)
		}
	})

	t.Run("names the compose service and keeps the rest of the entry", func(t *testing.T) {
		conflicts, _ := domains.FindDomainConflicts(
			[]string{"https://api.example.com"},
			[]domains.Resource{app},
			"",
			"",
		)

		if len(conflicts) != 1 {
			t.Fatalf("got %d conflicts, want 1", len(conflicts))
		}
		if conflicts[0].Message != "Domain https://api.example.com is already in use by application 'My App' (service: api)" {
			t.Errorf("unexpected message: %q", conflicts[0].Message)
		}
		if conflicts[0].ServiceName == nil || *conflicts[0].ServiceName != "api" {
			t.Errorf("service name not reported: %+v", conflicts[0])
		}
	})

	t.Run("does not reveal a hidden resource", func(t *testing.T) {
		hidden := app
		hidden.Hidden = true

		conflicts, _ := domains.FindDomainConflicts([]string{"https://app.example.com"}, []domains.Resource{hidden}, "", "")

		if len(conflicts) != 1 {
			t.Fatalf("got %d conflicts, want 1", len(conflicts))
		}
		if conflicts[0].ResourceName != "another resource" || conflicts[0].ResourceLink != nil || conflicts[0].ResourceUUID != nil {
			t.Errorf("hidden resource leaked: %+v", conflicts[0])
		}
		if conflicts[0].Message != "Domain https://app.example.com is already in use by another resource in this team" {
			t.Errorf("unexpected message: %q", conflicts[0].Message)
		}
	})

	t.Run("skips the resource being edited", func(t *testing.T) {
		_, has := domains.FindDomainConflicts([]string{"https://app.example.com"}, []domains.Resource{app}, "", "app-1")

		if has {
			t.Error("a resource conflicts with its own domain")
		}
	})

	t.Run("reports the instance domain", func(t *testing.T) {
		conflicts, has := domains.FindDomainConflicts(
			[]string{"https://coolify.example.com"},
			nil,
			"https://coolify.example.com/",
			"",
		)

		if !has || len(conflicts) != 1 {
			t.Fatalf("got %d conflicts, want the instance: %+v", len(conflicts), conflicts)
		}
		if conflicts[0].ResourceType != "instance" || conflicts[0].ResourceLink == nil || *conflicts[0].ResourceLink != "#" {
			t.Errorf("unexpected instance conflict: %+v", conflicts[0])
		}
		if conflicts[0].Message != "Domain https://coolify.example.com is already in use by this Coolify instance" {
			t.Errorf("unexpected message: %q", conflicts[0].Message)
		}
	})

	t.Run("no conflict", func(t *testing.T) {
		if _, has := domains.FindDomainConflicts([]string{"https://free.example.com"}, []domains.Resource{app}, "", ""); has {
			t.Error("reported a conflict for a free domain")
		}
	})
}
