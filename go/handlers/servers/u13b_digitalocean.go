package servers

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/cloud"
	"app/models"
)

// U13bDigitalOceanCatalog is what the order form needs from the DigitalOcean
// account. It loads after the page renders. Error is the provider failure that
// the page shows instead of the form.
type U13bDigitalOceanCatalog struct {
	Error   string                  `json:"error"`
	Regions []U13bOption            `json:"regions"`
	Sizes   []U13bDigitalOceanSize  `json:"sizes"`
	Images  []U13bDigitalOceanImage `json:"images"`
	SSHKeys []U13bOption            `json:"sshKeys"`
}

// U13bDigitalOceanSize is a droplet size and the regions that sell it.
type U13bDigitalOceanSize struct {
	Slug    string   `json:"slug"`
	Label   string   `json:"label"`
	Price   string   `json:"price"`
	Regions []string `json:"regions"`
}

// U13bDigitalOceanImage is a distribution image and the regions that have it.
type U13bDigitalOceanImage struct {
	Value   string   `json:"value"`
	Label   string   `json:"label"`
	Regions []string `json:"regions"`
}

// u13bLoadDigitalOceanCatalog reads the account of a token. A failed call
// becomes the error of the catalog.
func u13bLoadDigitalOceanCatalog(ctx context.Context, token string) U13bDigitalOceanCatalog {
	catalog := U13bDigitalOceanCatalog{
		Regions: []U13bOption{},
		Sizes:   []U13bDigitalOceanSize{},
		Images:  []U13bDigitalOceanImage{},
		SSHKeys: []U13bOption{},
	}
	digitalOcean := u13bDigitalOcean(token)

	regions, err := digitalOcean.GetRegions(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("DigitalOcean", err)

		return catalog
	}
	sizes, err := digitalOcean.GetSizes(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("DigitalOcean", err)

		return catalog
	}
	images, err := digitalOcean.GetImages(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("DigitalOcean", err)

		return catalog
	}
	sshKeys, err := digitalOcean.GetSSHKeys(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("DigitalOcean", err)

		return catalog
	}

	for _, raw := range regions {
		region := u13bMap(raw)
		slug := u13bText(region["slug"])
		if slug == "" {
			continue
		}
		label := u13bText(region["name"])
		if label == "" {
			label = slug
		}
		catalog.Regions = append(catalog.Regions, U13bOption{Value: slug, Label: label})
	}

	for _, raw := range sizes {
		size := u13bMap(raw)
		slug := u13bText(size["slug"])
		if slug == "" {
			continue
		}
		label := slug + " · " + u13bPlain(size["memory"]) + " MB RAM · " + u13bPlain(size["vcpus"]) + " vCPU"
		if _, ok := u13bNumber(size["disk"]); ok {
			label += " · " + u13bPlain(size["disk"]) + " GB"
		}
		entry := U13bDigitalOceanSize{Slug: slug, Regions: u13bStrings(size["regions"])}
		if price, ok := u13bNumber(size["price_monthly"]); ok {
			entry.Price = u13bMoney("$", price)
			label += " · " + entry.Price + "/mo"
		}
		entry.Label = label
		catalog.Sizes = append(catalog.Sizes, entry)
	}

	type sortable struct {
		key   string
		image U13bDigitalOceanImage
	}
	sorted := make([]sortable, 0, len(images))
	for _, raw := range images {
		image := u13bMap(raw)
		value := u13bText(image["slug"])
		if value == "" {
			if id, ok := u13bID(image["id"]); ok {
				value = strconv.FormatInt(id, 10)
			}
		}
		if value == "" {
			continue
		}
		name := u13bText(image["name"])
		if name == "" {
			name = value
		}
		distribution := u13bText(image["distribution"])
		sorted = append(sorted, sortable{
			key: distribution + " " + name,
			image: U13bDigitalOceanImage{
				Value:   value,
				Label:   strings.TrimSpace(distribution + " " + name),
				Regions: u13bStrings(image["regions"]),
			},
		})
	}
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].key < sorted[j].key })
	for _, entry := range sorted {
		catalog.Images = append(catalog.Images, entry.image)
	}

	catalog.SSHKeys = u13bAccountItems(sshKeys, func(item map[string]any) string {
		if name := u13bText(item["name"]); name != "" {
			return name
		}

		return u13bText(item["fingerprint"])
	})

	return catalog
}

// u13bStrings reads a JSON list of strings.
func u13bStrings(value any) []string {
	items := []string{}
	for _, raw := range u13bList(value) {
		if text, ok := raw.(string); ok {
			items = append(items, text)
		}
	}

	return items
}

// U13bDigitalOceanRequest is the order form of
// App\Livewire\Server\New\ByDigitalOcean.
type U13bDigitalOceanRequest struct {
	ServerName          *string `json:"server_name"`
	Region              *string `json:"region"`
	Size                *string `json:"size"`
	Image               *string `json:"image"`
	PrivateKeyID        *int64  `json:"private_key_id"`
	SSHKeyIDs           []int64 `json:"digitalocean_ssh_key_ids"`
	EnableIPv6          bool    `json:"enable_ipv6"`
	Monitoring          bool    `json:"monitoring"`
	CloudInitScript     *string `json:"cloud_init_script"`
	SaveCloudInitScript bool    `json:"save_cloud_init_script"`
	CloudInitScriptName *string `json:"cloud_init_script_name"`
	CloudInitScriptID   *int64  `json:"cloud_init_script_id"`
	ScanImages          *string `json:"scan_images"`
}

func (f *U13bDigitalOceanRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.ServerName, rule.Required, rule.Max(253), u13bHostnameRule()).Label("server name"),
		rule.Field(&f.Region, rule.Required).Label("selected region"),
		rule.Field(&f.Size, rule.Required).Label("selected size"),
		rule.Field(&f.Image, rule.Required).Label("selected image"),
		rule.Field(&f.PrivateKeyID, rule.Required).Label("private key id"),
		rule.Field(&f.CloudInitScript, u13bCloudInitScriptRule()).Label("cloud init script"),
		rule.Field(&f.CloudInitScriptName, rule.Max(255)).Label("cloud init script name"),
	)
}

// u13bProviderWait is the pause between two reads of an instance that has no
// public address yet.
var u13bProviderWait = time.Second

// U13bDigitalOceanStore answers POST /servers/new/digital-ocean/{token_uuid}:
// order the droplet, track it, wait for its address, and queue its validation.
func U13bDigitalOceanStore(r *web.Request) *web.Response {
	provider, _ := u13bProviderByType("digital-ocean")
	store, failure := u13bStoreSetup(r, provider)
	if failure != nil {
		return failure
	}
	form, err := r.Validate[U13bDigitalOceanRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if failure := store.checkKey(form.PrivateKeyID); failure != nil {
		return failure
	}
	if failure := store.checkScript(form.CloudInitScriptID); failure != nil {
		return failure
	}
	if failure := store.limit(); failure != nil {
		return failure
	}
	if failure := store.saveScript(form.SaveCloudInitScript, form.CloudInitScript, form.CloudInitScriptName); failure != nil {
		return failure
	}
	store.scanImages = u13String(form.ScanImages) == "on"

	digitalOcean := u13bDigitalOcean(store.token.Token.Value)
	droplet, err := u13bOrderDroplet(r.Context(), digitalOcean, store.privateKey, form)
	if err != nil {
		return store.providerFailure(err)
	}
	dropletID, _ := u13bID(droplet["id"])

	if failure := store.limit(); failure != nil {
		_ = digitalOcean.DeleteDroplet(r.Context(), dropletID)

		return failure
	}
	server := models.Server{
		Name:                      strings.ToLower(strings.TrimSpace(*form.ServerName)),
		IP:                        models.PlaceholderIP,
		DigitaloceanDropletID:     &dropletID,
		DigitaloceanDropletStatus: u13bOptionalText(droplet["status"]),
	}
	if err := store.createServer(&server); err != nil {
		_ = digitalOcean.DeleteDroplet(r.Context(), dropletID)

		return web.Fail(fmt.Errorf("track droplet %d of team %d: %w", dropletID, store.teamID, err))
	}

	// A droplet that never reports an address keeps the placeholder: the server
	// page backfills it later.
	if ready, waitErr := digitalOcean.WaitForPublicIP(r.Context(), droplet, true, form.EnableIPv6, 30, u13bProviderWait); waitErr == nil {
		if address := digitalOcean.GetPublicIPAddress(ready, true, form.EnableIPv6); address != nil {
			values := map[string]any{"ip": *address}
			if status := u13bOptionalText(ready["status"]); status != nil {
				values["digitalocean_droplet_status"] = *status
			}
			if err := models.F14Update(r.Context(), &server, values); err != nil {
				return web.Fail(fmt.Errorf("store the address of server %d: %w", server.ID, err))
			}
		}
	}

	return store.finish(&server)
}

// u13bOrderDroplet finds or uploads the Coolify key and creates the droplet, as
// ByDigitalOcean::createDigitalOceanDroplet does.
func u13bOrderDroplet(ctx context.Context, digitalOcean *cloud.DigitalOcean, key models.PrivateKey, form U13bDigitalOceanRequest) (map[string]any, error) {
	md5Fingerprint := ""
	if key.PrivateKey != nil {
		if fingerprint, err := models.GenerateMD5Fingerprint(key.PrivateKey.Value); err == nil {
			md5Fingerprint = fingerprint
		}
	}

	existing, err := digitalOcean.GetSSHKeys(ctx)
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
		uploaded, err := digitalOcean.UploadSSHKey(ctx, key.Name, key.PublicKey())
		if err != nil {
			return nil, err
		}
		sshKeyID, _ = u13bID(uploaded["id"])
	}

	var image any = *form.Image
	if id, err := strconv.ParseInt(*form.Image, 10, 64); err == nil {
		image = id
	}
	params := map[string]any{
		"name":       strings.ToLower(strings.TrimSpace(*form.ServerName)),
		"region":     *form.Region,
		"size":       *form.Size,
		"image":      image,
		"ssh_keys":   u13bUniqueIDs(append([]int64{sshKeyID}, form.SSHKeyIDs...)),
		"ipv6":       form.EnableIPv6,
		"monitoring": form.Monitoring,
	}
	if script := u13String(form.CloudInitScript); script != "" {
		params["user_data"] = script
	}

	return digitalOcean.CreateDroplet(ctx, params)
}
