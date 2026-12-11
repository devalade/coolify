package servertransfer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/models"
)

// ImportOptions are the choices of a server transfer import.
type ImportOptions struct {
	// TeamID is the team that receives the server and its resources.
	TeamID int64
	// DryRun reports the counts without writing anything.
	DryRun bool
	// PreserveUUIDs keeps the ids of the bundle, which adopt mode needs.
	PreserveUUIDs bool
	// AdoptMode keeps the running containers and their resource uuids.
	AdoptMode bool
	// InstanceURL is the URL this instance gives a server, used for the
	// Sentinel URL and the checklist. Empty reads the instance settings.
	InstanceURL string
	// InstanceVersion is the version that the bundle validation compares with.
	// Empty uses the version of the bundle.
	InstanceVersion string
	// SettingsURL appears in the message that rejects a private endpoint.
	SettingsURL string
	// ResolveHost returns the addresses of a host name for the bundle
	// validation. Nil resolves with the system resolver.
	ResolveHost func(string) []string
	// AllowPrivateNetworks permits backup storage endpoints on private
	// addresses, as the instance setting does.
	AllowPrivateNetworks bool
	// AllowLocalhost permits a backup storage endpoint on loopback.
	AllowLocalhost bool
	// TrustedHosts may resolve to a private address.
	TrustedHosts []string
	// AllowedAddresses are the addresses and CIDR ranges of the instance allowlist.
	AllowedAddresses []string
	// StoreProjectIcon stores the bytes of an imported project icon and returns
	// the path and the storage type. Nil keeps the icon out and warns.
	StoreProjectIcon func(ctx context.Context, projectUUID string, contents []byte) (path string, storageType string, err error)
	// Claim takes management of the imported server after the import commits.
	// Nil leaves the server imported and unclaimed. The claim is E-20e.
	Claim func(ctx context.Context, serverUUID string) (claim map[string]any, err error)
}

// ImportResult is what an import reports.
type ImportResult struct {
	DryRun         bool           `json:"dry_run"`
	Warnings       []string       `json:"warnings"`
	ServerUUID     *string        `json:"server_uuid"`
	PrivateKeyUUID *string        `json:"private_key_uuid"`
	Created        map[string]int `json:"created"`
	PreservedUUIDs bool           `json:"preserved_uuids"`
	ExportID       *string        `json:"export_id"`
	Claimed        bool           `json:"claimed"`
	Claim          map[string]any `json:"claim"`
	Checklist      []string       `json:"checklist"`
}

// e20cImportCreated are the counters of an import result.
func e20cImportCreated() map[string]int {
	return map[string]int{
		"projects": 0, "environments": 0, "applications": 0, "databases": 0,
		"services": 0, "destinations": 0, "private_keys": 0, "github_apps": 0,
		"gitlab_apps": 0, "gitea_apps": 0, "s3_storages": 0,
		"cloud_provider_tokens": 0, "integration_tokens": 0,
		"managed_dns_records": 0, "ssl_certificates": 0,
		"image_scan_policies": 0, "image_scan_ignores": 0,
		"volume_backups": 0, "previews": 0,
	}
}

// e20cResource is an imported resource: its id, its uuid, and the class name
// that a morph column stores for it.
type e20cResource struct {
	ID    int64
	UUID  string
	Morph string
}

// e20cVolume is an imported volume or file volume, which a volume backup names.
type e20cVolume struct {
	Table     string
	ID        int64
	UUID      string
	Name      *string
	MountPath *string
	Morph     string
}

// e20cDestination is a docker destination of the imported server.
type e20cDestination struct {
	ID    int64
	UUID  string
	Type  string
	Table string
}

// e20cEnvironment is an imported environment.
type e20cEnvironment struct {
	ID     int64
	UUID   string
	Name   string
	TeamID int64
}

// e20cDatabase holds the model a database payload names.
type e20cDatabase struct {
	Prototype any
	Table     string
	Morph     string
}

// e20cDatabaseModels maps the type of a database payload to its model, table,
// and morph name.
func e20cDatabaseModels() map[string]e20cDatabase {
	return map[string]e20cDatabase{
		"StandalonePostgresql": {Prototype: models.StandalonePostgresql{}, Table: "standalone_postgresqls", Morph: (&models.StandalonePostgresql{}).MorphName()},
		"StandaloneMysql":      {Prototype: models.StandaloneMysql{}, Table: "standalone_mysqls", Morph: (&models.StandaloneMysql{}).MorphName()},
		"StandaloneMariadb":    {Prototype: models.StandaloneMariadb{}, Table: "standalone_mariadbs", Morph: (&models.StandaloneMariadb{}).MorphName()},
		"StandaloneMongodb":    {Prototype: models.StandaloneMongodb{}, Table: "standalone_mongodbs", Morph: (&models.StandaloneMongodb{}).MorphName()},
		"StandaloneRedis":      {Prototype: models.StandaloneRedis{}, Table: "standalone_redis", Morph: (&models.StandaloneRedis{}).MorphName()},
		"StandaloneKeydb":      {Prototype: models.StandaloneKeydb{}, Table: "standalone_keydbs", Morph: (&models.StandaloneKeydb{}).MorphName()},
		"StandaloneDragonfly":  {Prototype: models.StandaloneDragonfly{}, Table: "standalone_dragonflies", Morph: (&models.StandaloneDragonfly{}).MorphName()},
		"StandaloneClickhouse": {Prototype: models.StandaloneClickhouse{}, Table: "standalone_clickhouses", Morph: (&models.StandaloneClickhouse{}).MorphName()},
		"StandaloneSqlite":     {Prototype: models.StandaloneSqlite{}, Table: "standalone_sqlites", Morph: (&models.StandaloneSqlite{}).MorphName()},
	}
}

// e20cImporter carries the state of one import.
type e20cImporter struct {
	opts   ImportOptions
	bundle map[string]any

	warnings              []string
	gitSourceApplications []string

	privateKeyMap       map[string]int64
	githubAppMap        map[string]int64
	gitlabAppMap        map[string]int64
	giteaAppMap         map[string]int64
	s3StorageMap        map[string]int64
	cloudTokenMap       map[string]int64
	integrationTokenMap map[string]int64
	dnsZoneMap          map[string]int64
	applicationMap      map[string]e20cResource
	previewMap          map[string]e20cResource
	serviceMap          map[string]e20cResource
	serviceAppMap       map[string]e20cResource
	serviceDBMap        map[string]e20cResource
	databaseMap         map[string]e20cResource
	volumeMap           map[string]e20cVolume
	pendingSqliteLinks  []e20cSQLiteLink
	pendingProjectIcons []e20cProjectIcon
	destinations        map[string]e20cDestination
	serverID            int64
}

// e20cSQLiteLink is a volume that mounts the data volume of a SQLite database.
type e20cSQLiteLink struct {
	Volume     e20cVolume
	SQLiteUUID string
}

// e20cProjectIcon is an icon that this instance stores after the import
// transaction, so a storage error cannot roll back rows.
type e20cProjectIcon struct {
	ProjectID   int64
	ProjectUUID string
	ProjectName string
	Icon        map[string]any
}

// Import writes a server transfer bundle into the database of the target
// instance. It is the Go port of ServerTransferImporter::import().
func Import(ctx context.Context, bundle map[string]any, opts ImportOptions) (*ImportResult, error) {
	validation := ValidateBundle(bundle, e20cBundleOptions(bundle, opts))
	if !validation.Valid {
		return nil, fmt.Errorf("the bundle is not valid: %s", strings.Join(validation.Errors, " "))
	}
	if opts.AdoptMode && !opts.PreserveUUIDs {
		return nil, errors.New("adopt mode keeps the running containers, so it needs the original UUIDs. Import with preserve_uuids=true.")
	}
	server := e20cMap(e20Get(bundle, "server"))
	if err := e20cValidateServerPayload(server); err != nil {
		return nil, err
	}

	warnings := append([]string{}, validation.Warnings...)
	for _, warning := range e20cStrings(e20Get(bundle, "warnings")) {
		warnings = append(warnings, warning)
	}
	warnings = e20cUnique(warnings)

	serverUUID := e20cString(e20Get(bundle, "server.uuid"))
	serverIP := e20cString(e20Get(bundle, "server.ip"))
	serverPort := e20cInt(e20Get(bundle, "server.port"))
	if serverPort == 0 {
		serverPort = 22
	}

	archive, err := e20cReplaceableArchive(ctx, serverUUID, opts.TeamID, opts.PreserveUUIDs)
	if err != nil {
		return nil, err
	}
	uuidConflict := false
	if archive == nil && opts.PreserveUUIDs {
		uuidConflict, err = e20cExists(ctx, "servers", db.Values{"uuid": serverUUID})
		if err != nil {
			return nil, err
		}
	}
	ipConflict, err := e20cSSHEndpointInUse(ctx, serverIP, int64(serverPort), e20cArchiveID(archive))
	if err != nil {
		return nil, err
	}
	if uuidConflict {
		warnings = append(warnings, "A server with UUID "+serverUUID+" already exists on this instance.")
	}
	if ipConflict {
		warnings = append(warnings, fmt.Sprintf("A server with IP/domain %s and SSH port %d already exists on this instance.", serverIP, serverPort))
	}

	created := e20cImportCreated()
	result := &ImportResult{
		DryRun:         opts.DryRun,
		Warnings:       e20cUnique(warnings),
		PreservedUUIDs: opts.PreserveUUIDs,
		ExportID:       e20cOptionalString(e20Get(bundle, "export_id")),
		Created:        created,
		Checklist:      e20cPostTransferChecklist(bundle, opts.InstanceURL),
	}

	if opts.DryRun {
		e20cCountDryRun(bundle, created)
		if opts.PreserveUUIDs {
			uuid := serverUUID
			result.ServerUUID = &uuid
		}
		result.PrivateKeyUUID = e20cOptionalString(e20Get(bundle, "private_key.uuid"))
		result.PreservedUUIDs = opts.PreserveUUIDs

		return result, nil
	}

	checks, err := e20cImportChecks(ctx, serverUUID, serverIP, opts.TeamID, opts.PreserveUUIDs, int64(serverPort))
	if err != nil {
		return nil, err
	}
	for _, check := range checks {
		if !check.OK {
			return nil, fmt.Errorf("%s: %s", check.Field, e20cString(check.Message))
		}
	}

	importer := &e20cImporter{opts: opts, bundle: bundle}
	result, err = db.TransactionValue(ctx, func(tx context.Context) (*ImportResult, error) {
		return importer.run(tx, result)
	})
	if err != nil {
		return nil, err
	}

	result.Warnings = e20cUnique(result.Warnings)
	icons, iconWarnings := importer.storeProjectIcons(ctx)
	result.Warnings = e20cUnique(append(result.Warnings, iconWarnings...))
	_ = icons

	if result.ServerUUID != nil && opts.Claim != nil {
		claim, claimErr := opts.Claim(ctx, *result.ServerUUID)
		if claimErr != nil {
			result.Claimed = false
			result.Claim = nil
			result.Warnings = append(result.Warnings, "Server imported, but automatic claim failed: "+claimErr.Error())
		} else {
			result.Claim = claim
			result.Claimed = true
		}
	}

	return result, nil
}

// e20cBundleOptions are the instance facts that the validation checks.
func e20cBundleOptions(bundle map[string]any, opts ImportOptions) BundleOptions {
	version := opts.InstanceVersion
	if version == "" {
		version = e20cString(e20Get(bundle, "coolify_version"))
	}
	settingsURL := opts.SettingsURL
	if settingsURL == "" {
		settingsURL = strings.TrimRight(opts.InstanceURL, "/") + "/settings"
	}

	resolver := opts.ResolveHost
	if resolver == nil {
		resolver = e20cResolveHost
	}

	return BundleOptions{
		InstanceVersion:      version,
		SettingsURL:          settingsURL,
		AllowPrivateNetworks: opts.AllowPrivateNetworks,
		AllowLocalhost:       opts.AllowLocalhost,
		TrustedHosts:         opts.TrustedHosts,
		AllowedAddresses:     opts.AllowedAddresses,
		ResolveHost:          resolver,
	}
}

// e20cValidateServerPayload applies the connection rules of the create server
// API to the server of a bundle.
func e20cValidateServerPayload(server map[string]any) error {
	if e20cString(server["name"]) != "" && len(e20cString(server["name"])) > 255 {
		return errors.New("server.name: The name may not be greater than 255 characters.")
	}
	ip := strings.TrimSpace(e20cString(server["ip"]))
	if ip == "" {
		return errors.New("server.ip: The server ip field is required.")
	}
	port := e20cInt(server["port"])
	if port < 1 || port > 65535 {
		return errors.New("server.port: The server port must be between 1 and 65535.")
	}
	user := e20cString(server["user"])
	if user != "" && (!e20cServerUserPattern.MatchString(user) || strings.HasPrefix(user, "-")) {
		return errors.New("server.user: The server user is not valid.")
	}

	return nil
}

var e20cServerUserPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// e20cImportCheck is one readiness check of an import.
type e20cImportCheck struct {
	Field   string
	Label   string
	OK      bool
	Message *string
}

// e20cImportChecks are the checks that the source instance shows before it
// transfers a server.
func e20cImportChecks(ctx context.Context, serverUUID, serverIP string, teamID int64, preserveUUIDs bool, port int64) ([]e20cImportCheck, error) {
	archive, err := e20cReplaceableArchive(ctx, serverUUID, teamID, preserveUUIDs)
	if err != nil {
		return nil, err
	}
	limitReached, err := e20cTeamServerLimitReached(ctx, teamID)
	if err != nil {
		return nil, err
	}

	var existing *models.Server
	if preserveUUIDs && archive == nil {
		server, err := e20cFirst[models.Server](ctx, model.Query[models.Server]().WhereEq("uuid", serverUUID))
		if err != nil {
			return nil, err
		}
		existing = server
	}

	var uuidMessage *string
	if existing != nil {
		message := fmt.Sprintf("A server with UUID %s already exists on this instance. Delete/transfer it first, or import with preserve_uuids=false.", serverUUID)
		switch {
		case existing.Trashed():
			message = fmt.Sprintf("The server with UUID %s is still being deleted on this instance. Wait a minute, then transfer again.", serverUUID)
		case existing.IsTransferredAway():
			message = "Another team of this instance has the archived copy of this server. Transfer the server into that team, or delete the archive there first."
		}
		uuidMessage = &message
	}

	ipExists, err := e20cSSHEndpointInUse(ctx, serverIP, port, e20cArchiveID(archive))
	if err != nil {
		return nil, err
	}

	var limitMessage *string
	if limitReached {
		message := "Server limit reached for your subscription."
		limitMessage = &message
	}
	var ipMessage *string
	if ipExists {
		message := fmt.Sprintf("A server with IP/domain %s and SSH port %d already exists on this instance. Remove it first.", serverIP, port)
		ipMessage = &message
	}
	label := "no server with the same UUID exists"
	if archive != nil {
		label = "the archived copy of this server on this instance is replaced"
	}

	return []e20cImportCheck{
		{Field: "server", Label: "the team can have one more server", OK: !limitReached, Message: limitMessage},
		{Field: "server.uuid", Label: label, OK: uuidMessage == nil, Message: uuidMessage},
		{Field: "server.ip", Label: "no server with the same IP and SSH port exists", OK: !ipExists, Message: ipMessage},
	}, nil
}

// e20cReplaceableArchive is the archive of the same team that a transfer back
// replaces.
func e20cReplaceableArchive(ctx context.Context, serverUUID string, teamID int64, preserveUUIDs bool) (*models.Server, error) {
	if !preserveUUIDs || serverUUID == "" {
		return nil, nil
	}
	server, err := e20cFirst[models.Server](ctx, model.Query[models.Server]().
		WhereEq("uuid", serverUUID).
		WhereEq("team_id", teamID))
	if err != nil {
		return nil, err
	}
	if server == nil || !server.IsTransferredAway() {
		return nil, nil
	}

	return server, nil
}

func e20cArchiveID(archive *models.Server) *int64 {
	if archive == nil {
		return nil
	}

	return &archive.ID
}

// e20cSSHEndpointInUse reports whether a live server already answers on the
// address and port.
func e20cSSHEndpointInUse(ctx context.Context, ip string, port int64, exceptID *int64) (bool, error) {
	query := db.Table("servers").
		Where("ip", "=", models.NormalizeServerIP(ip)).
		Where("port", "=", port)
	if exceptID != nil {
		query = query.Where("id", "!=", *exceptID)
	}

	return query.Exists(ctx)
}

// e20cTeamServerLimitReached reports whether the team has no free server slot.
func e20cTeamServerLimitReached(ctx context.Context, teamID int64) (bool, error) {
	if e20cSelfHosted() {
		return false, nil
	}
	limit, err := db.Table("teams").Where("id", "=", teamID).Value[*int64](ctx, "custom_server_limit")
	if err != nil {
		return false, err
	}
	if limit == nil {
		return false, nil
	}
	count, err := db.Table("servers").Where("team_id", "=", teamID).WhereNull("deleted_at").Count(ctx)
	if err != nil {
		return false, err
	}

	return count >= int(*limit), nil
}

func e20cSelfHosted() bool {
	value, found := os.LookupEnv("SELF_HOSTED")
	if !found || strings.TrimSpace(value) == "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "0", "false", "no", "off":
		return false
	}

	return true
}

// e20cCountDryRun fills the created counters of a dry run.
func e20cCountDryRun(bundle map[string]any, created map[string]int) {
	for _, project := range e20cMaps(e20Get(bundle, "projects")) {
		created["projects"]++
		for _, environment := range e20cMaps(project["environments"]) {
			created["environments"]++
			applications := e20cMaps(environment["applications"])
			created["applications"] += len(applications)
			created["databases"] += len(e20cMaps(environment["databases"]))
			created["services"] += len(e20cMaps(environment["services"]))
			for _, application := range applications {
				created["previews"] += len(e20cMaps(application["previews"]))
			}
		}
	}
	created["destinations"] = len(e20cMaps(e20Get(bundle, "destinations")))
	keys := len(e20cMaps(e20Get(bundle, "private_keys")))
	if keys == 0 && e20cMap(e20Get(bundle, "private_key")) != nil {
		keys = 1
	}
	created["private_keys"] = keys
	created["github_apps"] = len(e20cMaps(e20Get(bundle, "github_apps")))
	created["gitlab_apps"] = len(e20cMaps(e20Get(bundle, "gitlab_apps")))
	created["gitea_apps"] = len(e20cMaps(e20Get(bundle, "gitea_apps")))
	created["s3_storages"] = len(e20cMaps(e20Get(bundle, "s3_storages")))
	created["cloud_provider_tokens"] = len(e20cMaps(e20Get(bundle, "cloud_provider_tokens")))
	created["integration_tokens"] = len(e20cMaps(e20Get(bundle, "integration_tokens")))
	created["managed_dns_records"] = len(e20cMaps(e20Get(bundle, "managed_dns_records")))
	created["ssl_certificates"] = len(e20cMaps(e20Get(bundle, "ssl_certificates")))
	created["image_scan_policies"] = len(e20cMaps(e20Get(bundle, "image_scan_policies")))
	created["image_scan_ignores"] = len(e20cMaps(e20Get(bundle, "image_scan_ignores")))
	created["volume_backups"] = len(e20cMaps(e20Get(bundle, "volume_backups")))
}

// e20cPostTransferChecklist returns the manual steps of the bundle with this
// instance's URL.
func e20cPostTransferChecklist(bundle map[string]any, instanceURL string) []string {
	targetURL := strings.TrimRight(instanceURL, "/")
	checklist := []string{}
	for _, step := range e20cStrings(e20Get(bundle, "post_transfer_checklist")) {
		checklist = append(checklist, strings.ReplaceAll(step, "{target_url}", targetURL))
	}

	return e20cUnique(checklist)
}

// run imports the bundle inside the transaction.
func (im *e20cImporter) run(ctx context.Context, result *ImportResult) (*ImportResult, error) {
	im.reset()
	limitReached, err := e20cTeamServerLimitReached(ctx, im.opts.TeamID)
	if err != nil {
		return nil, err
	}
	if limitReached {
		return nil, errors.New("server limit reached for your subscription")
	}

	if archive, err := e20cReplaceableArchive(ctx, e20cString(e20Get(im.bundle, "server.uuid")), im.opts.TeamID, im.opts.PreserveUUIDs); err != nil {
		return nil, err
	} else if archive != nil {
		if err := e20cDeleteArchive(ctx, archive); err != nil {
			return nil, err
		}
	}

	server, privateKey, err := im.importSharedDependencies(ctx, result.Created)
	if err != nil {
		return nil, err
	}
	if privateKey == nil || server == nil {
		return nil, errors.New("the import did not create the server")
	}
	im.serverID = server.ID
	result.ServerUUID = &server.UUID
	result.PrivateKeyUUID = &privateKey.UUID

	if err := im.importProjects(ctx, result.Created); err != nil {
		return nil, err
	}

	warnings, err := im.linkSQLiteVolumes(ctx)
	if err != nil {
		return nil, err
	}
	if err := im.importDNS(ctx, server, result.Created); err != nil {
		return nil, err
	}
	if err := im.importSSLCertificates(ctx, server, result.Created); err != nil {
		return nil, err
	}
	if err := im.importImageScanPolicies(ctx, server, result.Created); err != nil {
		return nil, err
	}
	if err := im.importImageScanIgnores(ctx, result.Created); err != nil {
		return nil, err
	}
	if err := im.importVolumeBackups(ctx, result.Created); err != nil {
		return nil, err
	}
	warnings = append(warnings, im.warnings...)

	if err := im.writeTransferMetadata(ctx, server); err != nil {
		return nil, err
	}

	result.Warnings = e20cUnique(append(result.Warnings, warnings...))
	result.Claimed = false
	result.Claim = nil

	return result, nil
}

// reset clears the maps of a reused importer.
func (im *e20cImporter) reset() {
	im.warnings = nil
	im.gitSourceApplications = nil
	im.privateKeyMap = map[string]int64{}
	im.githubAppMap = map[string]int64{}
	im.gitlabAppMap = map[string]int64{}
	im.giteaAppMap = map[string]int64{}
	im.s3StorageMap = map[string]int64{}
	im.cloudTokenMap = map[string]int64{}
	im.integrationTokenMap = map[string]int64{}
	im.dnsZoneMap = map[string]int64{}
	im.applicationMap = map[string]e20cResource{}
	im.previewMap = map[string]e20cResource{}
	im.serviceMap = map[string]e20cResource{}
	im.serviceAppMap = map[string]e20cResource{}
	im.serviceDBMap = map[string]e20cResource{}
	im.databaseMap = map[string]e20cResource{}
	im.volumeMap = map[string]e20cVolume{}
	im.pendingSqliteLinks = nil
	im.pendingProjectIcons = nil
}

// writeTransferMetadata records the import in server_metadata.transfer.
func (im *e20cImporter) writeTransferMetadata(ctx context.Context, server *models.Server) error {
	metadata := map[string]any{}
	if server.ServerMetadata != nil {
		metadata = server.ServerMetadata.V
	}
	transfer := map[string]any{
		"status":                  "imported",
		"export_id":               e20cValueOrNil(e20Get(im.bundle, "export_id")),
		"source_instance_url":     e20cValueOrNil(e20Get(im.bundle, "source_instance.url")),
		"imported_at":             time.Now().UTC().Format(time.RFC3339),
		"adopt_mode":              im.opts.AdoptMode,
		"git_source_applications": e20cUnique(im.gitSourceApplications),
	}
	metadata["transfer"] = transfer

	_, err := db.Table("servers").Where("id", "=", server.ID).Update(ctx, db.Values{"server_metadata": db.NewJSON(metadata)})
	if err != nil {
		return fmt.Errorf("write the transfer metadata of server %d: %w", server.ID, err)
	}
	server.ServerMetadata = &db.JSON[map[string]any]{V: metadata}

	return nil
}

// storeProjectIcons stores the icons of the imported projects after the
// transaction. It returns the project ids that got an icon and the warnings.
func (im *e20cImporter) storeProjectIcons(ctx context.Context) ([]int64, []string) {
	stored := []int64{}
	warnings := []string{}
	for _, pending := range im.pendingProjectIcons {
		problem := ""
		contents, err := e20cDecodeIcon(pending.Icon)
		switch {
		case err != nil:
			problem = "its content is not valid"
		case len(contents) > MaxProjectIconBytes:
			problem = "it is larger than 2 MB"
		case e20cIconMIME(contents) != "image/jpeg":
			problem = "it is not a JPEG image"
		case im.opts.StoreProjectIcon == nil:
			problem = "the icon storage of this instance is not available"
		default:
			path, storageType, storeErr := im.opts.StoreProjectIcon(ctx, pending.ProjectUUID, contents)
			if storeErr != nil {
				problem = "the icon storage of this instance is not available"
			} else {
				values := db.Values{"icon_path": path}
				if storageType != "" {
					values["icon_storage_type"] = storageType
				}
				if _, updateErr := db.Table("projects").Where("id", "=", pending.ProjectID).Update(ctx, values); updateErr != nil {
					problem = "the icon storage of this instance is not available"
				} else {
					stored = append(stored, pending.ProjectID)
				}
			}
		}
		if problem != "" {
			warnings = append(warnings, fmt.Sprintf("The icon of project %s was not imported, because %s. Upload it again in the project settings.", pending.ProjectName, problem))
		}
	}
	im.pendingProjectIcons = nil

	return stored, warnings
}

// e20cDeleteArchive removes the archived copy of a server that comes back. The
// archive has no running resources of this instance, so only its rows go.
func e20cDeleteArchive(ctx context.Context, archive *models.Server) error {
	if !archive.IsTransferredAway() {
		return errors.New("only the archive of a transferred server can be replaced")
	}
	if err := e20cDeleteServerRows(ctx, archive.ID); err != nil {
		return err
	}
	if _, err := db.Table("servers").Where("id", "=", archive.ID).Delete(ctx); err != nil {
		return fmt.Errorf("delete the archive of server %d: %w", archive.ID, err)
	}

	return nil
}

// e20cDeleteServerRows removes the rows that the importer owns for a server,
// so a replaced archive leaves no reference behind. Containers stay, because
// another instance manages the host.
func e20cDeleteServerRows(ctx context.Context, serverID int64) error {
	type resourceRow struct {
		ID    int64  `db:"id"`
		Kind  string `db:"kind"`
		Table string `db:"table_name"`
	}
	applications := []resourceRow{}
	databases := []resourceRow{}
	destinations := []struct {
		table string
		morph string
	}{
		{"standalone_dockers", (&models.StandaloneDocker{}).MorphName()},
		{"swarm_dockers", (&models.SwarmDocker{}).MorphName()},
	}
	for _, destination := range destinations {
		ids, err := db.Table(destination.table).Where("server_id", "=", serverID).Pluck[int64](ctx, "id")
		if err != nil {
			return err
		}
		for _, id := range ids {
			rows, err := db.Select[resourceRow](ctx,
				"select id, '' as kind, 'applications' as table_name from applications where destination_type = ? and destination_id = ?",
				destination.morph, id)
			if err != nil {
				return err
			}
			applications = append(applications, rows...)
			for _, table := range []string{"standalone_postgresqls", "standalone_mysqls", "standalone_mariadbs", "standalone_mongodbs", "standalone_redis", "standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_sqlites"} {
				rows, err := db.Select[resourceRow](ctx,
					"select id, '' as kind, ? as table_name from "+table+" where destination_type = ? and destination_id = ?",
					table, destination.morph, id)
				if err != nil {
					return err
				}
				databases = append(databases, rows...)
			}
		}
	}
	services, err := db.Select[resourceRow](ctx, "select id, '' as kind, 'services' as table_name from services where server_id = ?", serverID)
	if err != nil {
		return err
	}

	applicationIDs := make([]int64, 0, len(applications))
	for _, row := range applications {
		applicationIDs = append(applicationIDs, row.ID)
	}
	if err := e20cDeleteApplicationRows(ctx, applicationIDs); err != nil {
		return err
	}
	serviceIDs := make([]int64, 0, len(services))
	for _, row := range services {
		serviceIDs = append(serviceIDs, row.ID)
	}
	if err := e20cDeleteServiceRows(ctx, serviceIDs); err != nil {
		return err
	}
	for _, row := range databases {
		if err := e20cDeleteDatabaseRows(ctx, row.Table, row.ID); err != nil {
			return err
		}
	}
	for _, table := range []string{"standalone_dockers", "swarm_dockers", "github_runner_configs", "server_settings", "ssl_certificates"} {
		if _, err := db.Table(table).Where("server_id", "=", serverID).Delete(ctx); err != nil {
			return err
		}
	}

	return nil
}

// e20cDeleteApplicationRows removes an application and its child rows.
func e20cDeleteApplicationRows(ctx context.Context, applicationIDs []int64) error {
	for _, id := range applicationIDs {
		morph := (&models.Application{}).MorphName()
		if err := e20cDeleteResourceChildren(ctx, morph, id, "applications"); err != nil {
			return err
		}
		previews, err := db.Table("application_previews").Where("application_id", "=", id).Pluck[int64](ctx, "id")
		if err != nil {
			return err
		}
		for _, preview := range previews {
			if err := e20cDeleteResourceChildren(ctx, (&models.ApplicationPreview{}).MorphName(), preview, "application_previews"); err != nil {
				return err
			}
		}
		for _, table := range []string{"application_previews", "application_settings"} {
			if _, err := db.Table(table).Where("application_id", "=", id).Delete(ctx); err != nil {
				return err
			}
		}
		if _, err := db.Table("application_deployment_queues").Where("application_id", "=", strconv.FormatInt(id, 10)).Delete(ctx); err != nil {
			return err
		}
		if _, err := db.Table("applications").Where("id", "=", id).Delete(ctx); err != nil {
			return err
		}
	}

	return nil
}

// e20cDeleteServiceRows removes a service and its child rows.
func e20cDeleteServiceRows(ctx context.Context, serviceIDs []int64) error {
	for _, id := range serviceIDs {
		children := []struct {
			table string
			morph string
		}{
			{"service_applications", (&models.ServiceApplication{}).MorphName()},
			{"service_databases", (&models.ServiceDatabase{}).MorphName()},
		}
		for _, child := range children {
			ids, err := db.Table(child.table).Where("service_id", "=", id).Pluck[int64](ctx, "id")
			if err != nil {
				return err
			}
			for _, childID := range ids {
				if err := e20cDeleteResourceChildren(ctx, child.morph, childID, child.table); err != nil {
					return err
				}
			}
			if _, err := db.Table(child.table).Where("service_id", "=", id).Delete(ctx); err != nil {
				return err
			}
		}
		if err := e20cDeleteResourceChildren(ctx, (&models.Service{}).MorphName(), id, "services"); err != nil {
			return err
		}
		if _, err := db.Table("services").Where("id", "=", id).Delete(ctx); err != nil {
			return err
		}
	}

	return nil
}

// e20cDeleteDatabaseRows removes a standalone database and its child rows.
func e20cDeleteDatabaseRows(ctx context.Context, table string, id int64) error {
	models := e20cDatabaseModels()
	morph := ""
	for _, dbModel := range models {
		if dbModel.Table == table {
			morph = dbModel.Morph
		}
	}
	if morph == "" {
		return errors.New("unknown database table " + table)
	}
	if err := e20cDeleteResourceChildren(ctx, morph, id, table); err != nil {
		return err
	}
	_, err := db.Table(table).Where("id", "=", id).Delete(ctx)

	return err
}

// e20cDeleteResourceChildren removes the rows that name a resource through a
// morph column.
func e20cDeleteResourceChildren(ctx context.Context, morph string, id int64, resourceTable string) error {
	statements := []string{
		`delete from environment_variables where resourceable_type = ? and resourceable_id = ?`,
		`delete from local_persistent_volumes where resource_type = ? and resource_id = ?`,
		`delete from local_file_volumes where resource_type = ? and resource_id = ?`,
		`delete from taggables where taggable_type = ? and taggable_id = ?`,
		`delete from secret_manager_links where resourceable_type = ? and resourceable_id = ?`,
		`delete from image_scan_ignores where resource_type = ? and resource_id = ?`,
		`delete from image_scan_policies where scope_type = ? and scope_id = ?`,
		`delete from resource_links where (source_type = ? and source_id = ?) or (target_type = ? and target_id = ?)`,
		`delete from ssl_certificates where resource_type = ? and resource_id = ?`,
		`delete from managed_dns_record_references where resource_type = ? and resource_id = ?`,
	}
	for _, volume := range []struct {
		table string
		morph string
	}{
		{"local_persistent_volumes", (&models.LocalPersistentVolume{}).MorphName()},
		{"local_file_volumes", (&models.LocalFileVolume{}).MorphName()},
	} {
		volumeIDs, err := db.Table(volume.table).Where("resource_type", "=", morph).Where("resource_id", "=", id).Pluck[int64](ctx, "id")
		if err != nil {
			return err
		}
		for _, volumeID := range volumeIDs {
			if err := e20cDeleteVolumeRows(ctx, volume.morph, volumeID); err != nil {
				return err
			}
		}
	}
	for _, statement := range statements {
		args := []any{morph, id}
		if strings.Contains(statement, "target_type") {
			args = []any{morph, id, morph, id}
		}
		if _, err := db.Exec(ctx, statement, args...); err != nil {
			return err
		}
	}
	switch resourceTable {
	case "applications":
		if _, err := db.Table("scheduled_tasks").Where("application_id", "=", id).Delete(ctx); err != nil {
			return err
		}
	case "services":
		if _, err := db.Table("scheduled_tasks").Where("service_id", "=", id).Delete(ctx); err != nil {
			return err
		}
	}
	ids, err := db.Table("scheduled_database_backups").
		Where("database_type", "=", morph).
		Where("database_id", "=", id).
		Pluck[int64](ctx, "id")
	if err != nil {
		return err
	}
	for _, backupID := range ids {
		_ = e20cDeleteBackupPivots(ctx, "scheduled_database_backups", backupID)
	}
	if _, err := db.Table("scheduled_database_backups").
		Where("database_type", "=", morph).
		Where("database_id", "=", id).
		Delete(ctx); err != nil {
		return err
	}

	return nil
}

// e20cDeleteVolumeRows removes a volume and its backup schedules.
func e20cDeleteVolumeRows(ctx context.Context, morph string, id int64) error {
	ids, err := db.Table("scheduled_volume_backups").
		Where("backupable_type", "=", morph).
		Where("backupable_id", "=", id).
		Pluck[int64](ctx, "id")
	if err != nil {
		return err
	}
	for _, backupID := range ids {
		_ = e20cDeleteBackupPivots(ctx, "scheduled_volume_backups", backupID)
	}
	_, err = db.Table("scheduled_volume_backups").
		Where("backupable_type", "=", morph).
		Where("backupable_id", "=", id).
		Delete(ctx)

	return err
}

// e20cDeleteBackupPivots removes the S3 destinations of a backup.
func e20cDeleteBackupPivots(ctx context.Context, table string, backupID int64) error {
	pivot := "scheduled_volume_backup_s3_storage"
	column := "scheduled_volume_backup_id"
	if table == "scheduled_database_backups" {
		pivot = "scheduled_database_backup_s3_storage"
		column = "scheduled_database_backup_id"
	}
	_, err := db.Table(pivot).Where(column, "=", backupID).Delete(ctx)

	return err
}

// e20cDecodeIcon decodes the base64 content of a project icon.
func e20cDecodeIcon(icon map[string]any) ([]byte, error) {
	text := e20cString(icon["content_base64"])
	if text == "" {
		return nil, errors.New("empty icon")
	}

	return e20cBase64Decode(text)
}

// e20cIconMIME sniffs the MIME type of the icon bytes.
func e20cIconMIME(contents []byte) string {
	return e20bMimeOf(contents)
}

// ---- Small payload and query helpers ----

func e20cMap(node any) map[string]any {
	object, _ := e20Map(node)

	return object
}

func e20cMaps(node any) []map[string]any {
	list, ok := e20List(node)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		out = append(out, e20cMap(entry))
	}

	return out
}

func e20cString(node any) string {
	switch value := node.(type) {
	case string:
		return value
	case fmt.Stringer:
		return value.String()
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(value, 10)
	case int:
		return strconv.Itoa(value)
	case bool:
		if value {
			return "1"
		}

		return "0"
	}

	return ""
}

func e20cOptionalString(node any) *string {
	text, ok := node.(string)
	if !ok {
		return nil
	}

	return &text
}

func e20cValueOrNil(node any) any {
	if value, ok := node.(string); ok {
		return value
	}

	return nil
}

func e20cStrings(node any) []string {
	list, ok := e20List(node)
	if !ok {
		return nil
	}
	out := []string{}
	for _, entry := range list {
		if text, ok := entry.(string); ok && text != "" {
			out = append(out, text)
		}
	}

	return out
}

func e20cInt(node any) int {
	return int(e20ToInt(node))
}

func e20cUnique(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}

	return out
}

// e20cFirst returns the first row of a query, or nil when it found none.
func e20cFirst[T any](ctx context.Context, query *model.Builder[T]) (*T, error) {
	row, err := query.First(ctx)
	if err != nil {
		if e20bNotFound(err) {
			return nil, nil
		}

		return nil, err
	}

	return &row, nil
}

// e20cExists reports whether a table has a row that matches every condition.
func e20cExists(ctx context.Context, table string, conditions db.Values) (bool, error) {
	query := db.Table(table)
	for column, value := range conditions {
		query = query.Where(column, "=", value)
	}

	return query.Exists(ctx)
}

// e20cNewID is the 24-character lowercase id that PHP's new_public_id writes.
func e20cNewID() string {
	return strings.ToLower(str.Random(24))
}

// e20cRandomSecret is the 40-character secret that the PHP creating hooks put
// in a column when the payload has none.
func e20cRandomSecret() string {
	return str.Random(40)
}

// e20cResolveHost is the resolver of the bundle validation.
func e20cResolveHost(host string) []string {
	addresses, err := net.LookupHost(host)
	if err != nil {
		return nil
	}
	sort.Strings(addresses)

	return addresses
}
