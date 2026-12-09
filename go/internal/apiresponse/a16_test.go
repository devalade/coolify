package apiresponse_test

import (
	"testing"

	"go.laravel.com/crypt"

	"app/internal/apiresponse"
)

type a16Team struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type a16Settings struct {
	ID      int64                    `json:"id"`
	TeamID  int64                    `json:"team_id"`
	Enabled bool                     `json:"enabled" db:",default"`
	Name    *string                  `json:"name"`
	Secret  *crypt.Encrypted[string] `json:"-"`
	More    crypt.Encrypted[string]  `json:"-"`

	Team *a16Team `json:"team,omitzero" model:"belongs_to"`
}

// TestColumnsHidesSecretsUntilAsked proves the two serialization rules of the
// API: a column tagged json:"-" is a secret that is left out unless the token
// may read it, and a relationship is not part of the body.
func TestColumnsHidesSecretsUntilAsked(t *testing.T) {
	name := "Mailer"
	secret := crypt.Encrypted[string]{Value: "smtp-secret"}
	more := crypt.Encrypted[string]{Value: "api-key"}
	settings := a16Settings{
		ID:      4,
		TeamID:  10,
		Enabled: true,
		Name:    &name,
		Secret:  &secret,
		More:    more,
		Team:    &a16Team{ID: 10, Name: "Team Alpha"},
	}

	hidden := apiresponse.A16Columns(settings, false)
	if _, present := hidden["secret"]; present {
		t.Fatal("a secret is in the body without the sensitive ability")
	}
	if _, present := hidden["more"]; present {
		t.Fatal("an encrypted column is in the body without the sensitive ability")
	}
	if _, present := hidden["team"]; present {
		t.Fatal("a relationship is in the body")
	}
	if hidden["id"] != int64(4) || hidden["team_id"] != int64(10) || hidden["enabled"] != true {
		t.Fatalf("the columns are not the row: %v", hidden)
	}
	if value, present := hidden["name"]; !present {
		t.Fatalf("a nullable column was dropped: %v", hidden)
	} else if pointer, ok := value.(*string); !ok || pointer == nil || *pointer != "Mailer" {
		t.Fatalf("the nullable column is %v", value)
	}

	revealed := apiresponse.A16Columns(settings, true)
	if revealed["secret"] != "smtp-secret" {
		t.Fatalf("the secret was not revealed: %v", revealed)
	}
	if revealed["more"] != "api-key" {
		t.Fatalf("the encrypted column was not revealed: %v", revealed)
	}
}
