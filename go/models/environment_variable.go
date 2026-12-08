package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// ApplicationMorphName is the resourceable_type that an environment variable
// of an application stores. The morph map itself arrives with M-16.
const ApplicationMorphName = `App\Models\Application`

// CurrentApplicationVersion is the last-resort version that an environment
// variable records, the default of the PHP column.
const CurrentApplicationVersion = "4.0.0-beta.239"

// Shared variable scopes that a {{type.KEY}} reference can name.
const (
	SharedVariableTypeTeam        = "team"
	SharedVariableTypeProject     = "project"
	SharedVariableTypeEnvironment = "environment"
	SharedVariableTypeServer      = "server"
)

var sharedVariableTypes = []string{
	SharedVariableTypeTeam,
	SharedVariableTypeProject,
	SharedVariableTypeEnvironment,
	SharedVariableTypeServer,
}

// BuildpackControlVariablePrefixes are the keys that configure a build pack.
var BuildpackControlVariablePrefixes = []string{"NIXPACKS_", "RAILPACK_"}

// RuntimeBuildpackControlVariables are buildpack control variables that the
// built image reads when the container starts.
var RuntimeBuildpackControlVariables = []string{
	"NIXPACKS_PHP_ROOT_DIR",
	"NIXPACKS_PHP_FALLBACK_PATH",
	"NIXPACKS_SPA_OUTPUT_DIR",
	"RAILPACK_SKIP_MIGRATIONS",
}

// GeneratedMagicVariableCommands are SERVICE_<COMMAND>_<NAME> commands whose
// value the compose parser generates.
var GeneratedMagicVariableCommands = []string{
	"PASSWORD", "PASSWORD_64", "PASSWORDWITHSYMBOLS", "PASSWORDWITHSYMBOLS_64",
	"BASE64", "BASE64_32", "BASE64_64", "BASE64_128",
	"REALBASE64", "REALBASE64_32", "REALBASE64_64", "REALBASE64_128",
	"HEX_32", "HEX_64", "HEX_128",
	"USER", "LOWERCASEUSER", "SUPABASEANON", "SUPABASESERVICE",
}

var (
	// ErrInvalidEnvironmentVariableKey is returned for a key that the PHP
	// key setter refuses.
	ErrInvalidEnvironmentVariableKey = errors.New("the key must start with a letter or underscore and may only contain letters, numbers, underscores, and dots")

	// ErrEnvironmentVariableValueHasNUL is returned for a value that holds a
	// NUL byte, which a container cannot start with.
	ErrEnvironmentVariableValueHasNUL = errors.New("the value cannot contain a NUL character")

	// ErrEnvironmentVariableExists is returned when another variable of the
	// same resource, preview flag and key is stored first.
	ErrEnvironmentVariableExists = errors.New("the environment variable already exists")

	environmentVariableKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)
	sharedReferencePattern        = regexp.MustCompile(`\{\{\s*(\w+)\.([^}\s]+)\s*\}\}`)
	sharedValuePattern            = regexp.MustCompile(`(?s)^\{\{\s*(?:` + strings.Join(sharedVariableTypes, "|") + `)\..*\}\}$`)
	phpSerializedStringPattern    = regexp.MustCompile(`^s:(\d+):"`)
)

// EnvironmentVariable is one key and value of a resource. Its value is stored
// encrypted and its preview flag separates the variables of a pull request
// preview from those of the application.
//
// The value column holds encrypt(serialize(value)), because the PHP accessor
// decrypts it with decrypt() instead of the encrypted cast. Value therefore
// keeps the serialized plaintext, and PlainValue reads the plain one.
type EnvironmentVariable struct {
	ID                  int64                    `json:"id"`
	Key                 string                   `json:"key"`
	Value               *crypt.Encrypted[string] `json:"-" db:"value"`
	IsPreview           bool                     `json:"is_preview" db:"is_preview,default"`
	CreatedAt           *time.Time               `json:"created_at"`
	UpdatedAt           *time.Time               `json:"updated_at"`
	IsShownOnce         bool                     `json:"is_shown_once" db:"is_shown_once,default"`
	IsMultiline         bool                     `json:"is_multiline" db:"is_multiline,default"`
	Version             string                   `json:"version" db:"version,default"`
	IsLiteral           bool                     `json:"is_literal" db:"is_literal,default"`
	UUID                string                   `json:"uuid"`
	Order               *int32                   `json:"order"`
	IsRequired          bool                     `json:"is_required" db:"is_required,default"`
	IsShared            bool                     `json:"is_shared" db:"is_shared,default"`
	ResourceableType    *string                  `json:"resourceable_type"`
	ResourceableID      *int64                   `json:"resourceable_id"`
	IsRuntime           bool                     `json:"is_runtime" db:"is_runtime,default"`
	IsBuildtime         bool                     `json:"is_buildtime" db:"is_buildtime,default"`
	Comment             *string                  `json:"comment"`
	UsesLegacyEscaping  bool                     `json:"uses_legacy_escaping" db:"uses_legacy_escaping,default"`
	PreserveComposeNull bool                     `json:"preserve_compose_null" db:"preserve_compose_null,default"`
}

// SharedVariableScope is the environment, project, team and server whose
// shared variables a {{type.KEY}} reference resolves against.
type SharedVariableScope struct {
	EnvironmentID int64
	ProjectID     int64
	TeamID        int64
	ServerID      *int64
}

// Creating gives the row its public id and version, applies the PHP key and
// value setters, keeps a locked value locked, and copies the variable to the
// preview set of an application.
func (v *EnvironmentVariable) Creating(ctx context.Context) error {
	v.UUID = ensurePublicID(v.UUID)
	v.Version = EnvironmentVariableVersion()

	key, err := ValidateEnvironmentVariableKey(v.Key)
	if err != nil {
		return err
	}
	v.Key = key

	if v.Value != nil {
		plain := m06PHPUnserializeString(v.Value.Value)
		plain = m06WithoutEdgeLineBreaks(plain)
		if err := rejectEnvironmentVariableValueNUL(plain); err != nil {
			return err
		}
		v.Value.Value = m06PHPSerializeString(plain)
	}
	if v.PreserveComposeNull && v.Value != nil {
		v.PreserveComposeNull = false
	}
	// The flag columns default to true, and a false default-tagged value is
	// left out of an insert, so a new row records the PHP default.
	if !v.IsRuntime {
		v.IsRuntime = true
	}
	if !v.IsBuildtime {
		v.IsBuildtime = true
	}
	value := v.PlainValue()
	v.IsShared = IsSharedVariableReference(&value)
	if err := m06LockEnvironmentVariableKey(ctx, v); err != nil {
		return err
	}

	return m06CreatePreviewCopy(ctx, v)
}

// Updating applies the saving hook to a write: a locked value stays locked, the
// key and value go through the PHP setters, and is_shared follows the value.
func (v *EnvironmentVariable) Updating(ctx context.Context, values db.Values) error {
	if v.IsShownOnce {
		values["is_shown_once"] = true
	}

	if raw, changed := values["key"]; changed {
		key, ok := raw.(string)
		if !ok {
			return ErrInvalidEnvironmentVariableKey
		}
		normalized, err := ValidateEnvironmentVariableKey(key)
		if err != nil {
			return err
		}
		values["key"] = normalized
	}

	if raw, changed := values["value"]; changed {
		plain, isNull, ok := m06ValueString(raw)
		if !ok {
			return fmt.Errorf("the value column holds %T, not an environment value", raw)
		}
		if !isNull {
			plain = m06WithoutEdgeLineBreaks(m06PHPUnserializeString(plain))
			if err := rejectEnvironmentVariableValueNUL(plain); err != nil {
				return err
			}
			if v.PreserveComposeNull {
				values["preserve_compose_null"] = false
			}
		}
		values["value"] = m06NullString(m06PHPSerializeString(plain), isNull)
		values["is_shared"] = !isNull && IsSharedVariableReference(&plain)
	}

	if v.PreserveComposeNull {
		if raw, changed := values["value"]; changed {
			if _, isNull, _ := m06ValueString(raw); !isNull {
				values["preserve_compose_null"] = false
			}
		}
	}

	return nil
}

// EnvironmentVariableVersion is the version a new variable records, the value
// of config('constants.coolify.version') in PHP.
func EnvironmentVariableVersion() string {
	if version := os.Getenv("COOLIFY_VERSION"); version != "" {
		return version
	}

	var release struct {
		Stable struct {
			Coolify string `json:"coolify"`
		} `json:"stable"`
	}
	path := filepath.Join(laravelconfig.Root(), "..", "release.json")
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &release); err == nil && release.Stable.Coolify != "" {
			return release.Stable.Coolify
		}
	}

	return CurrentApplicationVersion
}

// NormalizeEnvironmentVariableKey trims a submitted key.
func NormalizeEnvironmentVariableKey(value string) string {
	return strings.TrimSpace(value)
}

// IsValidEnvironmentVariableKey reports whether a key matches the PHP pattern.
func IsValidEnvironmentVariableKey(value string) bool {
	return environmentVariableKeyPattern.MatchString(value)
}

// ValidateEnvironmentVariableKey trims a key and refuses one that the PHP key
// setter refuses.
func ValidateEnvironmentVariableKey(value string) (string, error) {
	key := NormalizeEnvironmentVariableKey(value)
	if !IsValidEnvironmentVariableKey(key) {
		return "", ErrInvalidEnvironmentVariableKey
	}

	return key, nil
}

// rejectEnvironmentVariableValueNUL refuses a value that a container cannot
// start with.
func rejectEnvironmentVariableValueNUL(value string) error {
	if strings.Contains(value, "\x00") {
		return ErrEnvironmentVariableValueHasNUL
	}

	return nil
}

// EnvironmentVariablesForResourceKey lists the variables of one resource and
// preview flag that carry a key.
func EnvironmentVariablesForResourceKey(resourceType string, resourceID int64, isPreview bool, key string) *model.Builder[EnvironmentVariable] {
	return model.Query[EnvironmentVariable]().
		WhereEq("resourceable_type", resourceType).
		WhereEq("resourceable_id", resourceID).
		WhereEq("is_preview", isPreview).
		WhereEq("key", key)
}

// EnvironmentVariablesWithoutBuildpackControlVariables drops the NIXPACKS_ and
// RAILPACK_ keys.
func EnvironmentVariablesWithoutBuildpackControlVariables(q *model.Builder[EnvironmentVariable]) *model.Builder[EnvironmentVariable] {
	for _, prefix := range BuildpackControlVariablePrefixes {
		q = q.Where("key", "not like", prefix+"%")
	}

	return q
}

// EnvironmentVariablesWithoutBuildOnlyBuildpackControlVariables keeps the
// buildpack control variables that the built image reads when it starts.
func EnvironmentVariablesWithoutBuildOnlyBuildpackControlVariables(q *model.Builder[EnvironmentVariable]) *model.Builder[EnvironmentVariable] {
	return q.WhereGroup(func(g *model.Builder[EnvironmentVariable]) *model.Builder[EnvironmentVariable] {
		g = g.WhereIn("key", RuntimeBuildpackControlVariables)

		return g.OrWhereGroup(func(g *model.Builder[EnvironmentVariable]) *model.Builder[EnvironmentVariable] {
			return EnvironmentVariablesWithoutBuildpackControlVariables(g)
		})
	})
}

// IsBuildpackControlKey reports whether a key configures a build pack.
func IsBuildpackControlKey(key *string) bool {
	if key == nil || strings.TrimSpace(*key) == "" {
		return false
	}
	for _, prefix := range BuildpackControlVariablePrefixes {
		if strings.HasPrefix(*key, prefix) {
			return true
		}
	}

	return false
}

// IsBuildpackControl reports whether the variable configures a build pack.
func (v *EnvironmentVariable) IsBuildpackControl() bool {
	return IsBuildpackControlKey(&v.Key)
}

// IsCoolify reports whether a magic variable key belongs to Coolify.
func (v *EnvironmentVariable) IsCoolify() bool {
	return strings.HasPrefix(v.Key, "SERVICE_")
}

// IsGeneratedMagicVariable reports whether the compose parser generates the
// value of a SERVICE_ command.
func (v *EnvironmentVariable) IsGeneratedMagicVariable() bool {
	if !strings.HasPrefix(v.Key, "SERVICE_") {
		return false
	}
	command, ok := parseMagicVariableCommand(v.Key)
	if !ok {
		return false
	}
	for _, generated := range GeneratedMagicVariableCommands {
		if command == generated {
			return true
		}
	}

	return false
}

// PreservesLegacyComposeNull reports whether the row keeps a NULL Compose value.
func (v *EnvironmentVariable) PreservesLegacyComposeNull() bool {
	return v.PreserveComposeNull && v.Value == nil
}

// IsReallyRequired reports whether a required variable still has no value.
func (v *EnvironmentVariable) IsReallyRequired() bool {
	return v.IsRequired && v.PlainValue() == ""
}

// PlainValue is the decrypted value. The column stores the PHP serialized
// form, because the PHP accessor decrypts with decrypt().
func (v *EnvironmentVariable) PlainValue() string {
	if v.Value == nil {
		return ""
	}

	return m06PHPUnserializeString(v.Value.Value)
}

// IsSharedVariableReference reports whether a value references a shared
// variable, such as {{team.DATABASE_PASSWORD}}.
func IsSharedVariableReference(value *string) bool {
	if value == nil || strings.TrimSpace(*value) == "" {
		return false
	}

	return sharedValuePattern.MatchString(strings.TrimSpace(*value))
}

// RealValue resolves the shared variable references of the value against the
// scope. revealLocked includes the values of locked shared variables.
func (v *EnvironmentVariable) RealValue(ctx context.Context, scope SharedVariableScope, revealLocked bool) (string, error) {
	if v.Value == nil {
		return "", nil
	}
	value := m06WithoutEdgeLineBreaks(v.PlainValue())

	for _, reference := range m06SharedVariableReferences(value) {
		id, ok := scope.idFor(reference.Type)
		if !ok {
			continue
		}
		found, err := model.Query[SharedEnvironmentVariable]().
			WhereEq("type", reference.Type).
			WhereEq("key", reference.Key).
			WhereEq("team_id", scope.TeamID).
			WhereEq(reference.Type+"_id", id).
			First(ctx)
		if err != nil {
			var missing *db.NotFoundError
			if errors.As(err, &missing) {
				continue
			}

			return "", fmt.Errorf("load the shared variable %s.%s: %w", reference.Type, reference.Key, err)
		}
		if !revealLocked && found.IsShownOnce {
			continue
		}
		value = strings.ReplaceAll(value, reference.Text, found.Value.Value)
	}

	return value, nil
}

// ResolveReferencedValue resolves a value such as $OTHER_KEY against the other
// variables of the same resource and preview flag.
func (v *EnvironmentVariable) ResolveReferencedValue(ctx context.Context) (string, error) {
	if v.Value == nil {
		return "", nil
	}
	value := v.PlainValue()
	if v.IsLiteral || !strings.HasPrefix(value, "$") {
		return value, nil
	}
	key := strings.Trim(strings.TrimPrefix(value, "$"), "{}")

	if v.ResourceableType == nil || v.ResourceableID == nil {
		return value, nil
	}
	referenced, err := model.Query[EnvironmentVariable]().
		WhereEq("resourceable_type", *v.ResourceableType).
		WhereEq("resourceable_id", *v.ResourceableID).
		WhereEq("is_preview", v.IsPreview).
		WhereEq("is_shown_once", false).
		WhereEq("key", key).
		First(ctx)
	if err != nil {
		var missing *db.NotFoundError
		if errors.As(err, &missing) {
			return value, nil
		}

		return "", fmt.Errorf("load the referenced variable %s: %w", key, err)
	}
	return referenced.PlainValue(), nil
}

// idFor returns the row id that a shared variable type resolves against.
func (s SharedVariableScope) idFor(variableType string) (int64, bool) {
	switch variableType {
	case SharedVariableTypeEnvironment:
		return s.EnvironmentID, s.EnvironmentID != 0
	case SharedVariableTypeProject:
		return s.ProjectID, s.ProjectID != 0
	case SharedVariableTypeTeam:
		return s.TeamID, s.TeamID != 0
	case SharedVariableTypeServer:
		if s.ServerID == nil {
			return 0, false
		}

		return *s.ServerID, *s.ServerID != 0
	}

	return 0, false
}

// m06SharedReference is one {{type.KEY}} reference and its exact text.
type m06SharedReference struct {
	Type string
	Key  string
	Text string
}

func m06SharedVariableReferences(value string) []m06SharedReference {
	matches := sharedReferencePattern.FindAllStringSubmatch(value, -1)
	references := make([]m06SharedReference, 0, len(matches))
	for _, match := range matches {
		references = append(references, m06SharedReference{Type: match[1], Key: match[2], Text: match[0]})
	}

	return references
}

// parseMagicVariableCommand reads the command of a SERVICE_<COMMAND>_<NAME>
// key the way parseCommandFromMagicEnvVariable does.
func parseMagicVariableCommand(key string) (string, bool) {
	count := strings.Count(key, "_")
	rest := strings.TrimPrefix(key, "SERVICE_")
	switch count {
	case 2:
		if index := strings.LastIndex(rest, "_"); index > 0 {
			return rest[:index], true
		}
	case 3:
		if strings.HasPrefix(key, "SERVICE_FQDN") || strings.HasPrefix(key, "SERVICE_URL") {
			if index := strings.Index(rest, "_"); index > 0 {
				return rest[:index], true
			}

			return "", false
		}
		if index := strings.LastIndex(rest, "_"); index > 0 {
			return rest[:index], true
		}
	}

	return "", false
}

// m06CreatePreviewCopy stores the variable in the preview set of an
// application, as the PHP created hook does.
func m06CreatePreviewCopy(ctx context.Context, v *EnvironmentVariable) error {
	if v.IsPreview || v.ResourceableType == nil || v.ResourceableID == nil {
		return nil
	}
	if *v.ResourceableType != ApplicationMorphName {
		return nil
	}
	exists, err := model.Query[EnvironmentVariable]().
		WhereEq("key", v.Key).
		WhereEq("resourceable_type", ApplicationMorphName).
		WhereEq("resourceable_id", *v.ResourceableID).
		WhereEq("is_preview", true).
		Exists(ctx)
	if err != nil {
		return fmt.Errorf("check the preview variable %s: %w", v.Key, err)
	}
	if exists {
		return nil
	}

	application, err := model.Query[Application]().WhereNull("deleted_at").Find(ctx, *v.ResourceableID)
	if err != nil {
		var missing *db.NotFoundError
		if errors.As(err, &missing) {
			return nil
		}

		return fmt.Errorf("load the application of the variable %s: %w", v.Key, err)
	}
	if application.BuildPack == BuildPackDockerCompose && v.IsGeneratedMagicVariable() {
		return nil
	}

	preview := EnvironmentVariable{
		Key:              v.Key,
		IsMultiline:      v.IsMultiline,
		IsLiteral:        v.IsLiteral,
		IsRuntime:        v.IsRuntime,
		IsBuildtime:      v.IsBuildtime,
		IsRequired:       v.IsRequired,
		IsShownOnce:      v.IsShownOnce,
		Comment:          v.Comment,
		ResourceableType: v.ResourceableType,
		ResourceableID:   v.ResourceableID,
		IsPreview:        true,
	}
	if v.Value != nil {
		value := &crypt.Encrypted[string]{Value: v.PlainValue()}
		preview.Value = value
	}
	if err := model.Create(ctx, &preview); err != nil {
		return fmt.Errorf("create the preview copy of the variable %s: %w", v.Key, err)
	}

	return nil
}

// m06LockEnvironmentVariableKey serializes the inserts of one key, because the
// table has no unique index on the resource and key. A second row fails as a
// unique violation, so FirstOrCreate returns the existing row.
func m06LockEnvironmentVariableKey(ctx context.Context, v *EnvironmentVariable) error {
	if v.ResourceableType == nil || v.ResourceableID == nil {
		return nil
	}
	lock := fmt.Sprintf("environment_variables:%s:%d:%d:%s", *v.ResourceableType, *v.ResourceableID, m06BoolInt(v.IsPreview), v.Key)
	if _, err := db.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended(?, 0))", lock); err != nil {
		return fmt.Errorf("lock the environment variable key %s: %w", v.Key, err)
	}

	exists, err := EnvironmentVariablesForResourceKey(*v.ResourceableType, *v.ResourceableID, v.IsPreview, v.Key).Exists(ctx)
	if err != nil {
		return fmt.Errorf("check the environment variable key %s: %w", v.Key, err)
	}
	if exists {
		return &db.QueryError{
			SQL:     `insert into "environment_variables"`,
			Err:     fmt.Errorf("%w: %s", ErrEnvironmentVariableExists, v.Key),
			Failure: db.UniqueViolation,
			Code:    "23505",
		}
	}

	return nil
}

func m06BoolInt(value bool) int {
	if value {
		return 1
	}

	return 0
}

// m06WithoutEdgeLineBreaks drops the line breaks that a paste adds to a
// single-line value. Multiline content keeps them, because tools such as
// OpenSSH need the trailing newline.
func m06WithoutEdgeLineBreaks(value string) string {
	trimmed := strings.Trim(value, "\r\n")
	if strings.Contains(trimmed, "\n") {
		return value
	}

	return trimmed
}

// m06ValueString reads the plain value of a column that may hold a string, a
// pointer, or an Encrypted value.
func m06ValueString(value any) (plain string, isNull bool, ok bool) {
	switch value := value.(type) {
	case nil:
		return "", true, true
	case string:
		return value, false, true
	case *string:
		if value == nil {
			return "", true, true
		}

		return *value, false, true
	case crypt.Encrypted[string]:
		return value.Value, false, true
	case *crypt.Encrypted[string]:
		if value == nil {
			return "", true, true
		}

		return value.Value, false, true
	}

	return "", false, false
}

func m06PlainString(value *crypt.Encrypted[string]) string {
	if value == nil {
		return ""
	}

	return value.Value
}

// m06PHPSerializeString writes the PHP serialize() form of a string, which the
// PHP accessor of the value column decrypts.
func m06PHPSerializeString(value string) string {
	return fmt.Sprintf(`s:%d:"%s";`, len(value), value)
}

// m06PHPUnserializeString reads the PHP serialize() form of a string. A value
// that is not in that form is returned as it is.
func m06PHPUnserializeString(value string) string {
	match := phpSerializedStringPattern.FindStringSubmatch(value)
	if match == nil {
		return value
	}
	length, err := strconv.Atoi(match[1])
	if err != nil {
		return value
	}
	start := len(match[0])
	if len(value) < start+length+2 || value[start+length:start+length+2] != `";` {
		return value
	}

	return value[start : start+length]
}

func m06NullString(value string, isNull bool) any {
	if isNull {
		return nil
	}

	return value
}
