package imagescan

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strings"

	"app/models"
)

// SecurityActionType is what fixes a relevant finding of a scanned image
// (spec 15.5). The order of the values is the order the actions are listed.
type SecurityActionType string

const (
	SecurityActionUpdateImage         SecurityActionType = "update_image"
	SecurityActionPullLatest          SecurityActionType = "pull_latest"
	SecurityActionChangeBase          SecurityActionType = "change_base"
	SecurityActionRebuild             SecurityActionType = "rebuild"
	SecurityActionUpgradeInDockerfile SecurityActionType = "upgrade_in_dockerfile"
	SecurityActionUpgradePackage      SecurityActionType = "upgrade_package"
	SecurityActionRebuildInCI         SecurityActionType = "rebuild_in_ci"
)

// e21dActionTypes is SecurityActionType::cases() in order.
var e21dActionTypes = []SecurityActionType{
	SecurityActionUpdateImage,
	SecurityActionPullLatest,
	SecurityActionChangeBase,
	SecurityActionRebuild,
	SecurityActionUpgradeInDockerfile,
	SecurityActionUpgradePackage,
	SecurityActionRebuildInCI,
}

// e21dActionRank is the position of an action type in the list.
func e21dActionRank(actionType SecurityActionType) int {
	for index, candidate := range e21dActionTypes {
		if candidate == actionType {
			return index
		}
	}

	return len(e21dActionTypes)
}

// SecurityActionPart is one image of a merged service update: the owner
// (morph type and key), the scanned image, and the candidate ref.
type SecurityActionPart struct {
	OwnerType string  `json:"owner_type"`
	OwnerID   any     `json:"owner_id"`
	Image     *string `json:"image"`
	Ref       *string `json:"ref"`
}

// ToArray is the stored shape of a part.
func (p SecurityActionPart) ToArray() map[string]any {
	return map[string]any{
		"owner_type": p.OwnerType,
		"owner_id":   p.OwnerID,
		"image":      e21dOptionalString(p.Image),
		"ref":        e21dOptionalString(p.Ref),
	}
}

// SecurityAction is one action that fixes relevant findings of a scanned image
// (spec 15.5).
type SecurityAction struct {
	Type     SecurityActionType
	Sentence string
	// Target is the tag (update_image, pull_latest), the new base image
	// (change_base), or the package.
	Target *string
	// Copy is the text for the copy button: `FROM {new}` or `{package} {fixed_in}`.
	Copy     *string
	FixedIDs []string
	// Button is true when Coolify can do it with a button. Callers still authorize.
	Button bool
	Image  *string
	Ref    *string
	// Parts is set on an update_image that merges the images of several
	// applications or databases of a service.
	Parts []SecurityActionPart
}

// ToArray is the stored shape of an action.
func (a SecurityAction) ToArray() map[string]any {
	fixedIDs := make([]any, 0, len(a.FixedIDs))
	for _, id := range a.FixedIDs {
		fixedIDs = append(fixedIDs, id)
	}
	parts := make([]any, 0, len(a.Parts))
	for _, part := range a.Parts {
		parts = append(parts, part.ToArray())
	}

	return map[string]any{
		"type":      string(a.Type),
		"sentence":  a.Sentence,
		"target":    e21dOptionalString(a.Target),
		"copy":      e21dOptionalString(a.Copy),
		"fixed_ids": fixedIDs,
		"button":    a.Button,
		"image":     e21dOptionalString(a.Image),
		"ref":       e21dOptionalString(a.Ref),
		"parts":     parts,
	}
}

// SecurityActionFromArray reads a stored action. It returns false for data
// whose type is not an action.
func SecurityActionFromArray(data map[string]any) (SecurityAction, bool) {
	actionType := SecurityActionType(e21dString(data, "type"))
	valid := false
	for _, candidate := range e21dActionTypes {
		if candidate == actionType {
			valid = true

			break
		}
	}
	if !valid {
		return SecurityAction{}, false
	}

	fixedIDs := []string{}
	for _, id := range e21dSlice(data["fixed_ids"]) {
		if text, ok := e21dStringValue(id); ok {
			fixedIDs = append(fixedIDs, text)
		}
	}
	parts := []SecurityActionPart{}
	for _, raw := range e21dSlice(data["parts"]) {
		part, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		parts = append(parts, SecurityActionPart{
			OwnerType: e21dString(part, "owner_type"),
			OwnerID:   part["owner_id"],
			Image:     e21dOptionalStringField(part, "image"),
			Ref:       e21dOptionalStringField(part, "ref"),
		})
	}

	return SecurityAction{
		Type:     actionType,
		Sentence: e21dString(data, "sentence"),
		Target:   e21dOptionalStringField(data, "target"),
		Copy:     e21dOptionalStringField(data, "copy"),
		FixedIDs: fixedIDs,
		Button:   e21Bool(data["button"]),
		Image:    e21dOptionalStringField(data, "image"),
		Ref:      e21dOptionalStringField(data, "ref"),
		Parts:    parts,
	}, true
}

// E21dCardKey is the stable key of an action: its type, the image and
// candidate, and every part of a merged update. PHP hashes the json_encode()
// of the same list, which escapes slashes, so the port does too.
func E21dCardKey(action SecurityAction) string {
	parts := make([]any, 0, len(action.Parts))
	for _, part := range action.Parts {
		parts = append(parts, []any{part.OwnerType, e21dAnyString(part.OwnerID), e21dOptionalString(part.Ref)})
	}
	encoded, err := json.Marshal([]any{
		string(action.Type),
		e21dOptionalString(action.Image),
		e21dOptionalString(action.Ref),
		e21dOptionalString(action.Target),
		parts,
	})
	if err != nil {
		return ""
	}
	sum := sha1.Sum([]byte(strings.ReplaceAll(string(encoded), "/", `\/`)))
	hash := hex.EncodeToString(sum[:])
	if len(hash) > 16 {
		hash = hash[:16]
	}

	return hash
}

// e21dServerTransferredAway reads `transfer.status` from the server metadata.
func e21dServerTransferredAway(server *models.Server) bool {
	if server == nil || server.ServerMetadata == nil {
		return false
	}
	transfer, ok := server.ServerMetadata.V["transfer"].(map[string]any)
	if !ok {
		return false
	}

	return transfer["status"] == "transferred"
}
