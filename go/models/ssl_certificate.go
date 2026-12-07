package models

import (
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
)

// StandaloneMongodbMorphName is the resource_type that a MongoDB database
// stores, which reads its certificate from one combined server.pem file.
const StandaloneMongodbMorphName = `App\Models\StandaloneMongodb`

// SslCertificate is a certificate that the proxy or a database of a server
// uses. The certificate and its key are encrypted; the private key never
// leaves the server.
type SslCertificate struct {
	ID                      int64                    `json:"id"`
	SSLCertificate          *crypt.Encrypted[string] `json:"-" db:"ssl_certificate"`
	SSLPrivateKey           *crypt.Encrypted[string] `json:"-" db:"ssl_private_key"`
	ConfigurationDir        *string                  `json:"configuration_dir"`
	MountPath               *string                  `json:"mount_path"`
	ResourceType            *string                  `json:"resource_type"`
	ResourceID              *int64                   `json:"resource_id"`
	ServerID                int64                    `json:"server_id"`
	CommonName              string                   `json:"common_name"`
	SubjectAlternativeNames *db.JSON[[]string]       `json:"subject_alternative_names"`
	ValidUntil              time.Time                `json:"valid_until"`
	IsCaCertificate         bool                     `json:"is_ca_certificate" db:"is_ca_certificate,default"`
	CreatedAt               *time.Time               `json:"created_at"`
	UpdatedAt               *time.Time               `json:"updated_at"`

	Server *Server `json:"server,omitzero" model:"belongs_to"`
}

// RequiresPemKeyFile reports whether the resource reads its certificate and
// key from one combined server.pem file instead of separate server.crt and
// server.key files. MongoDB needs the combined file.
func (c *SslCertificate) RequiresPemKeyFile() bool {
	return c.ResourceType != nil && *c.ResourceType == StandaloneMongodbMorphName
}
