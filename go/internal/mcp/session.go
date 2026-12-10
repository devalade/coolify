package mcp

import (
	"crypto/rand"
	"encoding/hex"
)

// newSessionID returns the id of a streamable HTTP session. The server keeps
// no session state: every request carries its token, so the id only lets a
// client that expects one continue.
func newSessionID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return ""
	}

	return hex.EncodeToString(id[:])
}
