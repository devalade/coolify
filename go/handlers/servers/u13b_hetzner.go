package servers

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/cloud"
	"app/models"
)

// U13bHetznerCatalog is what the order form needs from the Hetzner account. It
// loads after the page renders, as wire:init="loadHetznerData" does. Error is
// the provider failure that the page shows instead of the form.
type U13bHetznerCatalog struct {
	Error       string                `json:"error"`
	Locations   []U13bHetznerLocation `json:"locations"`
	ServerTypes []U13bHetznerType     `json:"serverTypes"`
	Images      []U13bHetznerImage    `json:"images"`
	SSHKeys     []U13bOption          `json:"sshKeys"`
	Firewalls   []U13bOption          `json:"firewalls"`
	Networks    []U13bHetznerNetwork  `json:"networks"`
}

// U13bHetznerLocation is a location, with the network zone that decides which
// private networks can attach.
type U13bHetznerLocation struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	NetworkZone string `json:"networkZone"`
}

// U13bHetznerType is an orderable server type, with its stock per location.
type U13bHetznerType struct {
	Name         string                 `json:"name"`
	Label        string                 `json:"label"`
	Architecture string                 `json:"architecture"`
	Price        string                 `json:"price"`
	BackupPrice  string                 `json:"backupPrice"`
	Locations    []U13bHetznerTypeStock `json:"locations"`
}

// U13bHetznerTypeStock is the stock of a server type in one location.
type U13bHetznerTypeStock struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
}

// U13bHetznerImage is a system image.
type U13bHetznerImage struct {
	ID           int64  `json:"id"`
	Label        string `json:"label"`
	Architecture string `json:"architecture"`
}

// U13bHetznerNetwork is a private network that a server can attach to, with
// the network zones of its cloud and server subnets.
type U13bHetznerNetwork struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	IPRange string   `json:"ipRange"`
	Zones   []string `json:"zones"`
}

// u13bLoadHetznerCatalog reads the account of a token. A failed call becomes
// the error of the catalog.
func u13bLoadHetznerCatalog(ctx context.Context, token string) U13bHetznerCatalog {
	catalog := U13bHetznerCatalog{
		Locations:   []U13bHetznerLocation{},
		ServerTypes: []U13bHetznerType{},
		Images:      []U13bHetznerImage{},
		SSHKeys:     []U13bOption{},
		Firewalls:   []U13bOption{},
		Networks:    []U13bHetznerNetwork{},
	}
	hetzner := u13bHetzner(token)

	locations, err := hetzner.GetLocations(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Hetzner", err)

		return catalog
	}
	serverTypes, err := hetzner.GetServerTypes(ctx, nil, true)
	if err != nil {
		catalog.Error = u13bProviderMessage("Hetzner", err)

		return catalog
	}
	images, err := hetzner.GetImages(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Hetzner", err)

		return catalog
	}
	sshKeys, err := hetzner.GetSSHKeys(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Hetzner", err)

		return catalog
	}
	firewalls, err := hetzner.GetFirewalls(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Hetzner", err)

		return catalog
	}
	networks, err := hetzner.GetNetworks(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Hetzner", err)

		return catalog
	}

	for _, raw := range locations {
		location := u13bMap(raw)
		name := u13bText(location["name"])
		if name == "" {
			continue
		}
		catalog.Locations = append(catalog.Locations, U13bHetznerLocation{
			Name:        name,
			Label:       u13bText(location["city"]) + " · " + u13bText(location["country"]),
			NetworkZone: u13bText(location["network_zone"]),
		})
	}

	for _, raw := range serverTypes {
		if serverType, ok := u13bHetznerType(u13bMap(raw)); ok {
			catalog.ServerTypes = append(catalog.ServerTypes, serverType)
		}
	}

	sort.SliceStable(images, func(i, j int) bool {
		return u13bText(u13bMap(images[i])["name"]) < u13bText(u13bMap(images[j])["name"])
	})
	for _, raw := range images {
		image := u13bMap(raw)
		if u13bText(image["type"]) != "system" {
			continue
		}
		if deprecated, _ := image["deprecated"].(bool); deprecated {
			continue
		}
		id, ok := u13bID(image["id"])
		if !ok {
			continue
		}
		label := u13bText(image["description"])
		if label == "" {
			label = u13bText(image["name"])
		}
		architecture := u13bText(image["architecture"])
		if architecture != "" {
			label += " · " + architecture
		}
		catalog.Images = append(catalog.Images, U13bHetznerImage{ID: id, Label: label, Architecture: architecture})
	}

	catalog.SSHKeys = u13bAccountItems(sshKeys, func(item map[string]any) string { return u13bText(item["name"]) })

	catalog.Firewalls = u13bAccountItems(firewalls, func(item map[string]any) string { return u13bText(item["name"]) })
	sort.SliceStable(catalog.Firewalls, func(i, j int) bool { return catalog.Firewalls[i].Label < catalog.Firewalls[j].Label })

	for _, raw := range networks {
		network := u13bMap(raw)
		id, ok := u13bID(network["id"])
		if !ok {
			continue
		}
		zones := []string{}
		for _, rawSubnet := range u13bList(network["subnets"]) {
			subnet := u13bMap(rawSubnet)
			if kind := u13bText(subnet["type"]); kind == "cloud" || kind == "server" {
				zones = append(zones, u13bText(subnet["network_zone"]))
			}
		}
		if len(zones) == 0 {
			continue
		}
		catalog.Networks = append(catalog.Networks, U13bHetznerNetwork{
			ID:      id,
			Name:    u13bText(network["name"]),
			IPRange: u13bText(network["ip_range"]),
			Zones:   zones,
		})
	}
	sort.SliceStable(catalog.Networks, func(i, j int) bool { return catalog.Networks[i].Name < catalog.Networks[j].Name })

	return catalog
}

// u13bHetznerType reads a server type of the account. A type that no location
// sells is left out.
func u13bHetznerType(serverType map[string]any) (U13bHetznerType, bool) {
	name := u13bText(serverType["name"])
	locations := []U13bHetznerTypeStock{}
	for _, raw := range u13bList(serverType["locations"]) {
		location := u13bMap(raw)
		available := true
		if value, present := location["available"].(bool); present {
			available = value
		}
		locations = append(locations, U13bHetznerTypeStock{Name: u13bText(location["name"]), Available: available})
	}
	if name == "" || len(locations) == 0 {
		return U13bHetznerType{}, false
	}

	label := u13bText(serverType["description"])
	if label == "" {
		label = name
	}
	label += " · " + u13bPlain(serverType["cores"]) + " vCPU · " + u13bPlain(serverType["memory"]) + " GB RAM · " + u13bPlain(serverType["disk"]) + " GB"

	result := U13bHetznerType{Name: name, Architecture: u13bText(serverType["architecture"]), Locations: locations}
	prices := u13bList(serverType["prices"])
	if len(prices) > 0 {
		if price, ok := u13bNumber(u13bMap(u13bMap(prices[0])["price_monthly"])["gross"]); ok {
			result.Price = u13bMoney("€", price)
			result.BackupPrice = u13bMoney("€", price*0.2)
			if price != 0 {
				label += " · " + result.Price + "/mo"
			}
		}
	}
	result.Label = label

	return result, true
}

// U13bHetznerRequest is the order form of App\Livewire\Server\New\ByHetzner.
type U13bHetznerRequest struct {
	ServerName          *string `json:"server_name"`
	Location            *string `json:"location"`
	ServerType          *string `json:"server_type"`
	Image               *int64  `json:"image"`
	PrivateKeyID        *int64  `json:"private_key_id"`
	SSHKeyIDs           []int64 `json:"hetzner_ssh_key_ids"`
	FirewallIDs         []int64 `json:"hetzner_firewall_ids"`
	NetworkIDs          []int64 `json:"hetzner_network_ids"`
	EnableIPv4          bool    `json:"enable_ipv4"`
	EnableIPv6          bool    `json:"enable_ipv6"`
	EnableBackups       bool    `json:"enable_backups"`
	CloudInitScript     *string `json:"cloud_init_script"`
	SaveCloudInitScript bool    `json:"save_cloud_init_script"`
	CloudInitScriptName *string `json:"cloud_init_script_name"`
	CloudInitScriptID   *int64  `json:"cloud_init_script_id"`
	ScanImages          *string `json:"scan_images"`
}

func (f *U13bHetznerRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.ServerName, rule.Required, rule.Max(253), u13bHostnameRule()).Label("server name"),
		rule.Field(&f.Location, rule.Required).Label("selected location"),
		rule.Field(&f.ServerType, rule.Required).Label("selected server type"),
		rule.Field(&f.Image, rule.Required).Label("selected image"),
		rule.Field(&f.PrivateKeyID, rule.Required).Label("private key id"),
		rule.Field(&f.CloudInitScript, u13bCloudInitScriptRule()).Label("cloud init script"),
		rule.Field(&f.CloudInitScriptName, rule.Max(255)).Label("cloud init script name"),
	)
}

// U13bHetznerStore answers POST /servers/new/hetzner/{token_uuid}: order the
// server at Hetzner, track it, and queue its validation.
func U13bHetznerStore(r *web.Request) *web.Response {
	provider, _ := u13bProviderByType("hetzner")
	store, failure := u13bStoreSetup(r, provider)
	if failure != nil {
		return failure
	}
	form, err := r.Validate[U13bHetznerRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if failure := store.checkKey(form.PrivateKeyID); failure != nil {
		return failure
	}
	if failure := store.checkScript(form.CloudInitScriptID); failure != nil {
		return failure
	}

	hetzner := u13bHetzner(store.token.Token.Value)
	serverTypes, err := hetzner.GetServerTypes(r.Context(), nil, true)
	if err != nil {
		return store.providerFailure(err)
	}
	for _, raw := range serverTypes {
		serverType := u13bMap(raw)
		if u13bText(serverType["name"]) != *form.ServerType {
			continue
		}
		for _, rawLocation := range u13bList(serverType["locations"]) {
			location := u13bMap(rawLocation)
			if u13bText(location["name"]) == *form.Location && location["available"] == false {
				return web.Invalid("server_type", "This server type is out of stock in the selected location. Select a different server type or location.")
			}
		}
	}

	if !form.EnableIPv4 && !form.EnableIPv6 {
		var invalid validation.Errors
		invalid.Add("enable_ipv4", "Enable at least one public IP protocol.")
		invalid.Add("enable_ipv6", "Enable at least one public IP protocol.")

		return web.InvalidErrors(invalid)
	}

	if failure := store.limit(); failure != nil {
		return failure
	}
	if failure := store.saveScript(form.SaveCloudInitScript, form.CloudInitScript, form.CloudInitScriptName); failure != nil {
		return failure
	}
	store.scanImages = u13String(form.ScanImages) == "on"

	hetznerServer, err := u13bOrderHetznerServer(r.Context(), hetzner, store.privateKey, form)
	if err != nil {
		return store.providerFailure(err)
	}
	hetznerID, _ := u13bID(hetznerServer["id"])
	untracked := func() {
		if hetznerID != 0 {
			_ = hetzner.DeleteServer(r.Context(), hetznerID)
		}
	}

	ip := models.PlaceholderIP
	publicNet := u13bMap(hetznerServer["public_net"])
	if address := u13bText(u13bMap(publicNet["ipv4"])["ip"]); form.EnableIPv4 && address != "" {
		ip = address
	} else if network := u13bText(u13bMap(publicNet["ipv6"])["ip"]); form.EnableIPv6 && network != "" {
		if address := cloud.HetznerIPv6Address(&network); address != nil {
			ip = *address
		}
	}

	if failure := store.limit(); failure != nil {
		untracked()

		return failure
	}

	status := u13bOptionalText(hetznerServer["status"])
	server := models.Server{
		Name:                strings.TrimSpace(*form.ServerName),
		IP:                  ip,
		HetznerServerID:     &hetznerID,
		HetznerServerStatus: status,
	}
	if err := store.createServer(&server); err != nil {
		untracked()

		return web.Fail(fmt.Errorf("track Hetzner server %d of team %d: %w", hetznerID, store.teamID, err))
	}

	if form.EnableBackups {
		// A backup that could not be enabled leaves the server as created.
		_, _ = hetzner.EnableServerBackup(r.Context(), hetznerID)
	}

	return store.finish(&server)
}

// u13bOrderHetznerServer uploads the Coolify key when the account lacks it and
// creates the server, as ByHetzner::createHetznerServer does.
func u13bOrderHetznerServer(ctx context.Context, hetzner *cloud.Hetzner, key models.PrivateKey, form U13bHetznerRequest) (map[string]any, error) {
	md5Fingerprint := ""
	if key.PrivateKey != nil {
		if fingerprint, err := models.GenerateMD5Fingerprint(key.PrivateKey.Value); err == nil {
			md5Fingerprint = fingerprint
		}
	}

	existing, err := hetzner.GetSSHKeys(ctx)
	if err != nil {
		return nil, err
	}
	var sshKeyID int64
	for _, raw := range existing {
		account := u13bMap(raw)
		if md5Fingerprint != "" && u13bText(account["fingerprint"]) == md5Fingerprint {
			sshKeyID, _ = u13bID(account["id"])

			break
		}
	}
	if sshKeyID == 0 {
		uploaded, err := hetzner.UploadSSHKey(ctx, key.Name, key.PublicKey())
		if err != nil {
			return nil, err
		}
		sshKeyID, _ = u13bID(uploaded["id"])
	}

	params := map[string]any{
		"name":               strings.ToLower(strings.TrimSpace(*form.ServerName)),
		"server_type":        *form.ServerType,
		"image":              *form.Image,
		"location":           *form.Location,
		"start_after_create": true,
		"ssh_keys":           u13bUniqueIDs(append([]int64{sshKeyID}, form.SSHKeyIDs...)),
		"public_net": map[string]any{
			"enable_ipv4": form.EnableIPv4,
			"enable_ipv6": form.EnableIPv6,
		},
	}
	if firewallIDs := u13bUniqueIDs(form.FirewallIDs); len(firewallIDs) > 0 {
		firewalls := make([]any, 0, len(firewallIDs))
		for _, id := range firewallIDs {
			firewalls = append(firewalls, map[string]any{"firewall": id})
		}
		params["firewalls"] = firewalls
	}
	if networkIDs := u13bUniqueIDs(form.NetworkIDs); len(networkIDs) > 0 {
		params["networks"] = networkIDs
	}
	if script := u13String(form.CloudInitScript); script != "" {
		params["user_data"] = script
	}

	return hetzner.CreateServer(ctx, params)
}

// u13bUniqueIDs removes repeated ids and keeps the order.
func u13bUniqueIDs(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	unique := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}

	return unique
}

// u13bOptionalText reads a provider status.
func u13bOptionalText(value any) *string {
	text, ok := value.(string)
	if !ok || text == "" {
		return nil
	}

	return &text
}
