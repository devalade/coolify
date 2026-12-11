package servertransfer

import (
	"testing"

	"go.laravel.com/db"

	"app/models"
)

// TestE20fImportedNetworkAliasesAreStoredAsAJSONArray is the gate of the E-20f import fix: the bundle carries the
// aliases as a comma list, the model stores a JSON array, and the PHP deploy reads only the array. The importer
// handed the hook a pointer, so the hook skipped the column and the row kept the comma list.
func TestE20fImportedNetworkAliasesAreStoredAsAJSONArray(t *testing.T) {
	aliases := "whoami-alias, other alias"
	values := db.Values{"custom_network_aliases": &aliases}
	e20cTextForHook(values)

	application := models.Application{}
	if err := application.Updating(t.Context(), values); err != nil {
		t.Fatalf("Updating: %v", err)
	}
	got, _ := values["custom_network_aliases"].(*string)
	if got == nil || *got != `["whoami-alias","other-alias"]` {
		t.Fatalf("custom_network_aliases = %v", values["custom_network_aliases"])
	}
}
