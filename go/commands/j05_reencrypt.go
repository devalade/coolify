package commands

import (
	"context"
	"flag"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/internal/phpcrypt"
	"app/models"
)

// ReencryptWithAppKey re-encrypts stored secrets with the current APP_KEY
// after a key rotation, reading them with the keys in APP_PREVIOUS_KEYS.
type ReencryptWithAppKey struct {
	DryRun bool
	Force  bool
}

func (*ReencryptWithAppKey) Name() string { return "app-key:reencrypt" }

func (*ReencryptWithAppKey) Description() string {
	return "Re-encrypt stored secrets with the current APP_KEY after a key rotation (old keys in APP_PREVIOUS_KEYS)"
}

func (c *ReencryptWithAppKey) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.DryRun, "dry-run", false, "Count the values that use an old key without changing them")
	flags.BoolVar(&c.Force, "force", false, "Re-encrypt without asking for confirmation")
}

func (c *ReencryptWithAppKey) Run(ctx context.Context, con *console.Console) error {
	app := config.From(ctx).App

	encrypter, err := phpcrypt.New(app.Key, app.PreviousKeys, app.Cipher.String())
	if err != nil {
		return fmt.Errorf("read the application key: %w", err)
	}
	currentKeyOnly, err := phpcrypt.New(app.Key, nil, app.Cipher.String())
	if err != nil {
		return fmt.Errorf("read the application key: %w", err)
	}

	if len(app.PreviousKeys) == 0 {
		con.Warn("APP_PREVIOUS_KEYS is empty. Values encrypted with an old key cannot be decrypted.")
	}

	if !c.DryRun && !c.Force {
		confirmed, err := con.Confirm(ctx, "Re-encrypt all stored secrets with the current APP_KEY?", false)
		if err != nil {
			return err
		}
		if !confirmed {
			return console.Exit(1)
		}
	}

	existing, err := j05ExistingColumns(ctx)
	if err != nil {
		return err
	}

	var (
		rows          [][]string
		reencrypted   int
		undecryptable int
	)
	for _, column := range j05EncryptedColumns() {
		if !existing[column.Table+"."+column.Column] {
			continue
		}

		changed, failed, err := j05ReencryptColumn(ctx, column, encrypter, currentKeyOnly, c.DryRun)
		if err != nil {
			return err
		}
		reencrypted += changed
		undecryptable += failed
		if changed+failed > 0 {
			rows = append(rows, []string{column.Model, column.Column, fmt.Sprint(changed), fmt.Sprint(failed)})
		}
	}

	sentinelTokens, err := j05RegenerateSentinelTokens(ctx, encrypter, currentKeyOnly, c.DryRun)
	if err != nil {
		return err
	}

	if len(rows) > 0 {
		headers := []string{"Model", "Column", "Re-encrypted", "Undecryptable"}
		if c.DryRun {
			headers[2] = "Uses an old key"
		}
		con.Table(headers, rows)
	}

	if c.DryRun {
		con.Infof("%d values and %d Sentinel tokens use an old key. Nothing was changed.", reencrypted, sentinelTokens)
	} else {
		con.Infof("Re-encrypted %d values.", reencrypted)
		con.Infof("Regenerated %d Sentinel tokens. Sentinel restarts on the servers where it is enabled.", sentinelTokens)
	}

	if undecryptable > 0 {
		con.Errorf("%d values cannot be decrypted with APP_KEY or APP_PREVIOUS_KEYS. Do not remove APP_PREVIOUS_KEYS until you fix them.", undecryptable)

		return console.Exit(1)
	}

	if !c.DryRun {
		con.Info("You can remove APP_PREVIOUS_KEYS when queued jobs finished. Sessions, invitation links, and old backups still need the previous key.")
	}

	return nil
}

// j05EncryptedColumn is a column that holds a Laravel encrypted payload.
type j05EncryptedColumn struct {
	Model  string
	Table  string
	Column string
}

// j05EncryptedColumns mirrors ReencryptWithAppKey::encryptedColumns: the
// columns that model casts or accessors encrypt.
func j05EncryptedColumns() []j05EncryptedColumn {
	modelsWithEncryptedFields := []any{
		models.Application{},
		models.ApplicationDeploymentQueue{},
		models.AuditEvent{},
		models.CloudInitScript{},
		models.CloudProviderToken{},
		models.DiscordNotificationSettings{},
		models.EmailNotificationSettings{},
		models.EnvironmentVariable{},
		models.GiteaApp{},
		models.GithubApp{},
		models.GitlabApp{},
		models.InstanceSettings{},
		models.IntegrationToken{},
		models.LocalFileVolume{},
		models.OauthSetting{},
		models.PrivateKey{},
		models.PushoverNotificationSettings{},
		models.S3Storage{},
		models.ServerSetting{},
		models.SharedEnvironmentVariable{},
		models.SlackNotificationSettings{},
		models.SslCertificate{},
		models.StandaloneClickhouse{},
		models.StandaloneDragonfly{},
		models.StandaloneKeydb{},
		models.StandaloneMariadb{},
		models.StandaloneMongodb{},
		models.StandaloneMysql{},
		models.StandalonePostgresql{},
		models.StandaloneRedis{},
		models.StandaloneSqlite{},
		models.TeamInvitation{},
		models.TelegramNotificationSettings{},
		models.User{},
		models.WebhookNotificationSettings{},
	}

	columns := make([]j05EncryptedColumn, 0, 100)
	seen := map[string]bool{}
	add := func(modelName, table, column string) {
		key := table + "." + column
		if seen[key] {
			return
		}
		seen[key] = true
		columns = append(columns, j05EncryptedColumn{Model: modelName, Table: table, Column: column})
	}

	for _, instance := range modelsWithEncryptedFields {
		modelType := reflect.TypeOf(instance)
		table := str.Plural(str.Snake(modelType.Name()))

		for i := 0; i < modelType.NumField(); i++ {
			field := modelType.Field(i)
			if !j05IsEncryptedField(field.Type) {
				continue
			}

			column := strings.Split(field.Tag.Get("db"), ",")[0]
			if column == "" {
				column = str.Snake(field.Name)
			}
			add(modelType.Name(), table, column)
		}
	}

	// Columns that an accessor or a package encrypt instead of an encrypted
	// cast, as ReencryptWithAppKey::ACCESSOR_ENCRYPTED_COLUMNS lists them, and
	// columns that the PHP models cast as encrypted while their Go model keeps
	// them as plain strings until that model is ported.
	add("GitlabApp", "gitlab_apps", "webhook_token")
	add("InstanceSettings", "instance_settings", "sentinel_token")
	add("InstanceSettings", "instance_settings", "smtp_servers")
	add("OauthSetting", "oauth_settings", "client_secret")
	add("Server", "servers", "logdrain_axiom_api_key")
	add("Server", "servers", "logdrain_newrelic_license_key")
	add("User", "users", "two_factor_secret")
	add("User", "users", "two_factor_recovery_codes")

	sort.Slice(columns, func(i, j int) bool {
		if columns[i].Table != columns[j].Table {
			return columns[i].Table < columns[j].Table
		}

		return columns[i].Column < columns[j].Column
	})

	return columns
}

func j05IsEncryptedField(fieldType reflect.Type) bool {
	if fieldType.Kind() == reflect.Pointer {
		fieldType = fieldType.Elem()
	}

	return fieldType.PkgPath() == "go.laravel.com/crypt" && strings.HasPrefix(fieldType.Name(), "Encrypted")
}

// j05ExistingColumns returns the public columns that the database has, so a
// column that an older schema lacks is skipped as the PHP command skips it.
func j05ExistingColumns(ctx context.Context) (map[string]bool, error) {
	type columnRef struct {
		TableName  string `db:"table_name"`
		ColumnName string `db:"column_name"`
	}

	rows, err := db.Select[columnRef](ctx,
		"select table_name, column_name from information_schema.columns where table_schema = ?", "public")
	if err != nil {
		return nil, fmt.Errorf("read the database columns: %w", err)
	}

	existing := make(map[string]bool, len(rows))
	for _, row := range rows {
		existing[row.TableName+"."+row.ColumnName] = true
	}

	return existing, nil
}

// j05ReencryptColumn decrypts and encrypts the raw payloads of one column, so
// serialized and plain payloads keep their format. Plaintext legacy values are
// left as they are.
func j05ReencryptColumn(
	ctx context.Context,
	column j05EncryptedColumn,
	encrypter *phpcrypt.Encrypter,
	currentKeyOnly *phpcrypt.Encrypter,
	dryRun bool,
) (int, int, error) {
	query := fmt.Sprintf(`select id, %s as payload from %s where %s is not null order by id`,
		j05QuoteIdentifier(column.Column), j05QuoteIdentifier(column.Table), j05QuoteIdentifier(column.Column))

	type payloadRow struct {
		ID      int64  `db:"id"`
		Payload string `db:"payload"`
	}
	rows, err := db.Select[payloadRow](ctx, query)
	if err != nil {
		return 0, 0, fmt.Errorf("read %s.%s: %w", column.Table, column.Column, err)
	}

	var (
		changed int
		failed  int
	)
	for _, row := range rows {
		if !currentKeyOnly.UsesPreviousKey(row.Payload) {
			continue
		}

		plaintext, err := encrypter.DecryptString(row.Payload)
		if err != nil {
			failed++

			continue
		}

		if !dryRun {
			encrypted, err := encrypter.EncryptString(plaintext)
			if err != nil {
				return 0, 0, fmt.Errorf("encrypt %s.%s for row %d: %w", column.Table, column.Column, row.ID, err)
			}

			// Compare-and-set, so a value saved during the run is not overwritten.
			if _, err := db.Table(column.Table).
				WhereEq("id", row.ID).
				WhereEq(column.Column, row.Payload).
				Update(ctx, db.Values{column.Column: encrypted}); err != nil {
				return 0, 0, fmt.Errorf("update %s.%s for row %d: %w", column.Table, column.Column, row.ID, err)
			}
		}
		changed++
	}

	return changed, failed, nil
}

// j05RegenerateSentinelTokens gives every server whose Sentinel token uses an
// old key a token encrypted with the current key.
func j05RegenerateSentinelTokens(
	ctx context.Context,
	encrypter *phpcrypt.Encrypter,
	currentKeyOnly *phpcrypt.Encrypter,
	dryRun bool,
) (int, error) {
	type tokenRow struct {
		ID    int64  `db:"id"`
		Token string `db:"sentinel_token"`
	}

	tokens, err := db.Table("server_settings").
		Select("server_settings.id", "server_settings.sentinel_token").
		Join("servers", "servers.id", "=", "server_settings.server_id").
		WhereNotNull("server_settings.sentinel_token").
		Get[tokenRow](ctx)
	if err != nil {
		return 0, fmt.Errorf("read the Sentinel tokens: %w", err)
	}

	count := 0
	for _, token := range tokens {
		// A token that no configured key decrypts is broken, not old.
		if _, err := encrypter.DecryptString(token.Token); err != nil {
			continue
		}
		if !currentKeyOnly.UsesPreviousKey(token.Token) {
			continue
		}

		if !dryRun {
			setting, err := model.Find[models.ServerSetting](ctx, token.ID)
			if err != nil {
				return 0, fmt.Errorf("load server setting %d: %w", token.ID, err)
			}
			if err := setting.GenerateSentinelToken(ctx); err != nil {
				return 0, fmt.Errorf("regenerate the Sentinel token of server setting %d: %w", token.ID, err)
			}
			if err := models.F14Update(ctx, &setting, db.Values{"sentinel_token": setting.SentinelToken}); err != nil {
				return 0, fmt.Errorf("save the Sentinel token of server setting %d: %w", token.ID, err)
			}
		}
		count++
	}

	return count, nil
}

// j05QuoteIdentifier quotes a table or column name for the query text.
func j05QuoteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
