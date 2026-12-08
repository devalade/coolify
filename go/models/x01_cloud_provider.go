package models

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/cloud"
)

// RefreshCloudProviderState reads the status of a cloud server from the
// provider of its token and stores a newly reported address. It returns the
// status, or nil when the server has no linked cloud server.
func (s *Server) RefreshCloudProviderState(ctx context.Context) (*string, error) {
	if s.CloudProviderTokenID == nil {
		return nil, nil
	}

	token, err := model.Find[CloudProviderToken](ctx, *s.CloudProviderTokenID)
	if err != nil {
		var missing *db.NotFoundError
		if errors.As(err, &missing) {
			return nil, nil
		}

		return nil, fmt.Errorf("load cloud provider token %d: %w", *s.CloudProviderTokenID, err)
	}

	switch token.Provider {
	case "hetzner":
		if s.HetznerServerID == nil {
			return nil, nil
		}

		return s.RefreshHetznerState(ctx, &token)
	case "vultr":
		if s.VultrInstanceID == nil {
			return nil, nil
		}

		return s.RefreshVultrState(ctx, &token)
	case "digitalocean":
		if s.DigitaloceanDropletID == nil {
			return nil, nil
		}

		return s.RefreshDigitalOceanState(ctx, &token)
	case "hostinger":
		if s.HostingerVirtualMachineID == nil {
			return nil, nil
		}

		return s.RefreshHostingerState(ctx, &token)
	default:
		return nil, nil
	}
}

// RefreshHetznerState stores the status and the address of a Hetzner server.
func (s *Server) RefreshHetznerState(ctx context.Context, token *CloudProviderToken) (*string, error) {
	if s.IsTransferredAway() {
		return s.HetznerServerStatus, nil
	}
	if s.HetznerServerID == nil || token == nil || token.Provider != "hetzner" {
		return s.HetznerServerStatus, nil
	}

	server, err := cloud.NewHetzner(token.Token.Value).GetServer(ctx, *s.HetznerServerID)
	if err != nil {
		return nil, err
	}

	status := x01StringPointer(server["status"])
	if !x01SameStringPointer(s.HetznerServerStatus, status) {
		if err := s.x01PersistProviderState(ctx, db.Values{"hetzner_server_status": status}); err != nil {
			return nil, err
		}
	}

	assigned := x01StringPointer(x01CloudField(server, "public_net", "ipv4", "ip"))
	if assigned == nil {
		assigned = cloud.HetznerIPv6Address(x01StringPointer(x01CloudField(server, "public_net", "ipv6", "ip")))
	}
	if _, err := s.BackfillPlaceholderIP(ctx, assigned); err != nil {
		return nil, err
	}

	return status, nil
}

// RefreshVultrState stores the status and the address of a Vultr instance, and
// marks an instance that the API no longer knows as deleted.
func (s *Server) RefreshVultrState(ctx context.Context, token *CloudProviderToken) (*string, error) {
	if s.IsTransferredAway() {
		return s.VultrInstanceStatus, nil
	}
	if s.VultrInstanceID == nil || token == nil {
		return nil, nil
	}

	service := cloud.NewVultr(token.Token.Value)
	instance, err := service.GetInstance(ctx, *s.VultrInstanceID)
	if err != nil {
		if status, ok := cloud.StatusCode(err); ok && status == 404 {
			deleted := "deleted"
			if !x01SameStringPointer(s.VultrInstanceStatus, &deleted) {
				if err := s.x01PersistProviderState(ctx, db.Values{"vultr_instance_status": deleted}); err != nil {
					return nil, err
				}
			}

			return &deleted, nil
		}

		return nil, err
	}

	var status *string
	if powerStatus, _ := instance["power_status"].(string); powerStatus == "stopped" {
		stopped := "stopped"
		status = &stopped
	} else {
		status = x01StringPointer(instance["status"])
	}

	if !x01SameStringPointer(s.VultrInstanceStatus, status) {
		if err := s.x01PersistProviderState(ctx, db.Values{"vultr_instance_status": status}); err != nil {
			return nil, err
		}
	}
	if _, err := s.BackfillPlaceholderIP(ctx, service.GetPublicIP(instance, false, true)); err != nil {
		return nil, err
	}

	return status, nil
}

// RefreshDigitalOceanState stores the status and the address of a droplet, and
// marks a droplet that the API no longer knows as deleted.
func (s *Server) RefreshDigitalOceanState(ctx context.Context, token *CloudProviderToken) (*string, error) {
	if s.IsTransferredAway() {
		return s.DigitaloceanDropletStatus, nil
	}
	if s.DigitaloceanDropletID == nil || token == nil || token.Provider != "digitalocean" {
		return s.DigitaloceanDropletStatus, nil
	}

	service := cloud.NewDigitalOcean(token.Token.Value)
	droplet, err := service.GetDroplet(ctx, *s.DigitaloceanDropletID)
	if err != nil {
		if status, ok := cloud.StatusCode(err); ok && status == 404 {
			deleted := "deleted"
			if err := s.x01PersistProviderState(ctx, db.Values{"digitalocean_droplet_status": deleted}); err != nil {
				return nil, err
			}

			return &deleted, nil
		}

		return nil, err
	}
	if len(droplet) == 0 {
		return s.DigitaloceanDropletStatus, nil
	}

	status := x01StringPointer(droplet["status"])
	if err := s.x01PersistProviderState(ctx, db.Values{"digitalocean_droplet_status": status}); err != nil {
		return nil, err
	}
	if _, err := s.BackfillPlaceholderIP(ctx, service.GetPublicIPAddress(droplet, true, true)); err != nil {
		return nil, err
	}

	return status, nil
}

// RefreshHostingerState stores the state and the address of a virtual machine.
func (s *Server) RefreshHostingerState(ctx context.Context, token *CloudProviderToken) (*string, error) {
	if s.IsTransferredAway() {
		return s.HostingerVirtualMachineStatus, nil
	}
	if s.HostingerVirtualMachineID == nil || token == nil || token.Provider != "hostinger" {
		return s.HostingerVirtualMachineStatus, nil
	}

	service := cloud.NewHostinger(token.Token.Value)
	virtualMachine, err := service.GetVirtualMachine(ctx, *s.HostingerVirtualMachineID)
	if err != nil {
		return nil, err
	}
	if len(virtualMachine) == 0 {
		return s.HostingerVirtualMachineStatus, nil
	}

	status := x01StringPointer(virtualMachine["state"])
	if err := s.x01PersistProviderState(ctx, db.Values{"hostinger_virtual_machine_status": status}); err != nil {
		return nil, err
	}
	if _, err := s.BackfillPlaceholderIP(ctx, service.GetPublicIPAddress(virtualMachine)); err != nil {
		return nil, err
	}

	return status, nil
}

// BackfillPlaceholderIP replaces the placeholder address of a new cloud server
// with the address the provider reports. It only writes while the row still
// holds no real address, so a concurrent edit is not overwritten.
func (s *Server) BackfillPlaceholderIP(ctx context.Context, ip *string) (bool, error) {
	if s.IsTransferredAway() {
		return false, nil
	}

	var normalized *string
	if ip != nil && strings.TrimSpace(*ip) != "" {
		value := NormalizeServerIP(*ip)
		normalized = &value
	}
	if IsPlaceholderIP(normalized) {
		return false, nil
	}

	updated, err := model.Query[Server]().
		WhereEq("id", s.ID).
		WhereGroup(func(q *model.Builder[Server]) *model.Builder[Server] {
			group := q.WhereNull("ip").OrWhere("ip", "=", "")
			for _, placeholder := range PlaceholderIPs {
				group = group.OrWhere("ip", "=", placeholder)
			}

			return group
		}).
		Update(ctx, db.Values{"ip": *normalized})
	if err != nil {
		return false, fmt.Errorf("backfill the address of server %d: %w", s.ID, err)
	}
	if updated == 0 {
		return false, nil
	}

	s.IP = *normalized

	settings := s.Settings
	if settings == nil {
		loaded, err := model.Query[ServerSetting]().WhereEq("server_id", s.ID).First(ctx)
		if err == nil {
			settings = &loaded
			s.Settings = settings
		}
	}
	if settings != nil {
		if err := settings.ForgetSSHHostKey(ctx); err != nil {
			return true, fmt.Errorf("forget the SSH host key of server %d: %w", s.ID, err)
		}
	}

	return true, nil
}

func (s *Server) x01PersistProviderState(ctx context.Context, values db.Values) error {
	if len(values) == 0 {
		return nil
	}

	if err := model.Update(ctx, s, values); err != nil {
		return fmt.Errorf("store cloud provider state of server %d: %w", s.ID, err)
	}

	return nil
}

func x01CloudField(value any, keys ...string) any {
	current := value
	for _, key := range keys {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[key]
	}

	return current
}

func x01StringPointer(value any) *string {
	text, ok := value.(string)
	if !ok {
		return nil
	}

	return &text
}

func x01SameStringPointer(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}

	return *left == *right
}
