// Package filedownload ports the optional S3 path of file browser downloads.
// A managed server uploads straight to S3 with a presigned URL and the browser
// downloads from S3, so the file never passes through the Coolify host.
package filedownload

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/model"

	"app/internal/containerfiles"
	"app/models"
)

const (
	// Prefix is the object key prefix of a file browser download.
	Prefix = "coolify-file-downloads/"
	// LifecycleRuleID is the id of the auto-delete lifecycle rule.
	LifecycleRuleID = "coolify-file-downloads"
	// LinkTTLMinutes is the life of a download link. S3 checks the time when a
	// download starts, so a started download finishes after the link expires.
	LinkTTLMinutes = 15
	// ObjectTTLHours is the life of an object, until the delete job runs.
	ObjectTTLHours = 6
	// MaxSize is the largest single S3 PUT, 5 GiB.
	MaxSize = 5 * 1024 * 1024 * 1024
)

// ObjectKey is the key of a new download object: the prefix and 48 random
// characters, like Str::random(48).
func ObjectKey() (string, error) {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	key := make([]byte, 48)
	buffer := make([]byte, 1)
	for i := range key {
		for {
			if _, err := rand.Read(buffer); err != nil {
				return "", fmt.Errorf("generate a download object key: %w", err)
			}
			// 248 is the largest multiple of 62 below 256, so every letter stays
			// as likely as the others.
			if int(buffer[0]) < 248 {
				key[i] = alphabet[int(buffer[0])%len(alphabet)]

				break
			}
		}
	}

	return Prefix + string(key), nil
}

// ContentDisposition is the header that makes the browser save the file with
// its name, with an ASCII fallback and the UTF-8 name.
func ContentDisposition(name string) string {
	// PHP replaces each byte that is not ASCII alphanumeric, ".", "_" or "-",
	// so one multi-byte character becomes several underscores.
	var fallback strings.Builder
	for i := 0; i < len(name); i++ {
		char := name[i]
		if (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') ||
			char == '.' || char == '_' || char == '-' {
			fallback.WriteByte(char)
		} else {
			fallback.WriteByte('_')
		}
	}
	if fallback.Len() == 0 {
		fallback.WriteString("download")
	}

	return `attachment; filename="` + fallback.String() + `"; filename*=UTF-8''` + awsEscape(name)
}

// BuildHostFileSizeCommand prints the size of a file on the server host.
func BuildHostFileSizeCommand(path string) (string, error) {
	if err := containerfiles.ValidatePath(path, "download path"); err != nil {
		return "", err
	}
	escaped := containerfiles.ShellArgument(path)

	return "sh -c " + containerfiles.ShellArgument("if [ -f "+escaped+" ]; then stat -L -c %s "+escaped+"; fi"), nil
}

// CommandRunner runs one command on a server.
type CommandRunner interface {
	RunLines(ctx context.Context, lines []string, options containerfiles.RemoteOptions) (string, error)
}

// HostFileSize is the size of a file on the server host, or nil when it does
// not exist.
func HostFileSize(ctx context.Context, runner CommandRunner, path string) (*int64, error) {
	command, err := BuildHostFileSizeCommand(path)
	if err != nil {
		return nil, err
	}
	output, err := runner.RunLines(ctx, []string{command}, containerfiles.RemoteOptions{})
	if err != nil {
		return nil, err
	}
	size := strings.TrimSpace(output)
	if !digits(size) {
		return nil, nil
	}
	value, err := strconv.ParseInt(size, 10, 64)
	if err != nil {
		return nil, nil
	}

	return &value, nil
}

// BuildHostFileUploadCommand PUTs a file on the server host to a presigned URL.
func BuildHostFileUploadCommand(path, uploadURL string, headers [][2]string) (string, error) {
	if err := containerfiles.ValidatePath(path, "download path"); err != nil {
		return "", err
	}

	return "sh -c " + containerfiles.ShellArgument("curl -fsS --retry 2 "+containerfiles.CurlHeaderArgs(headers)+
		" -T "+containerfiles.ShellArgument(path)+" "+containerfiles.ShellArgument(uploadURL)), nil
}

func digits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}

// ConfiguredStorage is the instance storage of file browser downloads, or nil
// when the instance has none.
func ConfiguredStorage(ctx context.Context) (*models.S3Storage, error) {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return nil, err
	}
	if settings.FileDownloadS3StorageID == nil || *settings.FileDownloadS3StorageID == 0 {
		return nil, nil
	}
	storage, err := model.Find[models.S3Storage](ctx, *settings.FileDownloadS3StorageID)
	if err != nil {
		return nil, nil
	}
	if storage.TeamID != 0 || !storage.IsS3() || !storage.IsUsable {
		return nil, nil
	}

	return &storage, nil
}

// UploadURL is a presigned PUT for one object key, with the headers that the
// server must send.
func UploadURL(storage *models.S3Storage, key, downloadName string, now time.Time) (string, [][2]string, error) {
	target, err := resolve(storage)
	if err != nil {
		return "", nil, err
	}
	headers := [][2]string{{"Content-Disposition", ContentDisposition(downloadName)}}
	signed := map[string]string{}
	for _, header := range headers {
		signed[header[0]] = header[1]
	}
	query := target.signer(now).presign(http.MethodPut, target.path(key), url.Values{}, signed, time.Hour)

	return target.objectURL(key, query), headers, nil
}

// DownloadURL is a presigned GET for one object key.
func DownloadURL(storage *models.S3Storage, key string, now time.Time) (string, error) {
	target, err := resolve(storage)
	if err != nil {
		return "", err
	}
	query := target.signer(now).presign(http.MethodGet, target.path(key), url.Values{}, nil, LinkTTLMinutes*time.Minute)

	return target.objectURL(key, query), nil
}

// Delete removes one object.
func Delete(ctx context.Context, client *http.Client, storage *models.S3Storage, key string) error {
	target, err := resolve(storage)
	if err != nil {
		return err
	}
	request := target.signer(time.Now()).signedRequest(http.MethodDelete, target.path(key), url.Values{}, nil)
	if request == nil {
		return errors.New("build the S3 delete request")
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 300 && response.StatusCode != http.StatusNotFound {
		return s3Error(response)
	}

	return nil
}

// EnsureLifecycleRule adds or replaces the rule that deletes download objects
// after one day. S3 lifecycle rules have a one-day minimum, so this is only a
// safety net for the six-hour delete job. Other rules on the bucket are kept.
func EnsureLifecycleRule(ctx context.Context, client *http.Client, storage *models.S3Storage) error {
	bucket := bucketName(storage)
	target, err := resolve(storage)
	if err != nil {
		return lifecycleError(bucket, err)
	}

	rules, err := getLifecycleRules(ctx, client, target)
	if err != nil {
		return lifecycleError(bucket, err)
	}
	kept := make([]string, 0, len(rules))
	for _, rule := range rules {
		if !bytes.Contains([]byte(rule), []byte("<ID>"+LifecycleRuleID+"</ID>")) {
			kept = append(kept, rule)
		}
	}
	kept = append(kept, "<Rule><ID>"+LifecycleRuleID+"</ID><Filter><Prefix>"+Prefix+
		"</Prefix></Filter><Status>Enabled</Status><Expiration><Days>1</Days></Expiration></Rule>")
	body := []byte("<LifecycleConfiguration>" + strings.Join(kept, "") + "</LifecycleConfiguration>")

	values := url.Values{"lifecycle": {""}}
	request := target.signer(time.Now()).signedRequest(http.MethodPut, target.bucketPath(), values, body)
	if request == nil {
		return lifecycleError(bucket, errors.New("build the S3 lifecycle request"))
	}
	response, err := client.Do(request)
	if err != nil {
		return lifecycleError(bucket, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 300 {
		return lifecycleError(bucket, s3Error(response))
	}

	return nil
}

func lifecycleError(bucket string, err error) error {
	return fmt.Errorf("Could not add the auto-delete lifecycle rule to bucket %q. The S3 provider must support lifecycle rules, and the key must be allowed to change them. Error: %w", bucket, err)
}

// getLifecycleRules returns the committed rules as raw XML, so an unknown rule
// survives the round trip.
func getLifecycleRules(ctx context.Context, client *http.Client, target objectTarget) ([]string, error) {
	values := url.Values{"lifecycle": {""}}
	request := target.signer(time.Now()).signedRequest(http.MethodGet, target.bucketPath(), values, nil)
	if request == nil {
		return nil, errors.New("build the S3 lifecycle request")
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 300 {
		code, err := s3ErrorCode(response)
		if code == "NoSuchLifecycleConfiguration" {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}

		return nil, fmt.Errorf("S3 answered %d", response.StatusCode)
	}

	return splitRules(response.Body)
}

var lifecycleRuleElement = regexp.MustCompile(`(?s)<Rule>.*?</Rule>`)

// splitRules keeps the raw bytes of every top-level Rule element, so a rule
// that this port does not know survives the round trip unchanged.
func splitRules(body io.Reader) ([]string, error) {
	content, err := io.ReadAll(io.LimitReader(body, 4*1024*1024))
	if err != nil {
		return nil, err
	}

	return lifecycleRuleElement.FindAllString(string(content), -1), nil
}

// EnsureBucketIsPrivate refuses a bucket that lets anonymous users list its
// objects and an endpoint that only Coolify can reach.
func EnsureBucketIsPrivate(ctx context.Context, client *http.Client, storage *models.S3Storage) error {
	name := storage.Name
	if len(trustedInternalHosts(storage)) > 0 {
		return fmt.Errorf("%q uses an internal Docker host name. Your servers and browsers cannot reach it. Use an S3 endpoint with a public or LAN address.", name)
	}

	target, err := resolve(storage)
	if err != nil {
		return connectError(name, err)
	}
	values := url.Values{"list-type": {"2"}, "prefix": {Prefix}, "max-keys": {"1"}}
	request := target.anonymousRequest(http.MethodGet, target.bucketPath(), values)
	if request == nil {
		return connectError(name, errors.New("build the S3 list request"))
	}
	response, err := client.Do(request)
	if err != nil {
		return connectError(name, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 300 {
		return nil
	}

	return fmt.Errorf("Bucket %q allows anonymous listing. Make the bucket private before you use it for file downloads.", bucketName(storage))
}

func connectError(name string, err error) error {
	return fmt.Errorf("Could not connect to %q. Check the endpoint. Your servers and browsers must reach it too. Error: %w", name, err)
}

func trustedInternalHosts(storage *models.S3Storage) []string {
	if storage.UUID == "minio" && storage.Endpoint != nil {
		if parsed, err := url.Parse(strings.TrimSpace(*storage.Endpoint)); err == nil && parsed.Hostname() == "coolify-minio" {
			return []string{"coolify-minio"}
		}
	}

	return nil
}

// HTTPClient is the client of the storage: no proxy, a 15 second connect and
// request timeout, and the stored TLS setting.
func HTTPClient(storage *models.S3Storage) *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			Proxy:                 nil,
			ForceAttemptHTTP2:     true,
			ResponseHeaderTimeout: 15 * time.Second,
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
			TLSClientConfig:       &tls.Config{InsecureSkipVerify: storage.SkipTLSVerification}, //nolint:gosec // the storage setting asks for it
		},
	}
}

// objectTarget is one storage resolved to a scheme, host and bucket address.
type objectTarget struct {
	scheme      string
	host        string
	bucket      string
	pathStyle   bool
	credentials Credentials
	region      string
}

func resolve(storage *models.S3Storage) (objectTarget, error) {
	bucket := bucketName(storage)
	if bucket == "" {
		return objectTarget{}, errors.New("the S3 storage has no bucket")
	}
	endpoint := ""
	if storage.Endpoint != nil {
		endpoint = strings.TrimSpace(*storage.Endpoint)
	}
	if endpoint == "" {
		endpoint = "https://s3." + region(storage) + ".amazonaws.com"
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" {
		return objectTarget{}, fmt.Errorf("the S3 endpoint %q is not a URL", endpoint)
	}
	scheme := parsed.Scheme
	if scheme == "" {
		scheme = "https"
	}
	host := parsed.Host
	pathStyle := storage.UsesPathStyleEndpoint()
	if !pathStyle {
		host = bucket + "." + host
	}

	return objectTarget{
		scheme:      scheme,
		host:        host,
		bucket:      bucket,
		pathStyle:   pathStyle,
		credentials: Credentials{Key: storage.Key.Value, Secret: storage.Secret.Value},
		region:      region(storage),
	}, nil
}

func (t objectTarget) signer(now time.Time) signer {
	return signer{credentials: t.credentials, region: t.region, scheme: t.scheme, host: t.host, now: now}
}

// path is the address of one object.
func (t objectTarget) path(key string) string {
	if t.pathStyle {
		return "/" + t.bucket + "/" + strings.TrimLeft(key, "/")
	}

	return "/" + strings.TrimLeft(key, "/")
}

// bucketPath is the address of the bucket itself.
func (t objectTarget) bucketPath() string {
	if t.pathStyle {
		return "/" + t.bucket
	}

	return "/"
}

// objectURL is the full presigned URL of one object.
func (t objectTarget) objectURL(key, query string) string {
	return t.scheme + "://" + t.host + awsEscapePath(t.path(key)) + "?" + query
}

func (t objectTarget) anonymousRequest(method, path string, values url.Values) *http.Request {
	request, err := http.NewRequest(method, t.scheme+"://"+t.host+path+querySuffix(values), nil)
	if err != nil {
		return nil
	}

	return request
}

func bucketName(storage *models.S3Storage) string {
	if storage.Bucket == nil {
		return ""
	}

	return strings.TrimSpace(*storage.Bucket)
}

func region(storage *models.S3Storage) string {
	if strings.TrimSpace(storage.Region) == "" {
		return "us-east-1"
	}

	return strings.TrimSpace(storage.Region)
}

// s3Error is the error of a failed S3 request, with the code if the body has
// one.
func s3Error(response *http.Response) error {
	code, err := s3ErrorCode(response)
	if err != nil {
		return err
	}
	if code == "" {
		return fmt.Errorf("S3 answered %d", response.StatusCode)
	}

	return errors.New(code)
}

func s3ErrorCode(response *http.Response) (string, error) {
	body, err := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	if err != nil {
		return "", err
	}
	var payload struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	if err := xml.Unmarshal(body, &payload); err != nil {
		if response.StatusCode >= 300 {
			return "", fmt.Errorf("S3 answered %d", response.StatusCode)
		}

		return "", nil
	}
	if payload.Message != "" && payload.Code == "" {
		return "", errors.New(payload.Message)
	}

	return payload.Code, nil
}
