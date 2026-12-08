package models

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// BackupStorageType is the protocol of a backup storage, as stored in
// s3_storages.type.
type BackupStorageType string

const (
	BackupStorageS3     BackupStorageType = "s3"
	BackupStorageSftp   BackupStorageType = "sftp"
	BackupStorageFtps   BackupStorageType = "ftps"
	BackupStorageWebdav BackupStorageType = "webdav"
)

// Label is the protocol name that the storage screens show.
func (t BackupStorageType) Label() string {
	switch t {
	case BackupStorageSftp:
		return "SFTP"
	case BackupStorageFtps:
		return "FTPS"
	case BackupStorageWebdav:
		return "WebDAV"
	default:
		return "S3"
	}
}

// EndpointSchemes are the URL schemes that an endpoint of this type may use.
func (t BackupStorageType) EndpointSchemes() []string {
	switch t {
	case BackupStorageSftp:
		return []string{"sftp"}
	case BackupStorageFtps:
		return []string{"ftps"}
	default:
		return []string{"https", "http"}
	}
}

// DefaultPort is the endpoint port of this type when the URL names none. S3
// and WebDAV have none.
func (t BackupStorageType) DefaultPort() *int32 {
	var port int32
	switch t {
	case BackupStorageSftp:
		port = 22
	case BackupStorageFtps:
		port = 21
	default:
		return nil
	}

	return &port
}

// BackupStorageTypeOptions are the choices of the storage type field.
func BackupStorageTypeOptions() []map[string]string {
	types := []BackupStorageType{BackupStorageS3, BackupStorageSftp, BackupStorageFtps, BackupStorageWebdav}
	options := make([]map[string]string, 0, len(types))
	for _, storageType := range types {
		options = append(options, map[string]string{
			"value": string(storageType),
			"label": storageType.Label(),
		})
	}

	return options
}

// RcloneRemote is the name of the rclone remote that a storage config builds.
const RcloneRemote = "storage"

// SftpHostKeyMissingMessage is the error of an SFTP storage that was never
// validated, so it has no host key to check.
const SftpHostKeyMissingMessage = "The SFTP host key of this storage is not saved yet. Validate the connection in the storage settings to save it."

// MinioClientPartSizeOption is the `docker exec` option that makes an `mc cp`
// upload a file of fileSize bytes in at most 1000 parts, which providers such
// as Scaleway accept.
func MinioClientPartSizeOption(fileSize int64) string {
	const (
		mebibyte       = int64(1024 * 1024)
		maxUploadParts = int64(1000)
		minPartSize    = int64(16 * 1024 * 1024)
	)

	parts := (fileSize + maxUploadParts*mebibyte - 1) / (maxUploadParts * mebibyte)
	partSize := max(minPartSize, parts*mebibyte)

	return "-e MC_UPLOAD_MULTIPART_SIZE=" + strconv.FormatInt(partSize, 10)
}

// S3Storage is a backup destination that is not a server: an S3 bucket, an
// SFTP or FTPS server, or a WebDAV share. The key and the secret are encrypted
// columns and never serialize.
type S3Storage struct {
	ID                   int64                   `json:"id"`
	UUID                 string                  `json:"uuid"`
	Name                 string                  `json:"name"`
	Description          *string                 `json:"description"`
	Region               string                  `json:"region" db:",default"`
	Key                  crypt.Encrypted[string] `json:"-" db:"key"`
	Secret               crypt.Encrypted[string] `json:"-" db:"secret"`
	Bucket               *string                 `json:"bucket"`
	Endpoint             *string                 `json:"endpoint"`
	TeamID               int64                   `json:"team_id"`
	CreatedAt            *time.Time              `json:"created_at"`
	UpdatedAt            *time.Time              `json:"updated_at"`
	IsUsable             bool                    `json:"is_usable" db:",default"`
	UnusableEmailSent    bool                    `json:"unusable_email_sent" db:",default"`
	UsePathStyleEndpoint bool                    `json:"use_path_style_endpoint" db:",default"`
	Type                 BackupStorageType       `json:"type" db:",default"`
	PrivateKeyID         *int64                  `json:"private_key_id"`
	SftpHostKey          *string                 `json:"sftp_host_key"`
	SkipTLSVerification  bool                    `json:"skip_tls_verification" db:",default"`

	Team                   *Team                     `json:"team,omitzero" model:"belongs_to"`
	PrivateKey             *PrivateKey               `json:"private_key,omitzero" model:"belongs_to"`
	ScheduledBackups       []ScheduledDatabaseBackup `json:"scheduled_backups,omitzero" model:"has_many,foreign_key=s3_storage_id"`
	ScheduledVolumeBackups []ScheduledVolumeBackup   `json:"scheduled_volume_backups,omitzero" model:"has_many,foreign_key=s3_storage_id"`
}

// Creating gives the row its public id, applies the PHP saving setters, and
// makes a new storage an S3 storage.
func (s *S3Storage) Creating(_ context.Context) error {
	s.UUID = ensurePublicID(s.UUID)
	if s.Type == "" {
		s.Type = BackupStorageS3
	}
	s.Endpoint = m10TrimmedPointer(s.Endpoint)
	s.Bucket = m10TrimmedPointer(s.Bucket)
	s.Region = strings.TrimSpace(s.Region)
	s.Key.Value = strings.TrimSpace(s.Key.Value)
	s.Secret.Value = strings.TrimSpace(s.Secret.Value)

	return nil
}

// Updating applies the PHP setters to the values a caller writes. A new
// endpoint host or port drops the saved SFTP host key, so the storage needs a
// new connection test.
func (s *S3Storage) Updating(_ context.Context, values db.Values) error {
	if endpoint, ok := values["endpoint"]; ok {
		values["endpoint"] = m10TrimmedString(endpoint)
		trimmed, _ := m10StringPointer(values["endpoint"])
		if m10EndpointServer(s.Endpoint) != m10EndpointServer(trimmed) {
			values["sftp_host_key"] = nil
			if s.SftpHostKey != nil {
				values["is_usable"] = false
			}
		}
	}
	if bucket, ok := values["bucket"]; ok {
		values["bucket"] = m10TrimmedString(bucket)
	}
	if region, ok := values["region"]; ok {
		values["region"] = m10TrimmedString(region)
	}
	if key, ok := values["key"]; ok {
		values["key"] = m10TrimmedString(key)
	}
	if secret, ok := values["secret"]; ok {
		values["secret"] = m10TrimmedString(secret)
	}

	return nil
}

// Deleting removes the storage from every backup schedule, marks the copies
// in it as deleted, and closes the volume recoveries that waited for it, as
// the PHP deleting hook does. The model package runs it in the delete
// transaction.
func (s *S3Storage) Deleting(ctx context.Context) error {
	backups, err := model.Query[ScheduledDatabaseBackup]().
		Scope(DatabaseBackupsUsingS3Storage(s.ID)).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load database backup schedules of storage %d: %w", s.ID, err)
	}
	for i := range backups {
		if _, err := db.Table("scheduled_database_backup_s3_storage").
			Where("scheduled_database_backup_id", "=", backups[i].ID).
			Where("s3_storage_id", "=", s.ID).
			Delete(ctx); err != nil {
			return fmt.Errorf("detach storage %d from schedule %d: %w", s.ID, backups[i].ID, err)
		}
		remaining, err := m10S3StorageIDs(ctx, "scheduled_database_backup_s3_storage", "scheduled_database_backup_id", backups[i].ID)
		if err != nil {
			return err
		}
		values := m10PrimaryS3StorageValues(backups[i].S3StorageID, backups[i].SaveS3, remaining)
		if err := model.Update(ctx, &backups[i], values); err != nil {
			return fmt.Errorf("move schedule %d off storage %d: %w", backups[i].ID, s.ID, err)
		}
	}

	volumeBackups, err := model.Query[ScheduledVolumeBackup]().
		Scope(VolumeBackupsUsingS3Storage(s.ID)).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load volume backup schedules of storage %d: %w", s.ID, err)
	}
	for i := range volumeBackups {
		if _, err := db.Table("scheduled_volume_backup_s3_storage").
			Where("scheduled_volume_backup_id", "=", volumeBackups[i].ID).
			Where("s3_storage_id", "=", s.ID).
			Delete(ctx); err != nil {
			return fmt.Errorf("detach storage %d from volume schedule %d: %w", s.ID, volumeBackups[i].ID, err)
		}
		remaining, err := m10S3StorageIDs(ctx, "scheduled_volume_backup_s3_storage", "scheduled_volume_backup_id", volumeBackups[i].ID)
		if err != nil {
			return err
		}
		values := m10PrimaryS3StorageValues(volumeBackups[i].S3StorageID, volumeBackups[i].SaveS3, remaining)
		if err := model.Update(ctx, &volumeBackups[i], values); err != nil {
			return fmt.Errorf("move volume schedule %d off storage %d: %w", volumeBackups[i].ID, s.ID, err)
		}
	}

	return m10MarkS3ReplicasDeleted(ctx, s.ID)
}

// Usable reports whether the last connection test succeeded.
func (s *S3Storage) Usable() bool {
	return s.IsUsable
}

// IsS3 reports whether the storage speaks S3.
func (s *S3Storage) IsS3() bool {
	return s.StorageType() == BackupStorageS3
}

// StorageType is the protocol of the storage. A row without a type predates
// the other protocols, so it is an S3 storage.
func (s *S3Storage) StorageType() BackupStorageType {
	if s.Type == "" {
		return BackupStorageS3
	}

	return s.Type
}

// SftpPrivateKey is the private key that an SFTP storage logs in with, or nil
// when it logs in with a password. It refuses a key of another team and a Git
// deploy key.
func (s *S3Storage) SftpPrivateKey(ctx context.Context) (*PrivateKey, error) {
	if s.StorageType() != BackupStorageSftp || s.PrivateKeyID == nil {
		return nil, nil
	}
	if s.PrivateKey == nil {
		if err := model.Load(ctx, s, "private_key"); err != nil {
			if _, notFound := err.(*db.NotFoundError); notFound {
				return nil, fmt.Errorf("the private key of this storage does not exist")
			}
			return nil, err
		}
	}
	if s.PrivateKey == nil || s.PrivateKey.TeamID != s.TeamID || s.PrivateKey.IsGitRelated {
		return nil, fmt.Errorf("the private key of this storage does not exist, belongs to another team, or is a Git deploy key")
	}

	return s.PrivateKey, nil
}

// AwsURL is the endpoint and bucket of the storage.
func (s *S3Storage) AwsURL() string {
	return fmt.Sprintf("%s/%s", m10StringValue(s.Endpoint), m10StringValue(s.Bucket))
}

// UsesPathStyleEndpoint reports whether the storage addresses objects as
// endpoint/bucket.
func (s *S3Storage) UsesPathStyleEndpoint() bool {
	return s.UsePathStyleEndpoint
}

// DetectPathStyleEndpoint is the URL style for a new storage: virtual-hosted
// style only for the providers that reject path-style URLs.
func DetectPathStyleEndpoint(endpoint *string) bool {
	host := strings.ToLower(m10URLHost(endpoint))
	for _, suffix := range m10VirtualHostedStyleHostSuffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return false
		}
	}

	return true
}

// m10VirtualHostedStyleHostSuffixes are the endpoints of the providers that
// reject path-style URLs: Alibaba Cloud OSS, Tencent Cloud COS, Volcengine and
// BytePlus TOS.
var m10VirtualHostedStyleHostSuffixes = []string{"aliyuncs.com", "myqcloud.com", "volces.com", "bytepluses.com"}

// EndpointPort is the port of the endpoint URL, or the default port of the
// protocol when the URL names none.
func (s *S3Storage) EndpointPort() int {
	if s.Endpoint == nil {
		if port := s.StorageType().DefaultPort(); port != nil {
			return int(*port)
		}

		return 0
	}
	parsed, err := url.Parse(strings.TrimSpace(*s.Endpoint))
	if err == nil && parsed.Port() != "" {
		if port, convErr := strconv.Atoi(parsed.Port()); convErr == nil {
			return port
		}
	}
	if port := s.StorageType().DefaultPort(); port != nil {
		return int(*port)
	}

	return 0
}

// BasePath is the directory of an SFTP or FTPS server that holds the backups:
// the path of the endpoint URL. An empty value is the login directory.
func (s *S3Storage) BasePath() (string, error) {
	path := ""
	if s.Endpoint != nil {
		if parsed, err := url.Parse(strings.TrimSpace(*s.Endpoint)); err == nil {
			path = parsed.Path
		}
	}
	path = strings.TrimRight(path, "/")
	if m10HasControlCharacters(path) {
		return "", fmt.Errorf("the storage path must not contain control characters")
	}

	return path, nil
}

// RcloneRemotePath is the path of a backup file as rclone reads it. The file
// keeps its full local path below the base path.
func (s *S3Storage) RcloneRemotePath(file string) (string, error) {
	file = strings.TrimLeft(file, "/")
	base := ""
	if s.StorageType() != BackupStorageWebdav {
		path, err := s.BasePath()
		if err != nil {
			return "", err
		}
		base = path
	}
	if base == "" {
		return RcloneRemote + ":" + file, nil
	}

	return RcloneRemote + ":" + base + "/" + file, nil
}

// RcloneObscure obscures a password the way `rclone obscure` does: AES-CTR with
// the fixed rclone key and a random IV, in URL-safe base64 without padding.
// It only hides the password from a casual look at the config file.
func RcloneObscure(value string) string {
	const obscureKey = "9c935b48730a554d6bfd7c63c886a92bd390198eb8128afbf4de162b8b95f638"
	raw, _ := hex.DecodeString(obscureKey)
	block, err := aes.NewCipher(raw)
	if err != nil {
		return ""
	}
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		return ""
	}
	out := make([]byte, len(iv)+len(value))
	copy(out, iv)
	cipher.NewCTR(block, iv).XORKeyStream(out[len(iv):], []byte(value))

	return base64.RawURLEncoding.EncodeToString(out)
}

// ServerEndpoint builds the endpoint URL of an SFTP or FTPS storage from the
// form fields.
func ServerEndpoint(storageType BackupStorageType, host string, port string, path string) string {
	host = strings.TrimSpace(host)
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	port = strings.TrimSpace(port)
	segments := make([]string, 0, 4)
	for _, segment := range strings.Split(strings.TrimSpace(path), "/") {
		if segment != "" {
			segments = append(segments, m10RawURLEncode(segment))
		}
	}
	endpoint := storageType.EndpointSchemes()[0] + "://" + host
	if port != "" {
		endpoint += ":" + port
	}
	if len(segments) > 0 {
		endpoint += "/" + strings.Join(segments, "/")
	}

	return endpoint
}

// SplitServerEndpoint reads an SFTP or FTPS endpoint URL into its form fields.
func SplitServerEndpoint(endpoint *string) map[string]string {
	parts := map[string]string{"host": "", "port": "", "path": ""}
	if endpoint == nil {
		return parts
	}
	parsed, err := url.Parse(strings.TrimSpace(*endpoint))
	if err != nil {
		return parts
	}
	parts["host"] = strings.Trim(parsed.Hostname(), "[]")
	parts["port"] = parsed.Port()
	parts["path"] = strings.Trim(parsed.Path, "/")

	return parts
}

// S3StoragesOfTeam lists the storages that a team can pick, by name.
func S3StoragesOfTeam(teamID int64) func(*model.Builder[S3Storage]) *model.Builder[S3Storage] {
	return func(query *model.Builder[S3Storage]) *model.Builder[S3Storage] {
		return query.WhereEq("team_id", teamID).OrderBy("name")
	}
}

// S3StoragesOnly keeps the storages that serve presigned URLs, which file
// downloads and avatars need.
func S3StoragesOnly(storages *model.Builder[S3Storage]) *model.Builder[S3Storage] {
	return storages.WhereEq("type", string(BackupStorageS3))
}

func m10TrimmedPointer(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)

	return &trimmed
}

// m10TrimmedString trims a string value of a write. It returns the value as it
// is for a type it does not know, so the write keeps it.
func m10TrimmedString(value any) any {
	switch typed := value.(type) {
	case nil:
		return nil
	case string:
		return strings.TrimSpace(typed)
	case *string:
		return m10TrimmedPointer(typed)
	case crypt.Encrypted[string]:
		typed.Value = strings.TrimSpace(typed.Value)

		return typed
	case *crypt.Encrypted[string]:
		if typed == nil {
			return nil
		}
		typed.Value = strings.TrimSpace(typed.Value)

		return typed
	}

	return value
}

// m10StringPointer reads a nullable string value of a write.
func m10StringPointer(value any) (*string, bool) {
	switch typed := value.(type) {
	case nil:
		return nil, true
	case string:
		return &typed, true
	case *string:
		return typed, true
	}

	return nil, false
}

func m10StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// m10EndpointServer is the host and port that identify the server of an
// endpoint. Another host or port is another server.
func m10EndpointServer(endpoint *string) string {
	host, port := "", 0
	if endpoint != nil {
		raw := strings.TrimSpace(*endpoint)
		parsed, err := url.Parse(raw)
		if err != nil {
			host = raw
		} else {
			host = parsed.Hostname()
			if parsed.Port() != "" {
				port, _ = strconv.Atoi(parsed.Port())
			}
		}
	}

	return strings.ToLower(strings.Trim(host, "[]")) + ":" + strconv.Itoa(port)
}

func m10URLHost(endpoint *string) string {
	if endpoint == nil {
		return ""
	}
	parsed, err := url.Parse(strings.TrimSpace(*endpoint))
	if err != nil {
		return ""
	}

	return parsed.Hostname()
}

func m10HasControlCharacters(value string) bool {
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return true
		}
	}

	return false
}

// m10RawURLEncode escapes everything that RFC 3986 does not leave unescaped
// in a path segment, as PHP's rawurlencode does.
func m10RawURLEncode(value string) string {
	const hexDigits = "0123456789ABCDEF"
	var builder strings.Builder
	for i := 0; i < len(value); i++ {
		character := value[i]
		if character >= 'a' && character <= 'z' ||
			character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' ||
			character == '-' || character == '_' || character == '.' || character == '~' {
			builder.WriteByte(character)
			continue
		}
		builder.WriteByte('%')
		builder.WriteByte(hexDigits[character>>4])
		builder.WriteByte(hexDigits[character&0x0f])
	}

	return builder.String()
}
