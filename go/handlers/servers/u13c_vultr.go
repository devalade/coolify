package servers

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/cloud"
	"app/models"
)

// U13cVultrCatalog is what the order form needs from the Vultr account. It
// loads after the page renders, as wire:init="loadVultrData" does. Error is the
// provider failure that the page shows instead of the form.
type U13cVultrCatalog struct {
	Error   string            `json:"error"`
	Regions []U13bOption      `json:"regions"`
	Plans   []U13cVultrPlan   `json:"plans"`
	Systems []U13cVultrSystem `json:"systems"`
	SSHKeys []U13bOption      `json:"sshKeys"`
}

// U13cVultrPlan is a plan and the regions that sell it. A plan without
// locations is sold everywhere.
type U13cVultrPlan struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Price     string   `json:"price"`
	Locations []string `json:"locations"`
}

// U13cVultrSystem is an operating system of the Vultr catalog.
type U13cVultrSystem struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

// u13cLoadVultrCatalog reads the account of a token. A failed call becomes the
// error of the catalog.
func u13cLoadVultrCatalog(ctx context.Context, token string) U13cVultrCatalog {
	catalog := U13cVultrCatalog{
		Regions: []U13bOption{},
		Plans:   []U13cVultrPlan{},
		Systems: []U13cVultrSystem{},
		SSHKeys: []U13bOption{},
	}
	vultr := u13bVultr(token)

	regions, err := vultr.GetRegions(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Vultr", err)

		return catalog
	}
	plans, err := vultr.GetPlans(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Vultr", err)

		return catalog
	}
	systems, err := vultr.GetOperatingSystems(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Vultr", err)

		return catalog
	}
	sshKeys, err := vultr.GetSSHKeys(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Vultr", err)

		return catalog
	}

	sort.SliceStable(regions, func(i, j int) bool {
		return u13bText(u13bMap(regions[i])["id"]) < u13bText(u13bMap(regions[j])["id"])
	})
	for _, raw := range regions {
		region := u13bMap(raw)
		id := u13bText(region["id"])
		if id == "" {
			continue
		}
		city, country := u13bText(region["city"]), u13bText(region["country"])
		if city == "" {
			city = id
		}
		if country == "" {
			country = id
		}
		catalog.Regions = append(catalog.Regions, U13bOption{Value: id, Label: city + " · " + country})
	}

	sort.SliceStable(plans, func(i, j int) bool {
		left, _ := u13bNumber(u13bMap(plans[i])["monthly_cost"])
		right, _ := u13bNumber(u13bMap(plans[j])["monthly_cost"])

		return left < right
	})
	for _, raw := range plans {
		plan := u13bMap(raw)
		id := u13bText(plan["id"])
		if id == "" {
			continue
		}
		label := id + " · " + u13bPlain(plan["vcpu_count"]) + " vCPU · "
		if ram, ok := u13bNumber(plan["ram"]); ok {
			label += u13cOneDecimal(ram/1024) + " GB RAM"
		} else {
			label += "? GB RAM"
		}
		label += " · " + u13bPlain(plan["disk"]) + " GB"
		entry := U13cVultrPlan{ID: id, Locations: u13bStrings(plan["locations"])}
		if cost, ok := u13bNumber(plan["monthly_cost"]); ok {
			entry.Price = u13bMoney("$", cost)
			label += " · " + entry.Price + "/mo"
		}
		entry.Label = label
		catalog.Plans = append(catalog.Plans, entry)
	}

	sort.SliceStable(systems, func(i, j int) bool {
		return u13bText(u13bMap(systems[i])["name"]) < u13bText(u13bMap(systems[j])["name"])
	})
	for _, raw := range systems {
		system := u13bMap(raw)
		id, ok := u13bID(system["id"])
		if !ok {
			continue
		}
		catalog.Systems = append(catalog.Systems, U13cVultrSystem{ID: id, Label: u13bText(system["name"])})
	}

	for _, raw := range sshKeys {
		item := u13bMap(raw)
		id := u13bText(item["id"])
		if id == "" {
			continue
		}
		catalog.SSHKeys = append(catalog.SSHKeys, U13bOption{Value: id, Label: u13bText(item["name"])})
	}

	return catalog
}

// u13cOneDecimal is number_format($value, 1).
func u13cOneDecimal(value float64) string {
	return fmt.Sprintf("%.1f", value)
}

// U13cVultrRequest is the order form of App\Livewire\Server\New\ByVultr.
type U13cVultrRequest struct {
	ServerName          *string  `json:"server_name"`
	Region              *string  `json:"region"`
	Plan                *string  `json:"plan"`
	OSID                *int64   `json:"os_id"`
	PrivateKeyID        *int64   `json:"private_key_id"`
	SSHKeyIDs           []string `json:"vultr_ssh_key_ids"`
	EnableIPv6          bool     `json:"enable_ipv6"`
	DisablePublicIPv4   bool     `json:"disable_public_ipv4"`
	CloudInitScript     *string  `json:"cloud_init_script"`
	SaveCloudInitScript bool     `json:"save_cloud_init_script"`
	CloudInitScriptName *string  `json:"cloud_init_script_name"`
	CloudInitScriptID   *int64   `json:"cloud_init_script_id"`
	ScanImages          *string  `json:"scan_images"`
}

func (f *U13cVultrRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.ServerName, rule.Required, rule.Max(253), u13bHostnameRule()).Label("server name"),
		rule.Field(&f.Region, rule.Required).Label("selected region"),
		rule.Field(&f.Plan, rule.Required).Label("selected plan"),
		rule.Field(&f.OSID, rule.Required).Label("selected os id"),
		rule.Field(&f.PrivateKeyID, rule.Required).Label("private key id"),
		rule.Field(&f.CloudInitScript, u13bCloudInitScriptRule()).Label("cloud init script"),
		rule.Field(&f.CloudInitScriptName, rule.Max(255)).Label("cloud init script name"),
	)
}

// U13cVultrStore answers POST /servers/new/vultr/{token_uuid}: order the
// instance, track it, wait briefly for its address, and queue its validation.
func U13cVultrStore(r *web.Request) *web.Response {
	provider, _ := u13bProviderByType("vultr")
	store, failure := u13bStoreSetup(r, provider)
	if failure != nil {
		return failure
	}
	form, err := r.Validate[U13cVultrRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if failure := store.checkKey(form.PrivateKeyID); failure != nil {
		return failure
	}
	if failure := store.checkScript(form.CloudInitScriptID); failure != nil {
		return failure
	}
	if form.DisablePublicIPv4 && !form.EnableIPv6 {
		return web.Invalid("enable_ipv6", "Enable IPv6 when disabling public IPv4.")
	}
	if failure := store.limit(); failure != nil {
		return failure
	}
	if failure := store.saveScript(form.SaveCloudInitScript, form.CloudInitScript, form.CloudInitScriptName); failure != nil {
		return failure
	}
	store.scanImages = u13String(form.ScanImages) == "on"

	vultr := u13bVultr(store.token.Token.Value)
	instance, err := u13cOrderVultrInstance(r.Context(), vultr, store.privateKey, form)
	if err != nil {
		return store.providerFailure(err)
	}
	instanceID := u13bText(instance["id"])
	if instanceID == "" {
		return store.providerFailure(errors.New("Vultr did not return an instance"))
	}

	if failure := store.limit(); failure != nil {
		_ = vultr.DeleteInstance(r.Context(), instanceID)

		return failure
	}
	ip := models.PlaceholderIP
	if address := vultr.GetPublicIP(instance, form.DisablePublicIPv4, form.EnableIPv6); address != nil {
		ip = *address
	}
	server := models.Server{
		Name:                strings.ToLower(strings.TrimSpace(*form.ServerName)),
		IP:                  ip,
		VultrInstanceID:     &instanceID,
		VultrInstanceStatus: u13bOptionalText(instance["status"]),
	}
	if err := store.createServer(&server); err != nil {
		_ = vultr.DeleteInstance(r.Context(), instanceID)

		return web.Fail(fmt.Errorf("track Vultr instance %s of team %d: %w", instanceID, store.teamID, err))
	}

	// An instance that never reports an address keeps the placeholder: the
	// server page backfills it later.
	if ready, waitErr := vultr.WaitForPublicIP(r.Context(), instance, form.DisablePublicIPv4, form.EnableIPv6, 6, u13bProviderWait); waitErr == nil {
		if address := vultr.GetPublicIP(ready, form.DisablePublicIPv4, form.EnableIPv6); address != nil && *address != server.IP {
			values := map[string]any{"ip": *address}
			if status := u13bOptionalText(ready["status"]); status != nil {
				values["vultr_instance_status"] = *status
			}
			if err := models.F14Update(r.Context(), &server, values); err != nil {
				return web.Fail(fmt.Errorf("store the address of server %d: %w", server.ID, err))
			}
		}
	}

	return store.finish(&server)
}

// u13cOrderVultrInstance finds or uploads the Coolify key and creates the
// instance, as ByVultr::createVultrServer does. The key of the account matches
// on its type and key data, not on its comment.
func u13cOrderVultrInstance(ctx context.Context, vultr *cloud.Vultr, key models.PrivateKey, form U13cVultrRequest) (map[string]any, error) {
	publicKey := key.PublicKey()
	existing, err := vultr.GetSSHKeys(ctx)
	if err != nil {
		return nil, err
	}
	sshKeyID := ""
	for _, raw := range existing {
		account := u13bMap(raw)
		if u13cNormalizePublicKey(u13bText(account["ssh_key"])) == u13cNormalizePublicKey(publicKey) {
			sshKeyID = u13bText(account["id"])

			break
		}
	}
	if sshKeyID == "" {
		uploaded, err := vultr.UploadSSHKey(ctx, key.Name, publicKey)
		if err != nil {
			return nil, err
		}
		sshKeyID = u13bText(uploaded["id"])
	}

	name := strings.ToLower(strings.TrimSpace(*form.ServerName))
	params := map[string]any{
		"region":              *form.Region,
		"plan":                *form.Plan,
		"os_id":               *form.OSID,
		"label":               name,
		"hostname":            name,
		"sshkey_id":           u13cUniqueStrings(append([]string{sshKeyID}, form.SSHKeyIDs...)),
		"enable_ipv6":         form.EnableIPv6,
		"disable_public_ipv4": form.DisablePublicIPv4,
	}
	if script := u13String(form.CloudInitScript); script != "" {
		params["user_data"] = script
	}

	return vultr.CreateInstance(ctx, params)
}

// u13cNormalizePublicKey keeps the key type and the key data.
func u13cNormalizePublicKey(publicKey string) string {
	parts := strings.Fields(publicKey)
	if len(parts) > 2 {
		parts = parts[:2]
	}

	return strings.Join(parts, " ")
}

// u13cUniqueStrings removes repeated values and keeps the order.
func u13cUniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			unique = append(unique, value)
		}
	}

	return unique
}
