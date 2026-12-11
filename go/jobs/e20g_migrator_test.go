package jobs

import (
	"context"
	"testing"

	"app/models"
)

// TestE20gMigratorOptionsUseTheSSHTransportOfTheServer is the gate of the
// second E-20g fix: without an executor the SSH precheck of every transfer
// reported an unknown error.
func TestE20gMigratorOptionsUseTheSSHTransportOfTheServer(t *testing.T) {
	previousKeyFile := e20gEnsureKeyFile
	e20gEnsureKeyFile = func(*models.Server) (string, error) { return "/tmp/e20g-key", nil }
	t.Cleanup(func() { e20gEnsureKeyFile = previousKeyFile })
	loaded := false
	previousLoad := e20fLoadServerRelations
	e20fLoadServerRelations = func(context.Context, *models.Server) error { loaded = true; return nil }
	t.Cleanup(func() { e20fLoadServerRelations = previousLoad })
	previousFQDN := e20gInstanceFQDN
	e20gInstanceFQDN = func(context.Context) string { return "https://e20g.test" }
	t.Cleanup(func() { e20gInstanceFQDN = previousFQDN })

	server := &models.Server{ID: 42, UUID: "e20g-server", IP: "192.0.2.10", Port: 22, User: "root", PrivateKeyID: 7}

	options := e20gMigratorOptions(context.Background(), server)
	if options.Exec == nil {
		t.Fatal("the migrator has no SSH transport, so its SSH precheck reports an unknown error")
	}
	if !loaded {
		t.Fatal("the migrator did not load the private key and the settings of the server, so a server from a handler has no SSH transport")
	}
	if options.Exporter == nil || options.CoolifyVersion != e20dEnv("COOLIFY_VERSION", "") {
		t.Fatalf("the migrator options lost a collaborator: %+v", options)
	}
}
