package s3ui

import (
	"context"
	"strings"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/models"
)

// U23StorageForm is the create, edit, and test form. S3 and WebDAV send the
// parts of a URL; SFTP and FTPS send a host, a port, and a directory.
type U23StorageForm struct {
	Type                 string `json:"type"`
	Name                 string `json:"name"`
	Description          string `json:"description"`
	Scheme               string `json:"scheme"`
	Host                 string `json:"host"`
	Port                 string `json:"port"`
	Path                 string `json:"path"`
	EndpointChanged      bool   `json:"endpointChanged"`
	Bucket               string `json:"bucket"`
	Region               string `json:"region"`
	Key                  string `json:"key"`
	Secret               string `json:"secret"`
	UsePathStyleEndpoint bool   `json:"usePathStyleEndpoint"`
	SkipTLSVerification  bool   `json:"skipTlsVerification"`
	SftpAuth             string `json:"sftpAuth"`
	PrivateKeyUUID       string `json:"privateKeyUuid"`
}

// Rules leaves the field checks to resolve, which knows the storage type.
func (f *U23StorageForm) Rules() validation.Rules {
	return validation.For(f)
}

// u23Resolved is a form that passed validation, as the columns it sets.
type u23Resolved struct {
	storageType  models.BackupStorageType
	name         string
	description  *string
	endpoint     string
	bucket       string
	region       string
	key          string
	secret       string
	usePathStyle bool
	skipTLS      bool
	privateKeyID *int64
}

func u23StorageType(value string) (models.BackupStorageType, bool) {
	switch storageType := models.BackupStorageType(value); storageType {
	case models.BackupStorageS3, models.BackupStorageSftp, models.BackupStorageFtps, models.BackupStorageWebdav:
		return storageType, true
	}

	return models.BackupStorageS3, false
}

// u23Resolve checks the form against the rules of connectionRules() for the
// storage type and returns the columns to save. saved is the storage that an
// edit changes; a create passes nil.
func u23Resolve(ctx context.Context, teamID int64, form *U23StorageForm, storageType models.BackupStorageType, saved *models.S3Storage) (*u23Resolved, *web.Response, error) {
	validator := &u23Validator{}
	isS3 := storageType == models.BackupStorageS3
	isServer := storageType == models.BackupStorageSftp || storageType == models.BackupStorageFtps

	resolved := &u23Resolved{
		storageType:  storageType,
		name:         form.Name,
		endpoint:     "",
		bucket:       strings.TrimSpace(form.Bucket),
		region:       strings.TrimSpace(form.Region),
		key:          form.Key,
		usePathStyle: form.UsePathStyleEndpoint,
		skipTLS:      isS3 && form.SkipTLSVerification,
	}
	if form.Description != "" {
		description := form.Description
		resolved.description = &description
	}

	validator.name(form.Name)
	validator.description(form.Description)

	savedEndpoint := ""
	if saved != nil {
		savedEndpoint = u23Text(saved.Endpoint)
	}
	switch {
	case isServer:
		resolved.endpoint = models.ServerEndpoint(storageType, form.Host, form.Port, form.Path)
	case saved == nil:
		resolved.endpoint = u23NormalizeEndpoint(u23Compose(u23Endpoint{Scheme: form.Scheme, Host: form.Host, Port: form.Port, Path: form.Path}))
	case form.EndpointChanged:
		resolved.endpoint = u23Compose(u23Endpoint{Scheme: form.Scheme, Host: form.Host, Port: form.Port, Path: form.Path})
	default:
		resolved.endpoint = savedEndpoint
	}
	if isServer && strings.TrimSpace(form.Host) == "" {
		validator.add("endpoint", "The Server field is required.")
	} else {
		label := "Endpoint"
		if !isS3 {
			label = "Server"
		}
		candidate := models.S3Storage{Type: storageType, Endpoint: &resolved.endpoint, Bucket: &resolved.bucket, Region: resolved.region}
		if saved != nil {
			candidate.UUID = saved.UUID
		}
		validator.endpoint(ctx, &candidate, savedEndpoint, label)
	}

	hasSavedSecret := saved != nil && saved.Secret.Value != ""
	if isS3 {
		validator.bucket(resolved.bucket)
		switch {
		case resolved.region == "":
			validator.add("region", "The Region field is required.")
		case utf8.RuneCountInString(resolved.region) > 255:
			validator.add("region", "The Region may not be greater than 255 characters.")
		}
		switch {
		case strings.TrimSpace(form.Key) == "":
			validator.add("key", "The Access Key field is required.")
		case utf8.RuneCountInString(form.Key) > 255:
			validator.add("key", "The Access Key may not be greater than 255 characters.")
		}
	} else {
		switch {
		case strings.TrimSpace(form.Key) == "":
			validator.add("key", "The Username field is required.")
		case utf8.RuneCountInString(form.Key) > 255:
			validator.add("key", "The Username may not be greater than 255 characters.")
		case !u23KeyPattern.MatchString(form.Key):
			validator.add("key", "The Username must not contain line breaks or quotes.")
		}
	}

	secretLabel := "Password"
	if isS3 {
		secretLabel = "Secret Key"
	}
	usesKey := false
	if storageType == models.BackupStorageSftp {
		switch form.SftpAuth {
		case "key":
			usesKey = true
		case "password":
		default:
			validator.add("sftpAuth", "The Authentication field is required.")
		}
	}
	if usesKey {
		key, err := model.Query[models.PrivateKey]().
			WhereEq("team_id", teamID).
			WhereEq("is_git_related", false).
			WhereEq("uuid", strings.TrimSpace(form.PrivateKeyUUID)).
			First(ctx)
		switch {
		case strings.TrimSpace(form.PrivateKeyUUID) == "":
			validator.add("privateKeyUuid", "Select the private key to log in with.")
		case db.IsNotFound(err):
			validator.add("privateKeyUuid", "The selected Private key is invalid.")
		case err != nil:
			return nil, nil, err
		default:
			resolved.privateKeyID = &key.ID
		}
	} else {
		secret := form.Secret
		if secret == "" && saved != nil {
			secret = saved.Secret.Value
		}
		switch {
		case secret == "" && !hasSavedSecret:
			validator.add("secret", "The "+secretLabel+" field is required.")
		case utf8.RuneCountInString(secret) > 255:
			validator.add("secret", "The "+secretLabel+" may not be greater than 255 characters.")
		}
		resolved.secret = secret
	}

	if validator.failed() {
		return nil, validator.response(), nil
	}

	return resolved, nil, nil
}

// storage turns a create form into the row to insert.
func (r *u23Resolved) storage(teamID int64) models.S3Storage {
	region := r.region
	var bucket *string
	if r.storageType == models.BackupStorageS3 {
		bucket = &r.bucket
	} else {
		region = "us-east-1"
	}
	endpoint := r.endpoint

	return models.S3Storage{
		TeamID:               teamID,
		Type:                 r.storageType,
		Name:                 r.name,
		Description:          r.description,
		Endpoint:             &endpoint,
		Bucket:               bucket,
		Region:               region,
		Key:                  crypt.NewEncrypted(r.key),
		Secret:               crypt.NewEncrypted(r.secret),
		PrivateKeyID:         r.privateKeyID,
		UsePathStyleEndpoint: r.usePathStyle,
		SkipTLSVerification:  r.skipTLS,
		IsUsable:             true,
	}
}

// values turns an edit form into the columns to write. Only the fields of the
// storage type change, as Form::syncData does.
func (r *u23Resolved) values() db.Values {
	values := db.Values{
		"name":        r.name,
		"description": r.description,
		"endpoint":    r.endpoint,
		"key":         r.key,
		"secret":      r.secret,
	}
	if r.storageType == models.BackupStorageS3 {
		values["bucket"] = r.bucket
		values["region"] = r.region
		values["use_path_style_endpoint"] = r.usePathStyle
		values["skip_tls_verification"] = r.skipTLS
	}
	if r.storageType == models.BackupStorageSftp {
		values["private_key_id"] = r.privateKeyID
	}

	return values
}
