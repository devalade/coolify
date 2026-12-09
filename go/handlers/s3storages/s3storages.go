// Package s3storages serves the backup storages of the REST API: S3 buckets
// and SFTP, FTPS, and WebDAV servers.
package s3storages

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/audit"
	"app/internal/filedownload"
	"app/internal/remotefs"
	"app/middleware"
	"app/models"
)

var (
	a16Required    = rule.Required.Message("This field is required.")
	a16NamePattern = rule.Regex(`^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`).Message("The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +")
	a16KeyPattern  = rule.Regex(`^[^\x00-\x1f\x7f"]+$`)
	a16BucketRule  = rule.Func(a16CheckBucket)
)

// a16StorageFields are the request fields that a storage type accepts besides
// the common ones, as S3StoragesController::connectionFields lists them.
func a16StorageFields(storageType models.BackupStorageType) []string {
	switch storageType {
	case models.BackupStorageS3:
		return []string{"endpoint", "bucket", "region", "key", "secret", "use_path_style_endpoint", "skip_tls_verification"}
	case models.BackupStorageSftp:
		return []string{"endpoint", "key", "secret", "private_key_uuid"}
	default:
		return []string{"endpoint", "key", "secret"}
	}
}

func a16AllowedFields(storageType models.BackupStorageType) []string {
	return append([]string{"type", "name", "description", "is_usable"}, a16StorageFields(storageType)...)
}

// Index lists the storages of the token team, by name.
func Index(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a16Unauthenticated()
	}

	storages, err := model.Query[models.S3Storage]().WhereEq("team_id", teamID).OrderBy("name").Get(r)
	if err != nil {
		return web.Fail(err)
	}
	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	bodies := make([]map[string]any, 0, len(storages))
	for index := range storages {
		body, err := a16StorageBody(r, &storages[index], flags.CanReadSensitive)
		if err != nil {
			return web.Fail(err)
		}
		bodies = append(bodies, body)
	}

	return web.JSON(bodies)
}

// Show answers one storage of the token team.
func Show(r *web.Request) *web.Response {
	storage, _, failure := a16Find(r)
	if failure != nil {
		return failure
	}
	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	body, err := a16StorageBody(r, storage, flags.CanReadSensitive)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(body)
}

// Store creates a storage of the token team.
func Store(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a16Unauthenticated()
	}
	if failure := a16RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	body, invalid := apiresponse.A16DecodeBody(r)
	if invalid != nil {
		return invalid
	}
	storageType := models.BackupStorageS3
	if value, present := body["type"].(string); present {
		if parsed := models.BackupStorageType(value); a16KnownType(parsed) {
			storageType = parsed
		}
	}

	form, failure := apiresponse.A16Validate[storeStorage](r, a16AllowedFields(storageType))
	if failure != nil {
		return failure
	}
	storageType = form.a16Type()

	login, failure := a16LoginFor(r, teamID, storageType, form.PrivateKeyUUID, form.Secret, "")
	if failure != nil {
		return failure
	}

	region := "us-east-1"
	var bucket *string
	usePathStyle := true
	skipTLS := false
	if storageType == models.BackupStorageS3 {
		region = form.Region
		bucket = &form.Bucket
		usePathStyle = models.DetectPathStyleEndpoint(&form.Endpoint)
		if value, present := form.UsePathStyleEndpoint.Get(); present {
			usePathStyle = value
		}
		if value, present := form.SkipTLSVerification.Get(); present {
			skipTLS = value
		}
	}

	secret := ""
	if login.secret != nil {
		secret = *login.secret
	}
	isUsable := false
	if value, present := form.IsUsable.Get(); present {
		isUsable = value
	}

	storage := models.S3Storage{
		TeamID:               teamID,
		Type:                 storageType,
		Name:                 form.Name,
		Description:          form.Description,
		Endpoint:             &form.Endpoint,
		Bucket:               bucket,
		Region:               region,
		Key:                  crypt.Encrypted[string]{Value: form.Key},
		Secret:               crypt.Encrypted[string]{Value: secret},
		PrivateKeyID:         login.privateKeyID,
		UsePathStyleEndpoint: usePathStyle,
		SkipTLSVerification:  skipTLS,
		IsUsable:             isUsable,
	}
	if err := model.Create(r, &storage); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.s3_storage.created", map[string]any{
		"team_id":         teamID,
		"s3_storage_uuid": storage.UUID,
		"s3_storage_name": storage.Name,
	}, "")

	return web.Created(map[string]any{"uuid": storage.UUID})
}

// Update changes the fields of one storage of the token team.
func Update(r *web.Request) *web.Response {
	storage, teamID, failure := a16Find(r)
	if failure != nil {
		return failure
	}
	if failure := a16RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	form, failure := apiresponse.A16Validate[updateStorage](r, append([]string{"name", "description", "is_usable"}, a16StorageFields(storage.StorageType())...))
	if failure != nil {
		return failure
	}

	values := form.a16Values()
	if storage.StorageType() == models.BackupStorageSftp {
		var secret *string
		if value, present := form.Secret.Get(); present {
			secret = &value
		}
		login, failure := a16LoginFor(r, teamID, storage.StorageType(), form.PrivateKeyUUID, secret, storage.Secret.Value)
		if failure != nil {
			return failure
		}
		if login.changed {
			values["private_key_id"] = login.privateKeyID
		}
		if login.secret != nil {
			values["secret"] = *login.secret
		}
	}

	if err := model.Update(r, storage, values); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.s3_storage.updated", map[string]any{
		"team_id":         teamID,
		"s3_storage_uuid": storage.UUID,
		"s3_storage_name": storage.Name,
		"changed_fields":  a16ChangedFields(form),
	}, "")

	return web.JSON(map[string]any{"uuid": storage.UUID})
}

// Destroy deletes one storage of the token team.
func Destroy(r *web.Request) *web.Response {
	storage, teamID, failure := a16Find(r)
	if failure != nil {
		return failure
	}
	if failure := a16RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	uuid, name := storage.UUID, storage.Name
	if err := model.Delete(r, storage); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.s3_storage.deleted", map[string]any{
		"team_id":         teamID,
		"s3_storage_uuid": uuid,
		"s3_storage_name": name,
	}, "")

	return web.JSON(map[string]any{"message": "S3 storage deleted."})
}

// Validate tests the connection of one storage of the token team.
func Validate(r *web.Request) *web.Response {
	storage, teamID, failure := a16Find(r)
	if failure != nil {
		return failure
	}
	if failure := a16RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	connectionErr := a16TestConnection(r, storage)
	valid := connectionErr == nil
	if err := model.Update(r, storage, db.Values{"is_usable": valid}); err != nil {
		return web.Fail(err)
	}

	message := storage.StorageType().Label() + " storage connection is valid."
	if !valid {
		message = connectionErr.Error()
	}

	audit.LogRequest(r, "api.s3_storage.validated", map[string]any{
		"team_id":         teamID,
		"s3_storage_uuid": storage.UUID,
		"s3_storage_name": storage.Name,
		"valid":           valid,
	}, "")

	return web.JSON(map[string]any{"valid": valid, "message": message})
}

// a16Find loads the storage named by the uuid route parameter when it belongs
// to the token team. Another team's storage is a 404, as the PHP controller
// answers one that its team query does not find.
func a16Find(r *web.Request) (*models.S3Storage, int64, *web.Response) {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return nil, 0, a16Unauthenticated()
	}

	storage, err := model.Query[models.S3Storage]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, teamID, web.JSON(map[string]any{"message": "S3 storage not found."}).WithStatus(http.StatusNotFound)
	}
	if err != nil {
		return nil, teamID, web.Fail(err)
	}

	return &storage, teamID, nil
}

func a16Unauthenticated() *web.Response {
	return web.Fail(&web.Error{Status: http.StatusUnauthorized, Message: "Unauthenticated."})
}

func a16RequireAdmin(r *web.Request, teamID int64) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return a16Unauthenticated()
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return a16Unauthorized()
	}

	return nil
}

func a16Unauthorized() *web.Response {
	return web.JSON(map[string]any{
		"message": "You are not authorized to perform this action.",
		"error":   "Unauthorized",
	}).WithStatus(http.StatusForbidden)
}

// a16StorageBody is the API body of one storage: every column except the id and
// the private key, with the key and the secret only for a sensitive token, and
// the uuid of the key of an SFTP login.
func a16StorageBody(r *web.Request, storage *models.S3Storage, revealSecrets bool) (map[string]any, error) {
	body := apiresponse.A16Columns(*storage, revealSecrets)
	delete(body, "id")
	delete(body, "private_key_id")

	if storage.StorageType() != models.BackupStorageSftp {
		return body, nil
	}
	var keyUUID any
	if storage.PrivateKeyID != nil {
		key, err := model.Find[models.PrivateKey](r, *storage.PrivateKeyID)
		if err != nil && !db.IsNotFound(err) {
			return nil, err
		}
		if err == nil {
			keyUUID = key.UUID
		}
	}
	body["private_key_uuid"] = keyUUID

	return body, nil
}

func a16KnownType(storageType models.BackupStorageType) bool {
	switch storageType {
	case models.BackupStorageS3, models.BackupStorageSftp, models.BackupStorageFtps, models.BackupStorageWebdav:
		return true
	}

	return false
}

// storeStorage is the body of a create call.
type storeStorage struct {
	Type                 validation.Sometimes[string]  `json:"type"`
	Name                 string                        `json:"name"`
	Description          *string                       `json:"description"`
	IsUsable             validation.Sometimes[bool]    `json:"is_usable"`
	Endpoint             string                        `json:"endpoint"`
	Bucket               string                        `json:"bucket"`
	Region               string                        `json:"region"`
	Key                  string                        `json:"key"`
	Secret               *string                       `json:"secret"`
	PrivateKeyUUID       validation.Sometimes[*string] `json:"private_key_uuid"`
	UsePathStyleEndpoint validation.Sometimes[bool]    `json:"use_path_style_endpoint"`
	SkipTLSVerification  validation.Sometimes[bool]    `json:"skip_tls_verification"`
}

func (f *storeStorage) a16Type() models.BackupStorageType {
	if raw, present := f.Type.Get(); present {
		if storageType := models.BackupStorageType(raw); a16KnownType(storageType) {
			return storageType
		}
	}

	return models.BackupStorageS3
}

func (f *storeStorage) Rules() validation.Rules {
	storageType := f.a16Type()
	fields := []validation.FieldRules{
		rule.Field(&f.Type, rule.In("s3", "sftp", "ftps", "webdav").Message("The selected type is invalid.")),
		rule.Field(&f.Name, a16Required, rule.Min(3), rule.Max(255), a16NamePattern),
		rule.Field(&f.Description, rule.Max(255)),
		rule.Field(&f.Endpoint, a16Required, rule.Max(255), a16EndpointRule(storageType)),
		rule.Field(&f.Key, a16Required, rule.Max(255)),
		rule.Field(&f.Secret, a16SecretRules(storageType, f.PrivateKeyUUID)...),
	}
	if storageType == models.BackupStorageS3 {
		fields = append(fields,
			rule.Field(&f.Bucket, a16Required, a16BucketRule),
			rule.Field(&f.Region, a16Required, rule.Max(255)),
		)
	} else {
		fields = append(fields, rule.Field(&f.Key, a16KeyPattern))
	}

	return validation.For(f, fields...)
}

// updateStorage is the body of an update call: every field is optional, so an
// absent field keeps its value.
type updateStorage struct {
	Name                 validation.Sometimes[string]  `json:"name"`
	Description          validation.Sometimes[*string] `json:"description"`
	IsUsable             validation.Sometimes[bool]    `json:"is_usable"`
	Endpoint             validation.Sometimes[string]  `json:"endpoint"`
	Bucket               validation.Sometimes[string]  `json:"bucket"`
	Region               validation.Sometimes[string]  `json:"region"`
	Key                  validation.Sometimes[string]  `json:"key"`
	Secret               validation.Sometimes[string]  `json:"secret"`
	PrivateKeyUUID       validation.Sometimes[*string] `json:"private_key_uuid"`
	UsePathStyleEndpoint validation.Sometimes[bool]    `json:"use_path_style_endpoint"`
	SkipTLSVerification  validation.Sometimes[bool]    `json:"skip_tls_verification"`
}

func (f *updateStorage) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Min(3), rule.Max(255), a16NamePattern),
		rule.Field(&f.Description, rule.Max(255)),
		rule.Field(&f.Endpoint, rule.Max(255)),
		rule.Field(&f.Bucket, a16BucketRule),
		rule.Field(&f.Region, rule.Max(255)),
		rule.Field(&f.Key, rule.Max(255), a16KeyPattern),
		rule.Field(&f.Secret, rule.Max(255)),
	)
}

// a16Values is the update body as columns. It leaves out an absent field and
// the SFTP login, which the handler adds from a16LoginFor.
func (f *updateStorage) a16Values() db.Values {
	values := db.Values{}
	if value, present := f.Name.Get(); present {
		values["name"] = value
	}
	if value, present := f.Description.Get(); present {
		values["description"] = value
	}
	if value, present := f.IsUsable.Get(); present {
		values["is_usable"] = value
	}
	if value, present := f.Endpoint.Get(); present {
		values["endpoint"] = value
	}
	if value, present := f.Bucket.Get(); present {
		values["bucket"] = value
	}
	if value, present := f.Region.Get(); present {
		values["region"] = value
	}
	if value, present := f.Key.Get(); present {
		values["key"] = value
	}
	if value, present := f.Secret.Get(); present && strings.TrimSpace(value) != "" {
		values["secret"] = value
	}
	if value, present := f.UsePathStyleEndpoint.Get(); present {
		values["use_path_style_endpoint"] = value
	}
	if value, present := f.SkipTLSVerification.Get(); present {
		values["skip_tls_verification"] = value
	}

	return values
}

func a16ChangedFields(form *updateStorage) []string {
	changed := make([]string, 0, 11)
	for _, field := range []struct {
		name    string
		present bool
	}{
		{"name", a16Present(form.Name)},
		{"description", a16Present(form.Description)},
		{"is_usable", a16Present(form.IsUsable)},
		{"endpoint", a16Present(form.Endpoint)},
		{"bucket", a16Present(form.Bucket)},
		{"region", a16Present(form.Region)},
		{"key", a16Present(form.Key)},
		{"secret", a16Present(form.Secret)},
		{"private_key_uuid", a16Present(form.PrivateKeyUUID)},
		{"use_path_style_endpoint", a16Present(form.UsePathStyleEndpoint)},
		{"skip_tls_verification", a16Present(form.SkipTLSVerification)},
	} {
		if field.present {
			changed = append(changed, field.name)
		}
	}

	return changed
}

func a16Present[T any](field validation.Sometimes[T]) bool {
	_, present := field.Get()

	return present
}

// sftpLogin is the login that an SFTP request asks for.
type sftpLogin struct {
	changed      bool
	privateKeyID *int64
	secret       *string
}

// a16LoginFor resolves the login fields of an SFTP storage from the request,
// as S3StoragesController::sftpLoginAttributes does: a private key logs in with
// the key and no password, a password logs in with the password, and a request
// that clears the key needs the saved password.
func a16LoginFor(r *web.Request, teamID int64, storageType models.BackupStorageType, uuid validation.Sometimes[*string], secret *string, currentSecret string) (sftpLogin, *web.Response) {
	if storageType != models.BackupStorageSftp {
		return sftpLogin{}, nil
	}

	if value, present := uuid.Get(); present && value != nil && strings.TrimSpace(*value) != "" {
		key, err := model.Query[models.PrivateKey]().
			WhereEq("team_id", teamID).
			WhereEq("is_git_related", false).
			WhereEq("uuid", strings.TrimSpace(*value)).
			First(r)
		if db.IsNotFound(err) {
			return sftpLogin{}, a16FieldError("private_key_uuid", "The selected private key uuid is invalid.")
		}
		if err != nil {
			return sftpLogin{}, web.Fail(err)
		}
		empty := ""

		return sftpLogin{changed: true, privateKeyID: &key.ID, secret: &empty}, nil
	}

	if secret != nil && strings.TrimSpace(*secret) != "" {
		return sftpLogin{changed: true, secret: secret}, nil
	}

	if _, present := uuid.Get(); present {
		if strings.TrimSpace(currentSecret) == "" {
			return sftpLogin{}, a16FieldError("secret", "Send a password (secret) to log in without a private key.")
		}

		return sftpLogin{changed: true}, nil
	}

	return sftpLogin{}, nil
}

func a16FieldError(field, message string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  validation.Errors{{Field: field, Messages: []string{message}}},
	}).WithStatus(http.StatusUnprocessableEntity)
}

func a16SecretRules(storageType models.BackupStorageType, privateKey validation.Sometimes[*string]) []validation.Rule {
	if storageType == models.BackupStorageSftp {
		if value, present := privateKey.Get(); present && value != nil && strings.TrimSpace(*value) != "" {
			return []validation.Rule{rule.Max(255)}
		}

		return []validation.Rule{
			rule.Required.Message("The secret field is required when private key uuid is not present."),
			rule.Max(255),
		}
	}

	return []validation.Rule{a16Required, rule.Max(255)}
}

func a16CheckBucket(_ context.Context, field validation.Field) error {
	value := field.String()
	invalid := len(value) < 3 || len(value) > 63
	for index, char := range value {
		ok := char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '.' || char == '-'
		if !ok || (index == 0 || index == len(value)-1) && (char == '.' || char == '-') {
			invalid = true
		}
	}
	if invalid || strings.Contains(value, "..") || strings.Contains(value, ".-") || strings.Contains(value, "-.") {
		return field.Fail("The bucket must be a valid S3 bucket name: 3-63 letters, numbers, dots, or hyphens; start and end with a letter or number; no consecutive dots, dot-hyphen pairs, or IP address format.")
	}

	return nil
}

// a16EndpointRule keeps credentials and other schemes out of the endpoint, as
// the PHP connection rules do.
func a16EndpointRule(storageType models.BackupStorageType) rule.Func {
	schemes := storageType.EndpointSchemes()

	return rule.Func(func(_ context.Context, field validation.Field) error {
		parsed, err := url.Parse(strings.TrimSpace(field.String()))
		if err != nil || parsed.Host == "" || !a16Contains(schemes, parsed.Scheme) {
			return field.Fail("The endpoint must use the " + strings.Join(schemes, " or ") + " scheme.")
		}
		if parsed.User != nil {
			return field.Fail("The endpoint must not contain a username or password. Enter the credentials in their own fields.")
		}

		return nil
	})
}

func a16Contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}

// a16TestConnection proves that the storage answers with its saved settings.
func a16TestConnection(ctx context.Context, storage *models.S3Storage) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	basePath, err := storage.BasePath()
	if err != nil {
		return err
	}
	host, port := a16EndpointHost(storage)

	switch storage.StorageType() {
	case models.BackupStorageSftp:
		privateKey := ""
		key, err := storage.SftpPrivateKey(ctx)
		if err != nil {
			return err
		}
		if key != nil && key.PrivateKey != nil {
			privateKey = key.PrivateKey.Value
		}
		filesystem := remotefs.NewSFTP(remotefs.SFTPOptions{
			Host:           host,
			Port:           port,
			Username:       storage.Key.Value,
			Password:       storage.Secret.Value,
			PrivateKey:     privateKey,
			PinnedHostKey:  strings.TrimSpace(a16StringValue(storage.SftpHostKey)),
			Root:           basePath,
			ConnectTimeout: 15 * time.Second,
			StallTimeout:   15 * time.Second,
		})
		defer func() { _ = filesystem.Close() }()
		_, err = filesystem.List(ctx, "", false)
		if err != nil {
			return err
		}
		if strings.TrimSpace(a16StringValue(storage.SftpHostKey)) == "" {
			if presented := filesystem.PresentedHostKey(); presented != "" {
				storage.SftpHostKey = &presented
				if err := model.Update(ctx, storage, db.Values{"sftp_host_key": presented}); err != nil {
					return err
				}
			}
		}

		return nil
	case models.BackupStorageFtps:
		filesystem, err := remotefs.NewFTPS(remotefs.FTPSOptions{
			Host:           host,
			Port:           port,
			Username:       storage.Key.Value,
			Password:       storage.Secret.Value,
			Root:           basePath,
			ConnectTimeout: 15 * time.Second,
			RequestTimeout: 15 * time.Second,
			StallTimeout:   15 * time.Second,
		})
		if err != nil {
			return err
		}
		_, err = filesystem.List(ctx, "", false)

		return err
	case models.BackupStorageWebdav:
		baseURL := a16StringValue(storage.Endpoint)
		if storage.Key.Value != "" {
			if parsed, err := url.Parse(baseURL); err == nil {
				parsed.User = url.UserPassword(storage.Key.Value, storage.Secret.Value)
				baseURL = parsed.String()
			}
		}
		filesystem, err := remotefs.NewWebDAV(remotefs.WebDAVOptions{BaseURL: baseURL})
		if err != nil {
			return err
		}
		_, err = filesystem.List(ctx, "", false)

		return err
	default:
		return filedownload.A16ListBucket(ctx, filedownload.HTTPClient(storage), storage)
	}
}

func a16EndpointHost(storage *models.S3Storage) (string, int) {
	host := ""
	if parsed, err := url.Parse(strings.TrimSpace(a16StringValue(storage.Endpoint))); err == nil {
		host = strings.Trim(parsed.Hostname(), "[]")
	}
	port := storage.EndpointPort()
	if port == 0 {
		port = 22
	}

	return host, port
}

func a16StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
