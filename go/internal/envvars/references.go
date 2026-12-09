package envvars

import (
	"regexp"
	"strings"
)

// RemoteSecretPattern matches a {{vault.KEY}} reference to a remote secret
// manager value. The namespace is provider-neutral on purpose and stays
// distinct from the shared variable syntax.
var RemoteSecretPattern = regexp.MustCompile(`{{\s*vault\.([A-Za-z0-9_]+)\s*}}`)

// ContainsRemoteSecret is RemoteSecretReferences::containsReference().
func ContainsRemoteSecret(value string) bool {
	return trimPHP(value) != "" && RemoteSecretPattern.MatchString(value)
}

// RemoteSecretKeys is RemoteSecretReferences::referencedKeys(): the referenced
// keys, unique, in order of appearance.
func RemoteSecretKeys(value string) []string {
	if trimPHP(value) == "" {
		return []string{}
	}

	keys := []string{}
	seen := map[string]bool{}
	for _, match := range RemoteSecretPattern.FindAllStringSubmatch(value, -1) {
		if seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		keys = append(keys, match[1])
	}

	return keys
}

// SubstituteRemoteSecrets is RemoteSecretReferences::substitute(): every
// reference replaced by its value. A key missing from the map stays as written,
// so collect it with MissingRemoteSecrets() first.
func SubstituteRemoteSecrets(value string, secrets map[string]string) string {
	return RemoteSecretPattern.ReplaceAllStringFunc(value, func(reference string) string {
		key := RemoteSecretPattern.FindStringSubmatch(reference)[1]
		if secret, ok := secrets[key]; ok {
			return secret
		}

		return reference
	})
}

// MissingRemoteSecrets is RemoteSecretReferences::missingKeys(): the referenced
// keys that the map does not hold.
func MissingRemoteSecrets(value string, secrets map[string]string) []string {
	missing := []string{}
	for _, key := range RemoteSecretKeys(value) {
		if _, ok := secrets[key]; !ok {
			missing = append(missing, key)
		}
	}

	return missing
}

// SharedReferenceTypes are the scopes that a {{type.KEY}} reference can name.
var SharedReferenceTypes = []string{"team", "project", "environment", "server"}

// SharedReferencePattern is the only parser of shared variable references. Every
// caller uses it, so they all find the same references in a value.
var SharedReferencePattern = regexp.MustCompile(`{{\s*(\w+)\.([^}\s]+)\s*}}`)

// SharedReference is one {{type.KEY}} reference and its exact text.
type SharedReference struct {
	Text string
	Type string
	Key  string
}

// SharedReferences returns the shared variable references of a value in order,
// including repeated ones.
func SharedReferences(value string) []SharedReference {
	matches := SharedReferencePattern.FindAllStringSubmatch(value, -1)
	references := make([]SharedReference, 0, len(matches))
	for _, match := range matches {
		references = append(references, SharedReference{Text: match[0], Type: match[1], Key: match[2]})
	}

	return references
}

// ResolveShared is resolveSharedEnvironmentVariables(): it trims the value and
// replaces every reference of a known scope whose lookup returns a value. An
// unknown scope and an unresolved reference stay as written.
func ResolveShared(value string, lookup func(reference SharedReference) (string, bool)) string {
	if value == "" {
		return value
	}
	trimmed := trimPHP(value)

	for _, reference := range SharedReferences(trimmed) {
		if !knownSharedType(reference.Type) {
			continue
		}
		if resolved, ok := lookup(reference); ok {
			trimmed = strings.ReplaceAll(trimmed, reference.Text, resolved)
		}
	}

	return trimmed
}

// IsSharedReference reports whether a value references a shared variable, such
// as {{team.DATABASE_PASSWORD}}.
func IsSharedReference(value string) bool {
	return trimPHP(value) != "" && SharedReferencePattern.MatchString(trimPHP(value))
}

func knownSharedType(name string) bool {
	for _, candidate := range SharedReferenceTypes {
		if candidate == name {
			return true
		}
	}

	return false
}
