package filedownload

// U-23: the connection test of a backup storage. The endpoint of a storage is
// typed by a team admin, so every address the test reaches goes through the
// outbound URL policy of the instance, as S3Storage::testConnection() applies
// SafeWebhookUrl in PHP.

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/internal/remotefs"
	"app/internal/secretmanagers"
	"app/models"
)

const u23ConnectTimeout = 15 * time.Second

// U23SFTP is the SFTP filesystem that a connection test lists and reads the
// presented host key from.
type U23SFTP interface {
	List(ctx context.Context, name string, deep bool) ([]remotefs.Entry, error)
	PresentedHostKey() string
	Close() error
}

var (
	// U23Resolver resolves the hosts of a storage. A test replaces it, so no
	// test sends a DNS query.
	U23Resolver secretmanagers.Resolver = secretmanagers.SystemResolver
	// U23Policy reads the outbound URL policy of the instance.
	U23Policy = secretmanagers.InstanceURLPolicy
	// U23NewSFTP opens the SFTP filesystem of a test. A test replaces it, so no
	// test starts an ssh client.
	U23NewSFTP = func(options remotefs.SFTPOptions) U23SFTP { return remotefs.NewSFTP(options) }

	u23Dial = (&net.Dialer{Timeout: u23ConnectTimeout}).DialContext
)

// U23StoragePolicy is the policy of the instance, plus the one exception of
// PHP's trustedInternalHosts(): the bundled MinIO storage may reach the
// coolify-minio container on the internal network.
func U23StoragePolicy(ctx context.Context, storage *models.S3Storage) secretmanagers.URLPolicy {
	policy := U23Policy(ctx)
	if storage.UUID != "minio" || u23EndpointHost(storage) != "coolify-minio" {
		return policy
	}

	policy.Allowlist = append(slices.Clone(policy.Allowlist), "coolify-minio")
	if bucket := strings.ToLower(strings.TrimSpace(u23Text(storage.Bucket))); bucket != "" {
		policy.Allowlist = append(policy.Allowlist, bucket+".coolify-minio")
	}

	return policy
}

// U23CheckEndpoint refuses an endpoint that points to a loopback, private,
// link-local, or reserved address, and returns the addresses that the
// connection may use. SFTP and FTPS hosts are checked as an https host is.
func U23CheckEndpoint(ctx context.Context, storage *models.S3Storage) (secretmanagers.Pin, error) {
	return u23CheckEndpoint(ctx, storage, U23StoragePolicy(ctx, storage))
}

func u23CheckEndpoint(ctx context.Context, storage *models.S3Storage, policy secretmanagers.URLPolicy) (secretmanagers.Pin, error) {
	endpoint := strings.TrimSpace(u23Text(storage.Endpoint))
	if endpoint == "" && storage.StorageType() == models.BackupStorageS3 {
		endpoint = "https://s3." + region(storage) + ".amazonaws.com"
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" {
		return secretmanagers.Pin{}, errors.New("the endpoint must be a valid URL")
	}
	parsed.Scheme = "https"

	return secretmanagers.ResolveExternalURL(ctx, parsed.String(), policy, U23Resolver)
}

// u23GuardedDial checks each connection like the endpoint: the host is
// resolved, every address must pass the policy, and only those addresses are
// dialed. A DNS change after the check, and a redirect to another host, reach
// nothing that the policy refuses.
func u23GuardedDial(policy secretmanagers.URLPolicy) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		pin, err := secretmanagers.ResolveExternalURL(ctx, "https://"+net.JoinHostPort(host, port), policy, U23Resolver)
		if err != nil {
			return nil, err
		}
		targets := []string{host}
		if len(pin.Addresses) > 0 {
			targets = targets[:0]
			for _, address := range pin.Addresses {
				targets = append(targets, address.String())
			}
		}

		var lastError error
		for _, target := range targets {
			connection, err := u23Dial(ctx, network, net.JoinHostPort(target, port))
			if err == nil {
				return connection, nil
			}
			lastError = err
		}

		return nil, lastError
	}
}

// u23HTTPClient is the client of a connection test: it dials only checked
// addresses and never follows a redirect.
func u23HTTPClient(storage *models.S3Storage, policy secretmanagers.URLPolicy) *http.Client {
	return guardedHTTPClient(storage, policy, 15*time.Second)
}

// guardedHTTPClient is the client of a storage request. A total of zero lets a
// download run as long as bytes keep coming; the header and the handshake
// still have their limits.
func guardedHTTPClient(storage *models.S3Storage, policy secretmanagers.URLPolicy, total time.Duration) *http.Client {
	return &http.Client{
		Timeout: total,
		Transport: &http.Transport{
			Proxy:                 nil,
			ForceAttemptHTTP2:     true,
			ResponseHeaderTimeout: 15 * time.Second,
			TLSHandshakeTimeout:   u23ConnectTimeout,
			DialContext:           u23GuardedDial(policy),
			TLSClientConfig:       &tls.Config{InsecureSkipVerify: storage.SkipTLSVerification}, //nolint:gosec // the storage setting asks for it
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// U23TestConnection proves that a storage answers. acceptNewHostKey is true
// when an admin validates the storage: an SFTP storage without a saved host
// key then saves the presented key. A background test refuses such a storage,
// so a reset or changed key is never trusted without the admin.
//
// A storage with an ID saves the key it pins. A storage without one is only
// tested.
func U23TestConnection(ctx context.Context, storage *models.S3Storage, acceptNewHostKey bool) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	policy := U23StoragePolicy(ctx, storage)
	pin, err := u23CheckEndpoint(ctx, storage, policy)
	if err != nil {
		if storage.StorageType() == models.BackupStorageS3 {
			return fmt.Errorf("S3 endpoint is not allowed: %w", err)
		}

		return fmt.Errorf("Storage settings are not allowed: %w", err)
	}
	address := ""
	if len(pin.Addresses) > 0 {
		address = pin.Addresses[0].String()
	}

	basePath, err := storage.BasePath()
	if err != nil {
		return err
	}
	host := u23EndpointHost(storage)
	port := storage.EndpointPort()
	if port == 0 {
		port = 22
	}

	switch storage.StorageType() {
	case models.BackupStorageSftp:
		return u23TestSFTP(ctx, storage, acceptNewHostKey, remotefs.SFTPOptions{
			Host:           host,
			Address:        address,
			Port:           port,
			Username:       storage.Key.Value,
			Password:       storage.Secret.Value,
			PinnedHostKey:  strings.TrimSpace(u23Text(storage.SftpHostKey)),
			Root:           basePath,
			ConnectTimeout: u23ConnectTimeout,
			StallTimeout:   u23ConnectTimeout,
		})
	case models.BackupStorageFtps:
		filesystem, err := remotefs.NewFTPS(remotefs.FTPSOptions{
			Host:           host,
			Port:           port,
			Username:       storage.Key.Value,
			Password:       storage.Secret.Value,
			Root:           basePath,
			PinnedIP:       address,
			ConnectTimeout: u23ConnectTimeout,
			RequestTimeout: u23ConnectTimeout,
			StallTimeout:   u23ConnectTimeout,
		})
		if err != nil {
			return err
		}
		_, err = filesystem.List(ctx, "", false)

		return err
	case models.BackupStorageWebdav:
		baseURL := u23Text(storage.Endpoint)
		if storage.Key.Value != "" {
			if parsed, err := url.Parse(baseURL); err == nil {
				parsed.User = url.UserPassword(storage.Key.Value, storage.Secret.Value)
				baseURL = parsed.String()
			}
		}
		client := u23HTTPClient(storage, policy)
		defer client.CloseIdleConnections()
		filesystem, err := remotefs.NewWebDAV(remotefs.WebDAVOptions{BaseURL: baseURL, Client: client})
		if err != nil {
			return err
		}
		_, err = filesystem.List(ctx, "", false)

		return err
	default:
		client := u23HTTPClient(storage, policy)
		defer client.CloseIdleConnections()

		return A16ListBucket(ctx, client, storage)
	}
}

func u23TestSFTP(ctx context.Context, storage *models.S3Storage, acceptNewHostKey bool, options remotefs.SFTPOptions) error {
	if options.PinnedHostKey == "" && !acceptNewHostKey {
		return errors.New(models.SftpHostKeyMissingMessage)
	}

	privateKey, err := storage.SftpPrivateKey(ctx)
	if err != nil {
		return err
	}
	if privateKey != nil && privateKey.PrivateKey != nil {
		options.PrivateKey = privateKey.PrivateKey.Value
	}

	filesystem := U23NewSFTP(options)
	defer func() { _ = filesystem.Close() }()
	if _, err := filesystem.List(ctx, "", false); err != nil {
		return err
	}
	if options.PinnedHostKey != "" {
		return nil
	}

	return u23PinHostKey(ctx, storage, filesystem.PresentedHostKey())
}

// u23PinHostKey saves the key of the first connection only while the saved
// storage still has the tested endpoint and no key, so a test that started
// before an endpoint change cannot save the key of the old server, and a key
// that an admin saved meanwhile stays.
func u23PinHostKey(ctx context.Context, storage *models.S3Storage, hostKey string) error {
	if hostKey == "" {
		return errors.New("The SFTP server did not present a host key.")
	}
	if storage.ID != 0 {
		saved, err := db.Table("s3_storages").
			WhereEq("id", storage.ID).
			WhereEq("endpoint", u23Text(storage.Endpoint)).
			WhereNull("sftp_host_key").
			Update(ctx, db.Values{"sftp_host_key": hostKey})
		if err != nil {
			return fmt.Errorf("save the host key of storage %d: %w", storage.ID, err)
		}
		if saved == 0 {
			return errors.New("The storage settings changed during the connection test. Validate the connection again.")
		}
	}
	storage.SftpHostKey = &hostKey

	return nil
}

func u23EndpointHost(storage *models.S3Storage) string {
	parsed, err := url.Parse(strings.TrimSpace(u23Text(storage.Endpoint)))
	if err != nil {
		return ""
	}

	return strings.ToLower(strings.Trim(parsed.Hostname(), "[]"))
}

func u23Text(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
