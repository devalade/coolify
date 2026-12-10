package jobs

import (
	"context"
	"fmt"
	"net/netip"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"

	"app/internal/filedownload"
	"app/internal/remotefs"
)

type j03FakeSFTP struct{ presented string }

func (f j03FakeSFTP) List(context.Context, string, bool) ([]remotefs.Entry, error) { return nil, nil }
func (f j03FakeSFTP) PresentedHostKey() string                                     { return f.presented }
func (f j03FakeSFTP) Close() error                                                 { return nil }

// A background test never saves an SFTP host key: it keeps a saved key when the
// server presents another, and it leaves a storage without a key unusable until
// an admin validates it.
func TestJ03RevalidateNeverSavesASftpHostKey(t *testing.T) {
	_, ctx := j03Database(t)

	previousResolver, previousSFTP := filedownload.U23Resolver, filedownload.U23NewSFTP
	filedownload.U23Resolver = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	filedownload.U23NewSFTP = func(remotefs.SFTPOptions) filedownload.U23SFTP {
		return j03FakeSFTP{presented: "ssh-ed25519 AAAAotherkey"}
	}
	t.Cleanup(func() { filedownload.U23Resolver, filedownload.U23NewSFTP = previousResolver, previousSFTP })

	encryptedKey, err := crypt.EncryptString(ctx, "backup-user")
	if err != nil {
		t.Fatalf("encrypt the key: %v", err)
	}
	encryptedSecret, err := crypt.EncryptString(ctx, "box-password")
	if err != nil {
		t.Fatalf("encrypt the secret: %v", err)
	}
	for id, hostKey := range map[int64]any{1: "ssh-ed25519 AAAAsavedkey", 2: nil} {
		if err := db.Table("s3_storages").Insert(ctx, db.Values{
			"id": id, "uuid": fmt.Sprintf("j03sftp%017d", id), "name": fmt.Sprintf("sftp %d", id), "team_id": 1,
			"is_usable": false, "type": "sftp", "key": encryptedKey, "secret": encryptedSecret,
			"endpoint": "sftp://box.example.net:22/backups", "sftp_host_key": hostKey,
		}); err != nil {
			t.Fatalf("insert storage %d: %v", id, err)
		}
	}

	if err := (RevalidateUnusableS3Storages{}).Handle(ctx); err != nil {
		t.Fatalf("RevalidateUnusableS3Storages.Handle: %v", err)
	}

	for id, want := range map[int64]struct {
		hostKey string
		usable  bool
	}{1: {"ssh-ed25519 AAAAsavedkey", true}, 2: {"", false}} {
		hostKey, err := db.Table("s3_storages").WhereEq("id", id).Value[*string](ctx, "sftp_host_key")
		if err != nil {
			t.Fatalf("read the host key of storage %d: %v", id, err)
		}
		usable, err := db.Table("s3_storages").WhereEq("id", id).Value[bool](ctx, "is_usable")
		if err != nil {
			t.Fatalf("read is_usable of storage %d: %v", id, err)
		}
		got := ""
		if hostKey != nil {
			got = *hostKey
		}
		if got != want.hostKey || usable != want.usable {
			t.Fatalf("storage %d: host key %q usable %v, want %q usable %v", id, got, usable, want.hostKey, want.usable)
		}
	}
}
