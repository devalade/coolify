package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/docker"
	"app/models"
	"go.laravel.com/crypt"
)

// E18StdinTransport runs a batch with input on the standard input of the SSH
// process, for a file that must not appear in the arguments of a process.
type E18StdinTransport interface {
	E18Transport
	RunWithInput(ctx context.Context, lines []string, input string) (string, error)
}

// e18MinioChecksumOption is S3Storage::MINIO_CLIENT_CHECKSUM_OPTION.
const e18MinioChecksumOption = " --checksum=MD5"

// e18ChecksumRequiredError is the provider error that makes the retry add the
// checksum option.
const e18ChecksumRequiredError = "content-md5 or x-amz-checksum"

// e18MinioUploadDelays are the retry delays of S3Storage.
var e18MinioUploadDelays = []time.Duration{10 * time.Second, 30 * time.Second}

// E18RcloneUploader is the E18Uploader implementation of an SFTP, FTPS or
// WebDAV destination, on top of the P-15 rclone transfer.
type E18RcloneUploader struct {
	// Image is the rclone image with its tag.
	Image string
	// Server applies the sudo prefix of a non-root SSH user.
	Server E18Server
	// Network is the Docker network of the backup destination.
	Network *string
	// Config builds the rclone config of a storage.
	Config func(E18Storage) (string, error)
}

// Upload copies the backup file to a non-S3 destination. The caller removes
// the container afterwards.
func (u E18RcloneUploader) Upload(ctx context.Context, transport E18Transport, storage E18Storage, container, location string, timeoutSeconds int) error {
	stdin, ok := transport.(E18StdinTransport)
	if !ok {
		return fmt.Errorf("upload %s: the transport cannot write the rclone config over stdin", location)
	}
	model, err := e18StorageModel(storage)
	if err != nil {
		return err
	}
	server := &models.Server{User: "root"}
	if u.Server.User != "" {
		server.User = u.Server.User
	}
	transfer := &RcloneTransfer{
		Storage:   model,
		Server:    server,
		Container: container,
		Image:     u.Image,
	}
	startCommands, err := transfer.StartCommands(map[string]string{location: location}, u.Network, e18IntPointer(timeoutSeconds))
	if err != nil {
		return err
	}
	if _, err := transport.Run(ctx, startCommands); err != nil {
		return err
	}
	config, err := u.config(storage)
	if err != nil {
		return err
	}
	if _, err := stdin.RunWithInput(ctx, []string{transfer.WriteConfigCommand()}, config); err != nil {
		return err
	}
	uploadCommand, err := transfer.UploadCommand(location, location)
	if err != nil {
		return err
	}
	if _, err := transport.Run(ctx, []string{uploadCommand}); err != nil {
		if failureCommands, failureErr := transfer.UploadFailureCommands(location); failureErr == nil {
			_, _ = transport.Run(ctx, failureCommands)
		}

		return err
	}

	return nil
}

func (u E18RcloneUploader) config(storage E18Storage) (string, error) {
	if u.Config != nil {
		return u.Config(storage)
	}

	return e18RcloneConfig(storage)
}

// e18RcloneConfig is S3Storage::rcloneConfig().
func e18RcloneConfig(storage E18Storage) (string, error) {
	host := ""
	if parsed, err := url.Parse(strings.TrimSpace(storage.Endpoint)); err == nil {
		host = strings.Trim(parsed.Hostname(), "[]")
	}
	options := []E18OrderedPair{}
	switch storage.Type {
	case E18StorageSftp:
		if storage.HostKey == nil {
			return "", errors.New(models.SftpHostKeyMissingMessage)
		}
		options = append(options,
			E18OrderedPair{"type", "sftp"},
			E18OrderedPair{"host", host},
			E18OrderedPair{"port", strconv.Itoa(e18EndpointPort(storage))},
			E18OrderedPair{"shell_type", "none"},
			E18OrderedPair{"host_keys", *storage.HostKey},
		)
	case E18StorageFtps:
		options = append(options,
			E18OrderedPair{"type", "ftp"},
			E18OrderedPair{"host", host},
			E18OrderedPair{"port", strconv.Itoa(e18EndpointPort(storage))},
			E18OrderedPair{"explicit_tls", "true"},
		)
	case E18StorageWebdav:
		options = append(options,
			E18OrderedPair{"type", "webdav"},
			E18OrderedPair{"url", storage.Endpoint},
			E18OrderedPair{"vendor", "other"},
		)
	default:
		return "", fmt.Errorf("S3 storages use the MinIO client")
	}
	options = append(options, E18OrderedPair{"user", storage.Key})
	if storage.PrivateKeyPEM != nil {
		key := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(*storage.PrivateKeyPEM), "\r\n", "\n"), "\n", `\n`)
		options = append(options, E18OrderedPair{"key_pem", key})
	} else {
		options = append(options, E18OrderedPair{"pass", models.RcloneObscure(storage.Secret)})
	}

	var config strings.Builder
	config.WriteString("[")
	config.WriteString(models.RcloneRemote)
	config.WriteString("]\n")
	for _, option := range options {
		if e18HasControlCharacters(option.Value) {
			return "", fmt.Errorf("The storage %s must not contain control characters.", option.Key)
		}
		config.WriteString(option.Key)
		config.WriteString(" = ")
		config.WriteString(option.Value)
		config.WriteString("\n")
	}

	return config.String(), nil
}

// E18OrderedPair is one line of the rclone config.
type E18OrderedPair struct {
	Key   string
	Value string
}

func e18EndpointPort(storage E18Storage) int {
	if parsed, err := url.Parse(strings.TrimSpace(storage.Endpoint)); err == nil && parsed.Port() != "" {
		if port, err := strconv.Atoi(parsed.Port()); err == nil {
			return port
		}
	}
	switch storage.Type {
	case E18StorageSftp:
		return 22
	case E18StorageFtps:
		return 21
	default:
		return 0
	}
}

func e18HasControlCharacters(value string) bool {
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return true
		}
	}

	return false
}

func e18IntPointer(value int) *int {
	return &value
}

// e18StorageModel builds the models.S3Storage that the P-15 rclone transfer
// reads. The credentials are plain here because the caller decrypted them.
func e18StorageModel(storage E18Storage) (*models.S3Storage, error) {
	if storage.Type == E18StorageS3 || storage.Type == "" {
		return nil, fmt.Errorf("an S3 destination does not use rclone")
	}
	bucket := storage.Bucket
	endpoint := storage.Endpoint

	return &models.S3Storage{
		Name:                 storage.Name,
		Region:               storage.Region,
		Key:                  crypt.NewEncrypted(storage.Key),
		Secret:               crypt.NewEncrypted(storage.Secret),
		Bucket:               &bucket,
		Endpoint:             &endpoint,
		Type:                 models.BackupStorageType(storage.Type),
		UsePathStyleEndpoint: storage.UsePathStyle,
		SkipTLSVerification:  storage.SkipTLSVerification,
	}, nil
}

// e18UploadToS3Destinations uploads the file to every destination. It returns
// one replica state per destination and the failures as text.
func (r E18Run) e18UploadToS3Destinations(ctx context.Context, transport E18Transport, executionUUID, backupLocation string, size int64) ([]E18Replica, string) {
	replicas := make([]E18Replica, 0, len(r.Storages))
	failures := []string{}
	for _, storage := range r.Storages {
		replica := E18Replica{StorageName: storage.Name}
		var uploadError error
		if storage.IsS3() {
			uploadError = r.e18UploadToS3(ctx, transport, storage, executionUUID, backupLocation, size)
		} else if r.Uploader != nil {
			uploadError = r.Uploader.Upload(ctx, transport, storage, "backup-of-"+executionUUID, backupLocation, r.e18Timeout())
			_, _ = transport.Run(ctx, []string{e18DockerRemoveCommand("backup-of-" + executionUUID)})
		} else {
			uploadError = fmt.Errorf("no uploader for the %s storage %s", storage.Type, storage.Name)
		}
		if uploadError != nil {
			message := uploadError.Error()
			replica.Message = &message
			failures = append(failures, storage.Name+": "+message)
		} else {
			replica.Uploaded = true
		}
		replicas = append(replicas, replica)
	}

	return replicas, strings.Join(failures, "\n")
}

// e18UploadToS3 is upload_to_s3(): a MinIO client helper uploads the file from
// a read-only mount, then the helper is removed.
func (r E18Run) e18UploadToS3(ctx context.Context, transport E18Transport, storage E18Storage, executionUUID, backupLocation string, size int64) error {
	stdin, ok := transport.(E18StdinTransport)
	if !ok {
		return fmt.Errorf("upload %s: the transport cannot write the alias over stdin", backupLocation)
	}
	if r.ProbeS3 != nil {
		if err := r.ProbeS3(ctx, storage); err != nil {
			return err
		}
	}
	if e18UsesCurlTransfer(storage) {
		return fmt.Errorf("the S3 endpoint %s needs a presigned upload, which is not ported yet", storage.Endpoint)
	}

	container := "backup-of-" + executionUUID
	key := strings.TrimLeft(r.e18BackupDir(), "/") + "/" + e18BaseName(backupLocation)
	destination := e18Escape("temporary/" + storage.Bucket + r.e18BackupDir() + "/")

	commands := []string{
		"docker rm -f " + container + " >/dev/null 2>&1 || true",
		"docker run -d --network " + e18Escape(r.Network) + " --name " + container + " --rm " +
			e18MinioClientEnvOptions(storage) + " " +
			docker.ReadOnlyFileMountOption(backupLocation, backupLocation) + " " + r.e18RemoteImageName(),
	}
	if _, err := transport.Run(ctx, commands); err != nil {
		return err
	}

	defer func() {
		_, _ = transport.Run(ctx, []string{e18DockerRemoveCommand(container)})
	}()

	aliasCommand := "docker exec -i " + e18Escape(container) + " mc alias set" +
		e18MinioClientAliasOptions(storage) + " temporary " + e18Escape(storage.Endpoint) + " >/dev/null"
	if _, err := stdin.RunWithInput(ctx, []string{aliasCommand}, storage.Key+"\n"+storage.Secret+"\n"); err != nil {
		return err
	}

	partSize := models.MinioClientPartSizeOption(size)
	checksum := ""
	delays := append([]time.Duration(nil), e18MinioUploadDelays...)
	for {
		uploadCommand := "docker exec " + partSize + " " + container + " mc cp" + checksum + " " +
			e18Escape(backupLocation) + " " + destination
		_, err := transport.Run(ctx, []string{uploadCommand})
		if err == nil {
			return nil
		}
		if r.e18MinioObjectHasSize(ctx, transport, storage, container, key, size) {
			return nil
		}
		if checksum == "" && strings.Contains(strings.ToLower(err.Error()), e18ChecksumRequiredError) {
			checksum = e18MinioChecksumOption

			continue
		}
		if len(delays) == 0 {
			return err
		}
		delay := delays[0]
		delays = delays[1:]
		if r.Sleep != nil {
			r.Sleep(delay)
		} else {
			time.Sleep(delay)
		}
		if r.e18MinioObjectHasSize(ctx, transport, storage, container, key, size) {
			return nil
		}
	}
}

// e18MinioClientEnvOptions is S3Storage::minioClientEnvOptions().
func e18MinioClientEnvOptions(storage E18Storage) string {
	options := "-e " + e18Escape("MC_REGION="+storage.Region)
	if storage.SkipTLSVerification {
		options += " -e MC_INSECURE=true"
	}

	return options
}

// e18MinioClientAliasOptions is S3Storage::minioClientAliasOptions().
func e18MinioClientAliasOptions(storage E18Storage) string {
	options := " --api S3v4"
	if !storage.UsePathStyle {
		options += " --path off"
	}

	return options
}

// e18UsesCurlTransfer is S3Storage::usesCurlTransfer().
func e18UsesCurlTransfer(storage E18Storage) bool {
	parsed, err := url.Parse(strings.TrimSpace(storage.Endpoint))
	if err != nil {
		return false
	}

	return strings.Trim(parsed.Path, "/") != ""
}

// e18MinioObjectHasSize is minioClientObjectHasSize().
func (r E18Run) e18MinioObjectHasSize(ctx context.Context, transport E18Transport, storage E18Storage, container, key string, size int64) bool {
	output, err := transport.Run(ctx, []string{"docker exec " + e18Escape(container) + " mc stat --json " +
		e18Escape("temporary/"+storage.Bucket+"/"+strings.TrimLeft(key, "/"))})
	if err != nil {
		return false
	}

	return e18MinioStatHasSize(output, size)
}

// e18MinioStatHasSize is S3Storage::minioClientStatHasSize().
func e18MinioStatHasSize(output string, size int64) bool {
	var stat struct {
		Status string `json:"status"`
		Type   string `json:"type"`
		Size   int64  `json:"size"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(output)), &stat); err != nil {
		return false
	}

	return stat.Status == "success" && stat.Type == "file" && stat.Size == size
}

// e18BaseName is PHP basename() for a POSIX path.
func e18BaseName(path string) string {
	trimmed := strings.TrimRight(path, "/")
	if index := strings.LastIndexByte(trimmed, '/'); index >= 0 {
		return trimmed[index+1:]
	}

	return trimmed
}
