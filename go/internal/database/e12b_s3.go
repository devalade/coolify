package database

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/backup"
	"app/internal/docker"
	"app/models"
)

// E12bS3Objects answers the object lookup of an import from a storage: whether
// the key exists, its size, and the presigned URL that downloads it. The caller
// wires the storage (S3 over HTTP, SFTP, FTPS or WebDAV) because the engine does
// not talk to a provider itself.
type E12bS3Objects interface {
	Exists(ctx context.Context, key string) (bool, error)
	Size(ctx context.Context, key string) (int64, error)
	DownloadURL(ctx context.Context, key string) (string, error)
}

// E12bS3ImportCurlTTL is how long the presigned URL of a curl transfer is
// valid. S3 checks it when the request starts, so it covers the earlier
// transfers and the retries of the job (CURL_TRANSFER_URL_TTL_HOURS).
const E12bS3ImportCurlTTL = 24 * time.Hour

// E12bS3ImportCurlConfigPath is the curl config inside the helper container.
const E12bS3ImportCurlConfigPath = "/tmp/s3-transfer.curl"

// E12bS3Storage is the storage of an import, with plain decrypted credentials.
// The caller resolves it for the team and checks that it is usable.
type E12bS3Storage struct {
	Name   string
	Type   string // s3, sftp, ftps or webdav
	Bucket string
	// Endpoint is the URL of the storage. An S3 endpoint with a path (Supabase
	// Storage) needs a presigned download, because the MinIO client accepts only
	// scheme://host[:port].
	Endpoint string
	Region   string
	Key      string
	Secret   string
	// SkipTLSVerification turns off the certificate check of the helper.
	SkipTLSVerification bool
	// UsePathStyle addresses objects as endpoint/bucket/key. Nil keeps the
	// default of the storage settings, which is path-style.
	UsePathStyle *bool
	// PrivateKeyPEM logs an SFTP storage in with a key instead of a password.
	PrivateKeyPEM *string
	// HostKey is the saved SFTP host key that rclone must match.
	HostKey *string
	// ResolveEntries pins the endpoint host to its validated addresses, as
	// SafeWebhookUrl::minioClientResolveOptions does, "host:port=ip" each. The
	// caller resolves and validates them.
	ResolveEntries []string
}

// IsS3 reports whether the storage uses the MinIO client helper. A storage
// without a type is an S3 storage, as every storage was before other types.
func (s E12bS3Storage) IsS3() bool {
	return s.Type == "" || s.Type == "s3"
}

// UsesPathStyle reports whether the storage addresses objects as
// endpoint/bucket/key.
func (s E12bS3Storage) UsesPathStyle() bool {
	return s.UsePathStyle == nil || *s.UsePathStyle
}

// E12bS3ImportHTTPSizeTimeout is the timeout of the HEAD request that reads the
// size of the object.
const E12bS3ImportHTTPSizeTimeout = 60 * time.Second

// E12bNewS3Objects is the HTTP object store of an S3 storage: a presigned HEAD
// for the lookup and a presigned GET for the download.
func E12bNewS3Objects(storage E12bS3Storage, now time.Time, client *http.Client) (E12bS3Objects, error) {
	if !storage.IsS3() {
		return nil, fmt.Errorf("the %s storage %s does not use S3 requests", storage.Type, storage.Name)
	}
	if _, err := storage.e12bTarget(); err != nil {
		return nil, err
	}
	if client == nil {
		client = &http.Client{Timeout: E12bS3ImportHTTPSizeTimeout}
	}

	return e12bS3HTTPObjects{storage: storage, now: now, client: client}, nil
}

type e12bS3HTTPObjects struct {
	storage E12bS3Storage
	now     time.Time
	client  *http.Client
}

func (o e12bS3HTTPObjects) Exists(ctx context.Context, key string) (bool, error) {
	presigned, err := e12bPresign(http.MethodHead, o.storage, key, o.now, E12bS3ImportCurlTTL)
	if err != nil {
		return false, err
	}
	response, err := o.head(ctx, presigned)
	if err != nil {
		return false, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if response.StatusCode >= 300 {
		return false, fmt.Errorf("read the S3 object %s: %s", key, response.Status)
	}

	return true, nil
}

func (o e12bS3HTTPObjects) Size(ctx context.Context, key string) (int64, error) {
	presigned, err := e12bPresign(http.MethodHead, o.storage, key, o.now, E12bS3ImportCurlTTL)
	if err != nil {
		return 0, err
	}
	response, err := o.head(ctx, presigned)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 300 {
		return 0, fmt.Errorf("read the S3 object %s: %s", key, response.Status)
	}
	size, err := strconv.ParseInt(response.Header.Get("Content-Length"), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("read the size of the S3 object %s: %w", key, err)
	}

	return size, nil
}

func (o e12bS3HTTPObjects) DownloadURL(_ context.Context, key string) (string, error) {
	return E12bPresignDownload(o.storage, key, o.now, E12bS3ImportCurlTTL)
}

func (o e12bS3HTTPObjects) head(ctx context.Context, presigned string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, presigned, nil)
	if err != nil {
		return nil, err
	}

	return o.client.Do(request)
}

// e12bStorageCommands downloads the S3 backup into a helper container and
// streams it into the database container, the way startImport() does for an s3
// source.
func e12bStorageCommands(ctx context.Context, transport ImportTransport, resource ImportResource, source ImportSource, options ImportOptions, cleanup *ImportCleanup) ([]string, error) {
	storage := options.S3Storage
	if storage == nil || (storage.IsS3() && !e12bValidS3BucketName(storage.Bucket)) {
		return nil, NewImportError("S3 storage was not found or has an invalid bucket.", 422)
	}
	key := strings.TrimLeft(source.Path, "/")
	if err := e12bAssertS3Path(key); err != nil {
		return nil, err
	}
	if !options.AllowAnySourcePath && !e12bAllowsSourcePath(resource, key, options.TeamID) {
		return nil, NewImportError(DatabaseImportOwnBackupsOnly, 403)
	}

	network := options.Network
	if network == "" {
		network = "coolify"
	}
	options.Network = network
	if options.Now.IsZero() {
		options.Now = time.Now().UTC()
	}

	objects := options.S3Objects
	if objects == nil {
		created, err := E12bNewS3Objects(*storage, options.Now, nil)
		if err != nil {
			return nil, err
		}
		objects = created
	}
	exists, err := objects.Exists(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("read the S3 backup %s: %w", key, err)
	}
	if !exists {
		return nil, NewImportError("The S3 backup was not found or exceeds the 10 GiB limit.", 422)
	}
	size, err := objects.Size(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("read the size of the S3 backup %s: %w", key, err)
	}
	if size > DatabaseImportMaxBytes {
		return nil, NewImportError("The S3 backup was not found or exceeds the 10 GiB limit.", 422)
	}

	helper := "s3-restore-" + options.OperationID
	var download string
	nonRoot := resource.Server.IsNonRoot()
	if storage.IsS3() {
		download, err = e12bStartS3Helper(ctx, transport, objects, *storage, options, helper, key, nonRoot)
	} else {
		download, err = e12bStartRcloneHelper(ctx, transport, *storage, options, helper, key, nonRoot)
	}
	if err != nil {
		return nil, err
	}
	cleanup.ContainerName = helper

	commands := []string{download}
	commands = append(commands, e12StreamFromHelper(helper, resource.Container, DatabaseImportContainerPath(options.OperationID))...)
	commands = append(commands, "docker rm -f "+docker.EscapeShellValue(helper)+" 2>/dev/null || true")

	return commands, nil
}

// e12bStartS3Helper starts the MinIO client helper and returns the command that
// downloads the object to /tmp/restore in it. The S3 keys go to mc through the
// stdin of a separate SSH process, so they are in the arguments of no process.
// A failed start removes the helper.
func e12bStartS3Helper(ctx context.Context, transport ImportTransport, objects E12bS3Objects, storage E12bS3Storage, options ImportOptions, helper, key string, nonRoot bool) (string, error) {
	if options.HelperImage == "" {
		return "", errors.New("an S3 database import needs the helper image")
	}
	start := []string{
		"docker rm -f " + docker.EscapeShellValue(helper) + " 2>/dev/null || true",
		"docker run -d --network " + docker.EscapeShellValue(options.Network) + " --name " + docker.EscapeShellValue(helper) +
			" " + e12bMinioClientEnvOptions(storage) + " " + docker.EscapeShellValue(options.HelperImage) + " sleep 86400",
	}
	if _, err := transport.Run(ctx, start); err != nil {
		e12bRemoveHelper(ctx, transport, helper)

		return "", NewImportError("Unable to start the S3 restore helper.", 422)
	}

	if e12bUsesCurlTransfer(storage) {
		command, err := e12bPrepareCurlDownload(ctx, transport, objects, options, helper, key, nonRoot)
		if err != nil {
			e12bRemoveHelper(ctx, transport, helper)

			return "", NewImportError("Unable to start the S3 restore helper.", 422)
		}

		return command, nil
	}

	stdin, ok := transport.(E12bImportStdinTransport)
	if !ok {
		e12bRemoveHelper(ctx, transport, helper)

		return "", errors.New("the transport cannot write the S3 credentials over stdin")
	}
	resolve := e12bMinioClientResolveOptions(ctx, transport, storage, options)
	alias := "docker exec -i " + docker.EscapeShellValue(helper) + " mc alias set" + resolve +
		e12bMinioClientAliasOptions(storage) + " s3temp " + docker.EscapeShellValue(storage.Endpoint) + " >/dev/null"
	if _, err := stdin.RunWithInput(ctx, []string{alias}, storage.Key+"\n"+storage.Secret+"\n"); err != nil {
		e12bRemoveHelper(ctx, transport, helper)

		return "", NewImportError("Unable to start the S3 restore helper.", 422)
	}

	return "docker exec " + docker.EscapeShellValue(helper) + " mc cp" + resolve + " " +
		docker.EscapeShellValue("s3temp/"+storage.Bucket+"/"+key) + " /tmp/restore", nil
}

// e12bPrepareCurlDownload writes the curl config of a presigned download into
// the helper through the stdin of the SSH process, so the URL is in the
// arguments of no process on the server.
func e12bPrepareCurlDownload(ctx context.Context, transport ImportTransport, objects E12bS3Objects, options ImportOptions, helper, key string, nonRoot bool) (string, error) {
	stdin, ok := transport.(E12bImportStdinTransport)
	if !ok {
		return "", errors.New("the transport cannot write the curl config over stdin")
	}
	presigned, err := objects.DownloadURL(ctx, key)
	if err != nil {
		return "", fmt.Errorf("presign the S3 backup %s: %w", key, err)
	}
	remoteCommand := e12bSudo(nonRoot) + "docker exec -i " + docker.EscapeShellValue(helper) +
		" sh -c " + docker.EscapeShellValue("umask 077 && cat > "+E12bS3ImportCurlConfigPath)
	if _, err := stdin.RunWithInput(ctx, []string{remoteCommand}, e12bCurlConfig(options.S3Storage, presigned)); err != nil {
		return "", NewImportError("Unable to start the S3 restore helper.", 422)
	}

	return "docker exec " + docker.EscapeShellValue(helper) + " curl --config " + E12bS3ImportCurlConfigPath, nil
}

// e12bCurlConfig is the curl config of a presigned download: the URL, quiet
// output, the target file, and the address pin and TLS setting of the storage.
func e12bCurlConfig(storage *E12bS3Storage, presigned string) string {
	lines := []string{
		"url = " + e12bCurlConfigValue(presigned),
		"silent",
		"show-error",
		"output = " + e12bCurlConfigValue("/tmp/restore"),
		"fail",
	}
	if storage != nil && len(storage.ResolveEntries) > 0 {
		lines = append(lines, "resolve = "+e12bCurlConfigValue(e12bCurlResolveValue(storage.ResolveEntries)))
	}
	if storage != nil && storage.SkipTLSVerification {
		lines = append(lines, "insecure")
	}

	return strings.Join(lines, "\n") + "\n"
}

// e12bCurlResolveValue joins the pinned addresses of the endpoint into the
// host:port:addr[,addr] value of a curl resolve line.
func e12bCurlResolveValue(entries []string) string {
	hostPort, _, _ := strings.Cut(entries[0], "=")
	addresses := make([]string, 0, len(entries))
	for _, entry := range entries {
		_, address, _ := strings.Cut(entry, "=")
		if strings.Contains(address, ":") {
			address = "[" + address + "]"
		}
		addresses = append(addresses, address)
	}

	return hostPort + ":" + strings.Join(addresses, ",")
}

func e12bCurlConfigValue(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}

// e12bSudo is the sudo prefix of a non-root SSH user.
func e12bSudo(nonRoot bool) string {
	if nonRoot {
		return "sudo "
	}

	return ""
}

// e12bRemoveHelper removes a helper container of a start that failed.
func e12bRemoveHelper(ctx context.Context, transport ImportTransport, helper string) {
	_, _ = transport.Run(ctx, []string{"docker rm -f " + docker.EscapeShellValue(helper) + " 2>/dev/null || true"})
}

// e12bMinioClientEnvOptions is S3Storage::minioClientEnvOptions(): MC_REGION
// makes mc sign for the region of the storage, and MC_INSECURE turns off its
// certificate check.
func e12bMinioClientEnvOptions(storage E12bS3Storage) string {
	options := "-e " + docker.EscapeShellValue("MC_REGION="+storage.Region)
	if storage.SkipTLSVerification {
		options += " -e MC_INSECURE=true"
	}

	return options
}

// e12bMinioClientAliasOptions is S3Storage::minioClientAliasOptions(): S3v4
// signing, and virtual-hosted-style URLs for a storage that is not path-style.
func e12bMinioClientAliasOptions(storage E12bS3Storage) string {
	options := " --api S3v4"
	if !storage.UsesPathStyle() {
		options += " --path off"
	}

	return options
}

// e12bMinioClientResolveOptions is S3Storage::minioClientResolveOptions(): the
// mc --resolve option that pins the endpoint host to one validated address.
// With several addresses, a helper container connects to each one, IPv4 first,
// and mc gets the first that answers.
func e12bMinioClientResolveOptions(ctx context.Context, transport ImportTransport, storage E12bS3Storage, options ImportOptions) string {
	entries := storage.ResolveEntries
	if len(entries) == 0 {
		return ""
	}
	entry := entries[0]
	if len(entries) > 1 && options.HelperImage != "" {
		addresses := make([]string, 0, len(entries))
		for _, candidate := range entries {
			_, address, _ := strings.Cut(candidate, "=")
			addresses = append(addresses, docker.EscapeShellValue(address))
		}
		port := ""
		if hostPort, _, found := strings.Cut(entries[0], "="); found {
			if _, after, cut := strings.Cut(hostPort, ":"); cut {
				port = after
			}
		}
		probe := "for ip in " + strings.Join(addresses, " ") + "; do"
		probe += ` if timeout 5 bash -c "exec 3<>/dev/tcp/$ip/` + port + `" 2>/dev/null; then echo "$ip"; exit 0; fi;`
		probe += " done"
		output, err := transport.Run(ctx, []string{
			"docker run --rm --network " + docker.EscapeShellValue(options.Network) + " " +
				docker.EscapeShellValue(options.HelperImage) + " bash -c " + docker.EscapeShellValue(probe),
		})
		if err == nil {
			reachable := strings.TrimSpace(output)
			for index, candidate := range entries {
				_, address, _ := strings.Cut(candidate, "=")
				if address == reachable {
					entry = entries[index]

					break
				}
			}
		}
	}

	return " --resolve " + docker.EscapeShellValue(entry)
}

// e12bUsesCurlTransfer is S3Storage::usesCurlTransfer(): an endpoint with a path
// (Supabase Storage) needs curl with a presigned URL instead of the MinIO
// client.
func e12bUsesCurlTransfer(storage E12bS3Storage) bool {
	parsed, err := url.Parse(strings.TrimSpace(storage.Endpoint))
	if err != nil {
		return false
	}

	return storage.IsS3() && strings.Trim(parsed.Path, "/") != ""
}

// e12bStartRcloneHelper starts an rclone container for an SFTP, FTPS or WebDAV
// storage, writes its config over stdin, and returns the download command.
func e12bStartRcloneHelper(ctx context.Context, transport ImportTransport, storage E12bS3Storage, options ImportOptions, helper, key string, nonRoot bool) (string, error) {
	if options.RcloneImage == "" {
		return "", errors.New("a database import from a storage needs the rclone image")
	}
	start := []string{
		"docker rm -f " + docker.EscapeShellValue(helper) + " >/dev/null 2>&1 || true",
		"docker run -d --rm --name " + docker.EscapeShellValue(helper) + " --label " + backup.RcloneContainerLabel +
			" --network " + docker.EscapeShellValue(options.Network) + " --entrypoint sleep " +
			docker.EscapeShellValue(options.RcloneImage) + " 86400 >/dev/null",
	}
	if _, err := transport.Run(ctx, start); err != nil {
		_, _ = transport.Run(ctx, []string{"docker rm -f " + docker.EscapeShellValue(helper) + " >/dev/null 2>&1 || true"})

		return "", NewImportError("Unable to start the restore helper.", 422)
	}

	config, err := e12bRcloneConfig(storage)
	if err != nil {
		_, _ = transport.Run(ctx, []string{"docker rm -f " + docker.EscapeShellValue(helper) + " >/dev/null 2>&1 || true"})

		return "", NewImportError("Unable to start the restore helper.", 422)
	}
	stdin, ok := transport.(E12bImportStdinTransport)
	if !ok {
		_, _ = transport.Run(ctx, []string{"docker rm -f " + docker.EscapeShellValue(helper) + " >/dev/null 2>&1 || true"})

		return "", errors.New("the transport cannot write the rclone config over stdin")
	}
	writeConfig := e12bSudo(nonRoot) + "docker exec -i " + docker.EscapeShellValue(helper) +
		" sh -c " + docker.EscapeShellValue("umask 077 && cat > "+backup.RcloneConfigPath)
	if _, err := stdin.RunWithInput(ctx, []string{writeConfig}, config); err != nil {
		_, _ = transport.Run(ctx, []string{"docker rm -f " + docker.EscapeShellValue(helper) + " >/dev/null 2>&1 || true"})

		return "", NewImportError("Unable to start the restore helper.", 422)
	}

	remotePath, err := e12bRcloneRemotePath(storage, key)
	if err != nil {
		return "", err
	}

	return "docker exec " + docker.EscapeShellValue(helper) + " rclone --config " + backup.RcloneConfigPath +
		" --contimeout 15s copyto " + docker.EscapeShellValue(remotePath) + " /tmp/restore", nil
}

// e12bRcloneConfig is S3Storage::rcloneConfig() for the storages that the MinIO
// client does not serve.
func e12bRcloneConfig(storage E12bS3Storage) (string, error) {
	options := [][2]string{}
	switch storage.Type {
	case "sftp":
		if storage.HostKey == nil {
			return "", errors.New("the SFTP host key of this storage is not saved yet")
		}
		options = append(options,
			[2]string{"type", "sftp"},
			[2]string{"host", e12bEndpointHost(storage.Endpoint)},
			[2]string{"port", strconv.Itoa(e12bEndpointPort(storage))},
			[2]string{"shell_type", "none"},
			[2]string{"host_keys", *storage.HostKey},
		)
	case "ftps":
		options = append(options,
			[2]string{"type", "ftp"},
			[2]string{"host", e12bEndpointHost(storage.Endpoint)},
			[2]string{"port", strconv.Itoa(e12bEndpointPort(storage))},
			[2]string{"explicit_tls", "true"},
		)
	case "webdav":
		options = append(options,
			[2]string{"type", "webdav"},
			[2]string{"url", storage.Endpoint},
			[2]string{"vendor", "other"},
		)
	default:
		return "", fmt.Errorf("the %s storage %s does not use rclone", storage.Type, storage.Name)
	}
	options = append(options, [2]string{"user", storage.Key})
	if storage.PrivateKeyPEM != nil {
		key := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(*storage.PrivateKeyPEM), "\r\n", "\n"), "\n", `\n`)
		options = append(options, [2]string{"key_pem", key})
	} else {
		options = append(options, [2]string{"pass", e12bRcloneObscure(storage.Secret)})
	}

	var config strings.Builder
	config.WriteString("[" + models.RcloneRemote + "]\n")
	for _, option := range options {
		if e12bHasControlCharacters(option[1]) {
			return "", fmt.Errorf("the storage %s must not contain control characters", option[0])
		}
		config.WriteString(option[0] + " = " + option[1] + "\n")
	}

	return config.String(), nil
}

// e12bRcloneRemotePath is S3Storage::rcloneRemotePath(): the object path below
// the base path of the endpoint, or below the base URL of a WebDAV share.
func e12bRcloneRemotePath(storage E12bS3Storage, file string) (string, error) {
	file = strings.TrimLeft(file, "/")
	base := ""
	if storage.Type != "webdav" {
		parsed, err := url.Parse(strings.TrimSpace(storage.Endpoint))
		if err != nil {
			return "", fmt.Errorf("read the storage path of %s: %w", storage.Name, err)
		}
		decoded, err := url.PathUnescape(parsed.Path)
		if err != nil {
			decoded = parsed.Path
		}
		base = strings.TrimRight(decoded, "/")
		if e12bHasControlCharacters(base) {
			return "", errors.New("the storage path must not contain control characters")
		}
	}

	return models.RcloneRemote + ":" + strings.TrimPrefix(base+"/"+file, "/"), nil
}

// e12bRcloneObscure hides a password as `rclone obscure` does. It only hides the
// password from a casual look at the config file; it is not encryption.
func e12bRcloneObscure(value string) string {
	return models.RcloneObscure(value)
}

func e12bEndpointHost(endpoint string) string {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return ""
	}

	return strings.Trim(parsed.Hostname(), "[]")
}

func e12bEndpointPort(storage E12bS3Storage) int {
	if parsed, err := url.Parse(strings.TrimSpace(storage.Endpoint)); err == nil && parsed.Port() != "" {
		if port, err := strconv.Atoi(parsed.Port()); err == nil {
			return port
		}
	}
	if storage.Type == "sftp" {
		return 22
	}

	return 21
}

func e12bHasControlCharacters(value string) bool {
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return true
		}
	}

	return false
}

// e12bAssertS3Path refuses an S3 key that a shell could read as more than a
// file name, or that has no allowed backup extension.
func e12bAssertS3Path(path string) error {
	if path == "" || e12UnsafeServerPath.MatchString(path) || !backup.HasAllowedExtension(e12bBaseName(path)) {
		return NewImportError("The S3 path is invalid.", 422)
	}

	return nil
}

// e12bAllowsSourcePath is StartDatabaseImport::allowsSourcePath() for a caller
// without write access on the whole team: only the backups of this database are
// importable. S3 keys are the local backup path without the leading slash.
func e12bAllowsSourcePath(resource ImportResource, path string, teamID int64) bool {
	if teamID < 0 {
		return false
	}
	suffix := resource.UUID
	if resource.IsServiceDatabase {
		suffix = resource.Name + "-" + resource.ServiceUUID
	}
	pattern := `^` + regexp.QuoteMeta(backup.E18BackupRoot+"/databases/") + `[^/]*-` + regexp.QuoteMeta(strconv.FormatInt(teamID, 10)) +
		`/[^/]*-` + regexp.QuoteMeta(suffix) + `/[^/]+$`
	matcher, err := regexp.Compile(pattern)
	if err != nil {
		return false
	}

	return matcher.MatchString("/" + strings.TrimLeft(path, "/"))
}

func e12bBaseName(path string) string {
	trimmed := strings.TrimRight(path, "/")
	if index := strings.LastIndexByte(trimmed, '/'); index >= 0 {
		return trimmed[index+1:]
	}

	return trimmed
}

// e12bValidS3BucketName is ValidationPatterns::isValidS3BucketName().
func e12bValidS3BucketName(value string) bool {
	if len(value) < 3 || len(value) > 63 || !e12bBucketName.MatchString(value) {
		return false
	}
	if strings.Contains(value, "..") || strings.Contains(value, ".-") || strings.Contains(value, "-.") {
		return false
	}

	return !e12bIsIPv4(value)
}

var e12bBucketName = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9.-]*[A-Za-z0-9]\z`)

func e12bIsIPv4(value string) bool {
	parsed := net.ParseIP(value)

	return parsed != nil && !strings.Contains(value, ":")
}

// E12bImportStdinTransport is an ImportTransport that can also write the standard
// input of a remote process, for a credential or a presigned URL that must not
// appear in the arguments of a process.
type E12bImportStdinTransport interface {
	ImportTransport
	RunWithInput(ctx context.Context, lines []string, input string) (string, error)
}
