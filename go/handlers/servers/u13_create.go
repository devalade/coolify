package servers

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	cryptossh "golang.org/x/crypto/ssh"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

// U13StoreRequest is the "Connect a server" form of App\Livewire\Server\New\ByIp.
type U13StoreRequest struct {
	Name         *string `json:"name"`
	Description  *string `json:"description"`
	IP           *string `json:"ip"`
	User         *string `json:"user"`
	Port         *int32  `json:"port"`
	PrivateKeyID *int64  `json:"private_key_id"`
	ServerRole   *string `json:"server_role"`
	ScanImages   *string `json:"scan_images"`
}

func (f *U13StoreRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.IP, rule.Required),
		rule.Field(&f.User, rule.Required),
		rule.Field(&f.Port, rule.Required, rule.Between[int32](1, 65535)),
		rule.Field(&f.PrivateKeyID, rule.Required),
		rule.Field(&f.ServerRole, rule.Required, rule.In(
			string(models.ServerRoleDeployment),
			string(models.ServerRoleBuild),
			string(models.ServerRoleBoth),
		)),
	)
}

// U13Store answers POST /servers: create the server of the manual form and open
// its page.
func U13Store(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	if response := u13RequireCreate(r, teamID); response != nil {
		return response
	}

	form, err := r.Validate[U13StoreRequest]()
	if err != nil {
		return web.Fail(err)
	}
	name := strings.TrimSpace(u13String(form.Name))
	if message := u13ValidServerName(name); message != "" {
		return web.Invalid("name", message)
	}
	description := strings.TrimSpace(u13String(form.Description))
	if message := u13ValidDescription(description); message != "" {
		return web.Invalid("description", message)
	}
	address := strings.TrimSpace(u13String(form.IP))
	if message := u13ValidServerAddress(address); message != "" {
		return web.Invalid("ip", message)
	}
	user := strings.TrimSpace(u13String(form.User))
	if message := u13ValidUsername(user); message != "" {
		return web.Invalid("user", message)
	}
	role := models.ServerRole(u13String(form.ServerRole))
	if role != models.ServerRoleDeployment && role != models.ServerRoleBuild && role != models.ServerRoleBoth {
		return web.Invalid("server_role", "The selected Server Role is invalid.")
	}

	ip := models.NormalizeServerIP(address)
	port := int32(22)
	if form.Port != nil {
		port = *form.Port
	}
	inUse, err := models.SSHEndpointInUse(r.Context(), &ip, &port, nil)
	if err != nil {
		return web.Fail(err)
	}
	if inUse {
		u13FlashToast(r, "error", "A server with this IP/Domain and SSH port already exists.")

		return web.Back()
	}

	privateKey, err := u13FindPrivateKey(r.Context(), teamID, *form.PrivateKeyID)
	if err != nil {
		return web.Fail(err)
	}
	if privateKey == nil {
		return web.Invalid("private_key_id", "The selected Private Key is invalid.")
	}
	if a03EnsureServerCapacity(r.Context(), teamID) != nil {
		u13FlashToast(r, "error", "You have reached the server limit for your subscription.")

		return web.Back()
	}

	server := models.Server{
		Name:         name,
		IP:           ip,
		Port:         port,
		User:         user,
		TeamID:       teamID,
		PrivateKeyID: privateKey.ID,
	}
	if description != "" {
		server.Description = &description
	}

	scanImages := form.ScanImages != nil && *form.ScanImages == "on"
	err = db.Transaction(r.Context(), func(ctx context.Context) error {
		if err := model.Create(ctx, &server); err != nil {
			return err
		}
		proxy := &db.JSON[map[string]any]{V: map[string]any{
			"type":             string(models.ProxyTraefik),
			"status":           "exited",
			"redirect_enabled": true,
		}}
		if err := models.F14Update(ctx, &server, db.Values{"proxy": proxy}); err != nil {
			return err
		}
		if err := a03CreateServerSettings(ctx, &server, role); err != nil {
			return err
		}
		if err := a03CreateServerDefaults(ctx, &server); err != nil {
			return err
		}
		if scanImages {
			settings, err := a03SettingsOf(ctx, server.ID)
			if err != nil {
				return err
			}

			return models.F14Update(ctx, settings, db.Values{"is_image_scan_enabled": true})
		}

		return nil
	})
	if err != nil {
		return web.Fail(fmt.Errorf("create server %q of team %d: %w", name, teamID, err))
	}

	u13FlashToast(r, "success", "Server created successfully.")

	return web.Redirect("/server/" + server.UUID)
}

// U13PrivateKeyStoreRequest is the "Add Private Key Manually" form.
type U13PrivateKeyStoreRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Value       *string `json:"value"`
}

func (f *U13PrivateKeyStoreRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required),
		rule.Field(&f.Value, rule.Required),
	)
}

// U13PrivateKeyStore answers POST /servers/keys: the manual key of the new
// server page and of the private key page.
func U13PrivateKeyStore(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	if err := auth.Authorize(r.Context(), policies.CreatePrivateKey(teamID)); err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[U13PrivateKeyStoreRequest]()
	if err != nil {
		return web.Fail(err)
	}
	name := strings.TrimSpace(u13String(form.Name))
	if message := u13ValidServerName(name); message != "" {
		return web.Invalid("name", message)
	}
	value := strings.TrimSpace(u13String(form.Value))
	if message := models.PrivateKeyValidationError(value, true); message != "" {
		return web.Invalid("value", message)
	}

	key, err := u13StorePrivateKey(r.Context(), teamID, name, strings.TrimSpace(u13String(form.Description)), value)
	if err != nil {
		return u13PrivateKeyFailure(r, err)
	}
	u13FlashToast(r, "success", "Private key created successfully.")
	r.Session().Flash(u13SelectedKeySessionKey, key.ID)

	return web.Back()
}

// U13PrivateKeyGenerateRequest is the "Generate ED25519 / RSA" action.
type U13PrivateKeyGenerateRequest struct {
	Type string `json:"type"`
}

func (f *U13PrivateKeyGenerateRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Type, rule.Required, rule.In("ed25519", "rsa")),
	)
}

// U13PrivateKeyGenerate answers POST /servers/keys/generate.
func U13PrivateKeyGenerate(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	if err := auth.Authorize(r.Context(), policies.CreatePrivateKey(teamID)); err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[U13PrivateKeyGenerateRequest]()
	if err != nil {
		return web.Fail(err)
	}

	value, err := u13GenerateKeyPair(form.Type)
	if err != nil {
		return web.Fail(err)
	}
	key, err := u13StorePrivateKey(r.Context(), teamID, "server-"+strings.ToLower(str.Random(8)), "Created by Coolify", value)
	if err != nil {
		return u13PrivateKeyFailure(r, err)
	}
	u13FlashToast(r, "success", "Private key created successfully.")
	r.Session().Flash(u13SelectedKeySessionKey, key.ID)

	return web.Back()
}

// u13StorePrivateKey writes the key row and its file. A failed file write rolls
// the row back, as PrivateKey::createAndStore does in a transaction.
func u13StorePrivateKey(ctx context.Context, teamID int64, name, description, value string) (*models.PrivateKey, error) {
	key := models.PrivateKey{
		Name:   name,
		TeamID: teamID,
		PrivateKey: &crypt.Encrypted[string]{
			Value: value,
		},
	}
	if description != "" {
		key.Description = &description
	}

	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := model.Create(ctx, &key); err != nil {
			return err
		}

		return u13WritePrivateKeyFile(ctx, &key)
	})
	if err != nil {
		return nil, err
	}

	return &key, nil
}

// u13WritePrivateKeyFile stores the key where the SSH runner reads it.
func u13WritePrivateKeyFile(ctx context.Context, key *models.PrivateKey) error {
	directory := u13KeysDir(ctx)
	path := filepath.Join(directory, "ssh_key@"+key.UUID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create the SSH key directory: %w", err)
	}
	if key.PrivateKey == nil {
		return models.ErrInvalidPrivateKey
	}
	if err := os.WriteFile(path, []byte(key.PrivateKey.Value), 0o600); err != nil {
		return fmt.Errorf("write SSH key %d: %w", key.ID, err)
	}

	return nil
}

// u13PrivateKeyFailure answers a failed key creation. A duplicate key is a
// validation error on the pasted value, as the PHP model refuses it.
func u13PrivateKeyFailure(r *web.Request, err error) *web.Response {
	switch {
	case errors.Is(err, models.ErrDuplicatePrivateKey):
		return web.Invalid("value", "This private key already exists in this team.")
	case errors.Is(err, models.ErrInvalidPrivateKey):
		return web.Invalid("value", "The private key is invalid. Paste an unencrypted private key, not a public key or a certificate.")
	default:
		return web.Fail(err)
	}
}

// u13FindPrivateKey loads a key of the team.
func u13FindPrivateKey(ctx context.Context, teamID, id int64) (*models.PrivateKey, error) {
	key, err := model.Query[models.PrivateKey]().WhereEq("team_id", teamID).WhereEq("id", id).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load private key %d of team %d: %w", id, teamID, err)
	}

	return &key, nil
}

// u13GenerateKeyPair creates the private key that the PHP helper
// generateSSHKey creates: an OpenSSH Ed25519 key, or a PKCS1 RSA 4096 key.
func u13GenerateKeyPair(kind string) (string, error) {
	switch kind {
	case "ed25519":
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return "", fmt.Errorf("generate an ED25519 key: %w", err)
		}
		block, err := cryptossh.MarshalPrivateKey(private, "")
		if err != nil {
			return "", fmt.Errorf("encode the ED25519 key: %w", err)
		}

		return string(pem.EncodeToMemory(block)), nil
	case "rsa":
		private, err := rsa.GenerateKey(rand.Reader, 4096)
		if err != nil {
			return "", fmt.Errorf("generate an RSA key: %w", err)
		}

		return string(pem.EncodeToMemory(&pem.Block{
			Type:  "RSA PRIVATE KEY",
			Bytes: x509.MarshalPKCS1PrivateKey(private),
		})), nil
	default:
		return "", fmt.Errorf("unsupported key type %q", kind)
	}
}
