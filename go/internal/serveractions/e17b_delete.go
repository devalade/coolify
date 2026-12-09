package serveractions

// This file ports DeleteServer: it removes the resources of a server first,
// stops Sentinel, deletes the cloud server when asked, and only then removes
// the server row from Coolify.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"go.laravel.com/model"

	"app/internal/cloud"
	"app/models"
)

// E17bServerResource is one resource that DeleteServer removes before the server.
type E17bServerResource struct {
	// Kind is the resource type of the PHP resource interface: application,
	// service, or one of the standalone database types.
	Kind string
	ID   int64
	UUID string
	Name string
}

// E17bDeleteServerOptions carry the input of DeleteServer that is not on the server
// row, and the seams to the code of other tasks.
type E17bDeleteServerOptions struct {
	DeleteFromHetzner      bool
	DeleteFromVultr        bool
	DeleteFromDigitalOcean bool
	DeleteFromHostinger    bool
	// The provider ids are used when the server row is already gone.
	HetznerServerID           *int64
	VultrInstanceID           *string
	DigitalOceanDropletID     *int64
	HostingerVirtualMachineID *int64
	CloudProviderTokenID      *int64
	// TeamID is read from the server when it exists.
	TeamID                    int64
	RemoveResourcesFromServer bool
	// Resources are the primary resources of the server.
	Resources []E17bServerResource
	// DeleteResource removes one resource. E-26 supplies the real job; nil keeps
	// the resources, and DeleteServer then keeps the server soft-deleted so the
	// retry can remove them.
	DeleteResource func(ctx context.Context, server *models.Server, resource E17bServerResource, deleteFromCoolifyOnly bool) error
	// CloudToken looks the provider token up. The default reads cloud_provider_tokens.
	CloudToken func(ctx context.Context, provider string, tokenID *int64, teamID int64) (string, error)
	// NotifyHetznerFailed tells the team when Hetzner still hosts the server.
	NotifyHetznerFailed func(ctx context.Context, teamID, serverID int64, message string)
	// Redact cleans an error message of secrets and addresses.
	Redact func(string) string
	// CloudHTTP replaces the HTTP client of the provider calls.
	CloudHTTP *http.Client
	Exec      Executor
	// ForceDelete removes the server row. Nil uses model.Delete.
	ForceDelete func(ctx context.Context, server *models.Server) error
}

// DeleteServer removes a server and, when asked, its cloud server.
func DeleteServer(ctx context.Context, server *models.Server, options E17bDeleteServerOptions) error {
	// Another Coolify instance manages the cloud server of a transferred server.
	if server != nil && server.IsTransferredAway() {
		options.DeleteFromHetzner = false
		options.DeleteFromVultr = false
		options.DeleteFromDigitalOcean = false
		options.DeleteFromHostinger = false
	}
	if server != nil {
		options.TeamID = server.TeamID
	}

	// Before the cloud server is deleted, while the containers can still be
	// removed. A deleted cloud server takes its containers with it, and another
	// instance runs those of a transferred server.
	deletesCloudServer := options.DeleteFromHetzner || options.DeleteFromVultr || options.DeleteFromDigitalOcean || options.DeleteFromHostinger
	removeFromServer := options.RemoveResourcesFromServer && !deletesCloudServer && (server == nil || !server.IsTransferredAway())
	resourcesDeleted := true
	if server != nil {
		resourcesDeleted = deleteServerResources(ctx, server, options, removeFromServer)
	}

	// A Sentinel that keeps running would push to Coolify for a server that no
	// longer exists.
	if server != nil && !server.IsTransferredAway() && !options.DeleteFromHetzner && !options.DeleteFromVultr && !options.DeleteFromDigitalOcean {
		stopSentinelForDelete(ctx, options.Exec, server)
	}

	if options.DeleteFromHetzner && (options.HetznerServerID != nil || (server != nil && server.HetznerServerID != nil)) {
		hetznerID := options.HetznerServerID
		if hetznerID == nil && server != nil {
			hetznerID = server.HetznerServerID
		}
		if err := deleteServerFromHetzner(ctx, *hetznerID, options); err != nil {
			return err
		}
	}

	if options.DeleteFromVultr && (options.VultrInstanceID != nil || (server != nil && server.VultrInstanceID != nil)) {
		instanceID := options.VultrInstanceID
		if instanceID == nil && server != nil {
			instanceID = server.VultrInstanceID
		}
		token, err := deleteServerToken(ctx, "vultr", options)
		if err != nil {
			return err
		}
		client := cloud.NewVultr(token)
		if options.CloudHTTP != nil {
			client.Client.HTTP = options.CloudHTTP
		}
		if err := client.DeleteInstance(ctx, *instanceID); err != nil {
			return fmt.Errorf("delete Vultr instance %s: %w", *instanceID, err)
		}
	}

	if options.DeleteFromDigitalOcean && (options.DigitalOceanDropletID != nil || (server != nil && server.DigitaloceanDropletID != nil)) {
		dropletID := options.DigitalOceanDropletID
		if dropletID == nil && server != nil {
			dropletID = server.DigitaloceanDropletID
		}
		token, err := deleteServerToken(ctx, "digitalocean", options)
		if err != nil {
			return err
		}
		client := cloud.NewDigitalOcean(token)
		if options.CloudHTTP != nil {
			client.Client.HTTP = options.CloudHTTP
		}
		if err := client.DeleteDroplet(ctx, *dropletID); err != nil {
			return fmt.Errorf("delete DigitalOcean droplet %d: %w", *dropletID, err)
		}
	}

	if options.DeleteFromHostinger && (options.HostingerVirtualMachineID != nil || (server != nil && server.HostingerVirtualMachineID != nil)) {
		machineID := options.HostingerVirtualMachineID
		if machineID == nil && server != nil {
			machineID = server.HostingerVirtualMachineID
		}
		token, err := deleteServerToken(ctx, "hostinger", options)
		if err != nil {
			return err
		}
		client := cloud.NewHostinger(token)
		if options.CloudHTTP != nil {
			client.Client.HTTP = options.CloudHTTP
		}
		machine, err := client.GetVirtualMachine(ctx, *machineID)
		if err != nil {
			return fmt.Errorf("read Hostinger VPS %d: %w", *machineID, err)
		}
		subscriptionID, _ := machine["subscription_id"].(string)
		if subscriptionID == "" {
			return errors.New("The Hostinger VPS has no subscription.")
		}
		if _, err := client.DisableAutoRenewal(ctx, subscriptionID); err != nil {
			return fmt.Errorf("disable the auto-renewal of Hostinger VPS %d: %w", *machineID, err)
		}
	}

	slog.DebugContext(ctx, "deleting server from Coolify", "server_id", serverIDOf(server))

	// If the server is already deleted from Coolify, skip this part.
	if server == nil {
		return nil
	}
	// The server stays soft-deleted, so no resource is left without a server.
	// cleanup:stuck-resources retries it.
	if !resourcesDeleted {
		return nil
	}

	if options.ForceDelete != nil {
		if err := options.ForceDelete(ctx, server); err != nil {
			slog.ErrorContext(ctx, "could not force delete the server", "server_id", server.ID, "error", err)
		}

		return nil
	}
	if err := model.Delete(ctx, server); err != nil {
		slog.ErrorContext(ctx, "could not force delete the server", "server_id", server.ID, "error", err)
	}

	return nil
}

func serverIDOf(server *models.Server) int64 {
	if server == nil {
		return 0
	}

	return server.ID
}

// deleteServerResources deletes the resources one after the other. A resource
// whose server does not respond is still deleted from Coolify.
func deleteServerResources(ctx context.Context, server *models.Server, options E17bDeleteServerOptions, removeFromServer bool) bool {
	if len(options.Resources) == 0 {
		return true
	}
	if options.DeleteResource == nil {
		// Without the resource job (E-26) the server must not disappear: the
		// resources would be left without a server.
		return false
	}
	deleted := true
	for _, resource := range options.Resources {
		if err := options.DeleteResource(ctx, server, resource, !removeFromServer); err != nil {
			deleted = false
			slog.ErrorContext(ctx, "failed to delete a resource of a deleted server",
				"error", err, "server_id", server.ID, "resource_type", resource.Kind, "resource_id", resource.ID)
		}
	}

	return deleted
}

func stopSentinelForDelete(ctx context.Context, exec Executor, server *models.Server) {
	if server.Settings == nil || !server.Settings.IsSentinelEnabled || !server.IsFunctional() {
		return
	}
	if exec == nil {
		return
	}
	if _, err := exec.Execute(ctx, []string{"docker rm -f coolify-sentinel"}, ExecOptions{NoSudo: false, Timeout: 30 * time.Second, MaxAttempts: 1}); err != nil {
		slog.WarnContext(ctx, "could not stop Sentinel before deleting the server", "server_id", server.ID, "error", err)
	}
}

// deleteServerToken reads the provider token: the given one when it belongs to
// the team, else the first token of the team for that provider.
func deleteServerToken(ctx context.Context, provider string, options E17bDeleteServerOptions) (string, error) {
	lookup := options.CloudToken
	if lookup == nil {
		lookup = E17bCloudProviderTokenFor
	}

	token, err := lookup(ctx, provider, options.CloudProviderTokenID, options.TeamID)
	if err != nil {
		return "", fmt.Errorf("no %s token found for the server team: %w", provider, err)
	}

	return token, nil
}

// E17bCloudProviderTokenFor looks a cloud provider token up in the database.
func E17bCloudProviderTokenFor(ctx context.Context, provider string, tokenID *int64, teamID int64) (string, error) {
	if tokenID != nil {
		token, err := model.Query[models.CloudProviderToken]().
			WhereEq("id", *tokenID).
			WhereEq("team_id", teamID).
			WhereEq("provider", provider).
			First(ctx)
		if err == nil {
			return token.Token.Value, nil
		}
	}
	first, err := model.Query[models.CloudProviderToken]().
		WhereEq("team_id", teamID).
		WhereEq("provider", provider).
		First(ctx)
	if err != nil {
		return "", err
	}

	return first.Token.Value, nil
}

func deleteServerFromHetzner(ctx context.Context, serverID int64, options E17bDeleteServerOptions) error {
	token, err := deleteServerToken(ctx, "hetzner", options)
	if err != nil {
		notifyHetznerDeletionFailed(ctx, serverID, options, err)

		return nil
	}
	client := cloud.NewHetzner(token)
	if options.CloudHTTP != nil {
		client.Client.HTTP = options.CloudHTTP
	}
	if err := client.DeleteServer(ctx, serverID); err != nil {
		slog.ErrorContext(ctx, "could not delete the server from Hetzner", "hetzner_server_id", serverID, "error", err)
		notifyHetznerDeletionFailed(ctx, serverID, options, err)

		return nil
	}

	return nil
}

func notifyHetznerDeletionFailed(ctx context.Context, serverID int64, options E17bDeleteServerOptions, err error) {
	if options.NotifyHetznerFailed == nil {
		return
	}
	message := err.Error()
	if options.Redact != nil {
		message = options.Redact(message)
	}
	options.NotifyHetznerFailed(ctx, options.TeamID, serverID, message)
}
