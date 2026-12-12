package servers

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/cloud"
	"app/models"
)

// U13cHostingerCatalog is what the order form needs from the Hostinger
// account. It loads after the page renders, as wire:init="loadHostingerData"
// does. Error is the provider failure that the page shows instead of the form.
// The public keys and post-install scripts are optional: a token that cannot
// read them still gets the form.
type U13cHostingerCatalog struct {
	Error        string                  `json:"error"`
	DataCenters  []U13bOption            `json:"dataCenters"`
	OSTemplates  []U13cHostingerTemplate `json:"osTemplates"`
	AppTemplates []U13cHostingerTemplate `json:"appTemplates"`
	Prices       []U13bOption            `json:"prices"`
	PublicKeys   []U13bOption            `json:"publicKeys"`
	Scripts      []U13bOption            `json:"scripts"`
	// DefaultTemplateID is Ubuntu 24.04 LTS when the account lists it.
	DefaultTemplateID *int64 `json:"defaultTemplateId"`
}

// U13cHostingerTemplate is an operating system template.
type U13cHostingerTemplate struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

// u13cLoadHostingerCatalog reads the account of a token. A failed call becomes
// the error of the catalog, except the optional lists.
func u13cLoadHostingerCatalog(ctx context.Context, token string) U13cHostingerCatalog {
	catalog := U13cHostingerCatalog{
		DataCenters:  []U13bOption{},
		OSTemplates:  []U13cHostingerTemplate{},
		AppTemplates: []U13cHostingerTemplate{},
		Prices:       []U13bOption{},
		PublicKeys:   []U13bOption{},
		Scripts:      []U13bOption{},
	}
	hostinger := u13bHostinger(token)

	dataCenters, err := hostinger.GetDataCenters(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Hostinger", err)

		return catalog
	}
	templates, err := hostinger.GetTemplates(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Hostinger", err)

		return catalog
	}
	items, err := hostinger.GetCatalogItems(ctx)
	if err != nil {
		catalog.Error = u13bProviderMessage("Hostinger", err)

		return catalog
	}
	if publicKeys, err := hostinger.GetPublicKeys(ctx); err == nil {
		for _, raw := range publicKeys {
			item := u13bMap(raw)
			if _, ok := u13bID(item["id"]); ok {
				catalog.PublicKeys = append(catalog.PublicKeys, U13bOption{Value: u13bPlain(item["id"]), Label: u13bText(item["name"])})
			}
		}
	}
	if scripts, err := hostinger.GetPostInstallScripts(ctx); err == nil {
		for _, raw := range scripts {
			item := u13bMap(raw)
			if _, ok := u13bID(item["id"]); ok {
				catalog.Scripts = append(catalog.Scripts, U13bOption{Value: u13bPlain(item["id"]), Label: u13bText(item["name"])})
			}
		}
	}

	for _, raw := range dataCenters {
		dataCenter := u13bMap(raw)
		if _, ok := u13bID(dataCenter["id"]); !ok {
			continue
		}
		label := u13bText(dataCenter["city"])
		if label == "" {
			label = u13bText(dataCenter["name"])
		}
		if label == "" {
			label = u13bPlain(dataCenter["id"])
		}
		if location := u13bText(dataCenter["location"]); location != "" {
			label += " · " + strings.ToUpper(location)
		}
		catalog.DataCenters = append(catalog.DataCenters, U13bOption{Value: u13bPlain(dataCenter["id"]), Label: label})
	}

	sort.SliceStable(templates, func(i, j int) bool {
		return u13bText(u13bMap(templates[i])["name"]) < u13bText(u13bMap(templates[j])["name"])
	})
	for _, raw := range templates {
		template := u13bMap(raw)
		id, ok := u13bID(template["id"])
		if !ok {
			continue
		}
		name := u13bText(template["name"])
		label := name
		if label == "" {
			label = u13bText(template["description"])
		}
		if label == "" {
			label = strconv.FormatInt(id, 10)
		}
		entry := U13cHostingerTemplate{ID: id, Label: label}
		// A template that also installs an application or a control panel.
		if strings.Contains(name, " with ") {
			catalog.AppTemplates = append(catalog.AppTemplates, entry)

			continue
		}
		catalog.OSTemplates = append(catalog.OSTemplates, entry)
		if name == "Ubuntu 24.04 LTS" && catalog.DefaultTemplateID == nil {
			catalog.DefaultTemplateID = &id
		}
	}

	catalog.Prices = u13cHostingerPrices(items)

	return catalog
}

var hostingerKVMPlanID = regexp.MustCompile(`-vps-kvm(\d+)$`)

// u13cHostingerPrices lists every price of every plan, the small plans first
// and the short billing periods first.
func u13cHostingerPrices(items []any) []U13bOption {
	type priced struct {
		size   int
		months float64
		option U13bOption
	}
	prices := []priced{}
	for _, raw := range items {
		item := u13bMap(raw)
		size := 0
		if match := hostingerKVMPlanID.FindStringSubmatch(u13bText(item["id"])); match != nil {
			size, _ = strconv.Atoi(match[1])
		} else if cpus, ok := u13bNumber(u13bMap(item["metadata"])["cpus"]); ok {
			size = int(cpus)
		}
		planName := u13bText(item["name"])
		if planName == "" {
			planName = u13bText(item["id"])
		}
		if planName == "" {
			planName = "VPS"
		}
		for _, rawPrice := range u13bList(item["prices"]) {
			price := u13bMap(rawPrice)
			id := u13bText(price["id"])
			if id == "" {
				continue
			}
			prices = append(prices, priced{
				size:   size,
				months: u13cPeriodInMonths(price),
				option: U13bOption{Value: id, Label: u13cHostingerPriceLabel(planName, price)},
			})
		}
	}
	sort.SliceStable(prices, func(i, j int) bool {
		if prices[i].size != prices[j].size {
			return prices[i].size < prices[j].size
		}

		return prices[i].months < prices[j].months
	})
	options := make([]U13bOption, 0, len(prices))
	for _, entry := range prices {
		options = append(options, entry.option)
	}

	return options
}

func u13cPeriodInMonths(price map[string]any) float64 {
	period, _ := u13bNumber(price["period"])
	switch u13cPeriodUnit(price) {
	case "day":
		return period / 30
	case "week":
		return period * 7 / 30
	case "year":
		return period * 12
	case "none":
		return 1 << 62
	default:
		return period
	}
}

func u13cPeriodUnit(price map[string]any) string {
	if unit := u13bText(price["period_unit"]); unit != "" {
		return unit
	}

	return "month"
}

// u13cHostingerPriceLabel is ByHostinger::priceLabel. Prices are in cents.
func u13cHostingerPriceLabel(planName string, price map[string]any) string {
	currency := strings.ToUpper(u13bText(price["currency"]))
	if currency == "" {
		currency = "USD"
	}
	renewal, hasRenewal := u13bNumber(price["price"])
	first, hasFirst := u13bNumber(price["first_period_price"])
	if !hasFirst {
		first = renewal
	}
	if !hasRenewal {
		renewal = first
	}
	period := 1
	if value, ok := u13bNumber(price["period"]); ok {
		period = int(value)
	}
	unit := u13cPeriodUnit(price)
	if period != 1 {
		unit += "s"
	}

	return fmt.Sprintf("%s — %s %.2f for %d %s, then %s %.2f", planName, currency, float64(int64(first))/100, period, unit, currency, float64(int64(renewal))/100)
}

// U13cHostingerRequest is the order form of
// App\Livewire\Server\New\ByHostinger.
type U13cHostingerRequest struct {
	ServerName          *string `json:"server_name"`
	DataCenterID        *int64  `json:"data_center_id"`
	TemplateID          *int64  `json:"template_id"`
	PriceID             *string `json:"price_id"`
	PrivateKeyID        *int64  `json:"private_key_id"`
	EnableBackups       bool    `json:"enable_backups"`
	PublicKeyIDs        []int64 `json:"hostinger_public_key_ids"`
	PostInstallScriptID *int64  `json:"post_install_script_id"`
	ScanImages          *string `json:"scan_images"`
}

func (f *U13cHostingerRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.ServerName, rule.Required, rule.Max(253), u13bHostnameRule()).Label("server name"),
		rule.Field(&f.DataCenterID, rule.Required).Label("selected data center id"),
		rule.Field(&f.TemplateID, rule.Required).Label("selected template id"),
		rule.Field(&f.PriceID, rule.Required).Label("selected price id"),
		rule.Field(&f.PrivateKeyID, rule.Required).Label("private key id"),
	)
}

// U13cHostingerStore answers POST /servers/new/hostinger/{token_uuid}: buy the
// VPS, track it, attach the account keys, wait briefly for its address, and
// queue its validation.
func U13cHostingerStore(r *web.Request) *web.Response {
	provider, _ := u13bProviderByType("hostinger")
	store, failure := u13bStoreSetup(r, provider)
	if failure != nil {
		return failure
	}
	form, err := r.Validate[U13cHostingerRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if failure := store.checkKey(form.PrivateKeyID); failure != nil {
		return failure
	}
	if failure := store.limit(); failure != nil {
		return failure
	}
	store.scanImages = u13String(form.ScanImages) == "on"

	hostinger := u13bHostinger(store.token.Token.Value)
	if failure := u13cCheckHostingerSelections(r, store, hostinger, form); failure != nil {
		return failure
	}

	name := strings.ToLower(strings.TrimSpace(*form.ServerName))
	setup := map[string]any{
		"data_center_id": *form.DataCenterID,
		"template_id":    *form.TemplateID,
		"hostname":       name,
		"enable_backups": form.EnableBackups,
		"public_key": map[string]any{
			"name": store.privateKey.Name,
			"key":  store.privateKey.PublicKey(),
		},
	}
	if form.PostInstallScriptID != nil && *form.PostInstallScriptID != 0 {
		setup["post_install_script_id"] = *form.PostInstallScriptID
	}
	virtualMachine, err := hostinger.PurchaseVirtualMachine(r.Context(), map[string]any{
		"item_id": *form.PriceID,
		"setup":   setup,
	})
	if err != nil {
		return store.providerFailure(err)
	}
	machineID, _ := u13bID(virtualMachine["id"])

	server := models.Server{
		Name:                          name,
		IP:                            models.PlaceholderIP,
		HostingerVirtualMachineID:     &machineID,
		HostingerVirtualMachineStatus: u13bOptionalText(virtualMachine["state"]),
	}
	if err := store.createServer(&server); err != nil {
		slog.ErrorContext(r.Context(), "Hostinger VPS was purchased but could not be saved in Coolify",
			"team_id", store.teamID, "hostinger_virtual_machine_id", machineID, "error", err)
		u13FlashToast(r, "error", fmt.Sprintf("Hostinger VPS %d was purchased but could not be saved in Coolify. Manage it in hPanel.", machineID))

		return web.Back()
	}

	// A failure here is not fatal: the server page backfills the address.
	if err := u13cSettleHostingerAddress(r.Context(), hostinger, &server, virtualMachine, form.PublicKeyIDs); err != nil {
		slog.WarnContext(r.Context(), "Hostinger VPS address was not read after the purchase",
			"hostinger_virtual_machine_id", machineID, "error", err)
	}

	return store.finish(&server)
}

// u13cSettleHostingerAddress attaches the account keys, waits for the address
// of the VPS and stores it on the server.
func u13cSettleHostingerAddress(ctx context.Context, hostinger *cloud.Hostinger, server *models.Server, virtualMachine map[string]any, publicKeyIDs []int64) error {
	machineID, _ := u13bID(virtualMachine["id"])
	if len(publicKeyIDs) > 0 {
		if _, err := hostinger.AttachPublicKeys(ctx, machineID, publicKeyIDs); err != nil {
			return err
		}
	}
	ready, err := hostinger.WaitForPublicIP(ctx, virtualMachine, 10, u13bProviderWait)
	if err != nil {
		return err
	}
	address := hostinger.GetPublicIPAddress(ready)
	if address == nil {
		return nil
	}
	values := map[string]any{"ip": *address}
	if state := u13bOptionalText(ready["state"]); state != nil {
		values["hostinger_virtual_machine_status"] = *state
	}

	return models.F14Update(ctx, server, values)
}

// u13cCheckHostingerSelections confirms against the account that the plan, data
// center, template, keys and script of the form still exist, as
// ByHostinger::providerSelectionsAreValid does.
func u13cCheckHostingerSelections(r *web.Request, store *u13bStoreContext, hostinger *cloud.Hostinger, form U13cHostingerRequest) *web.Response {
	ctx := r.Context()

	items, err := hostinger.GetCatalogItems(ctx)
	if err != nil {
		return store.providerFailure(err)
	}
	dataCenters, err := hostinger.GetDataCenters(ctx)
	if err != nil {
		return store.providerFailure(err)
	}
	templates, err := hostinger.GetTemplates(ctx)
	if err != nil {
		return store.providerFailure(err)
	}
	var publicKeys, scripts []any
	if len(form.PublicKeyIDs) > 0 {
		if publicKeys, err = hostinger.GetPublicKeys(ctx); err != nil {
			return store.providerFailure(err)
		}
	}
	scriptChosen := form.PostInstallScriptID != nil && *form.PostInstallScriptID != 0
	if scriptChosen {
		if scripts, err = hostinger.GetPostInstallScripts(ctx); err != nil {
			return store.providerFailure(err)
		}
	}

	var invalid validation.Errors
	priceFound := false
	for _, raw := range items {
		for _, rawPrice := range u13bList(u13bMap(raw)["prices"]) {
			if u13bText(u13bMap(rawPrice)["id"]) == *form.PriceID {
				priceFound = true
			}
		}
	}
	if !priceFound {
		invalid.Add("price_id", "The selected Hostinger plan or billing period is no longer available.")
	}
	if !u13cHasID(dataCenters, *form.DataCenterID) {
		invalid.Add("data_center_id", "The selected Hostinger data center is no longer available.")
	}
	if !u13cHasID(templates, *form.TemplateID) {
		invalid.Add("template_id", "The selected Hostinger operating system is no longer available.")
	}
	for _, id := range form.PublicKeyIDs {
		if !u13cHasID(publicKeys, id) {
			invalid.Add("hostinger_public_key_ids", "One or more selected Hostinger SSH keys are no longer available.")

			break
		}
	}
	if scriptChosen && !u13cHasID(scripts, *form.PostInstallScriptID) {
		invalid.Add("post_install_script_id", "The selected Hostinger post-install script is no longer available.")
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	return nil
}

// u13cHasID reports whether a list of provider objects holds an id.
func u13cHasID(items []any, id int64) bool {
	for _, raw := range items {
		if found, ok := u13bID(u13bMap(raw)["id"]); ok && found == id {
			return true
		}
	}

	return false
}
