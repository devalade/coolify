package database

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"app/internal/backup"
	"app/internal/docker"
)

// e12Prelude is the shell shared by every restore script. A backup inside the
// database container is plain or gzip-compressed; the formats that need another
// tool are normalized before they arrive.
const e12Prelude = `fail() { echo "$1" >&2; exit 1; }
is_gzip() { [ "$(head -c 2 "$backup" | od -An -tx1 | tr -d ' \n')" = 1f8b ]; }
stream() { if is_gzip; then gunzip -c "$backup"; else cat "$backup"; fi; }
header() { stream | head -c "$1" | od -An -tx1 | tr -d ' \n'; }
is_tar() { [ "$(stream | head -c 262 | tail -c 5)" = ustar ]; }
is_text() { [ "$(stream | head -c 65536 | tr -d '\000' | wc -c | tr -d ' ')" = "$(stream | head -c 65536 | wc -c | tr -d ' ')" ]; }
extract_tar() { work=$(mktemp -d) && trap 'rm -rf "$work"' EXIT && stream | tar -xf - -C "$work" || fail 'The tar backup cannot be extracted.'; }
use_single_tar_member() { [ "$(find "$work" -type f | wc -l | tr -d ' ')" = 1 ] && backup=$(find "$work" -type f); }
if is_gzip; then
  gunzip -t "$backup" || fail 'The gzip backup is corrupt or incomplete. Nothing was changed.'
fi
`

// e12MySQLSystemDatabaseFilter drops the system databases of an all-databases
// dump: the mysql database holds the users and their passwords.
const e12MySQLSystemDatabaseFilter = `function database(line) {
  if (index(line, "` + "`" + `") > 0) { sub(/^[^` + "`" + `]*` + "`" + `/, "", line); sub(/` + "`" + `.*$/, "", line); return tolower(line) }
  gsub(/\/\*[^*]*\*\//, " ", line)
  line = tolower(line)
  sub(/^[ \t]*(use|create[ \t]+(database|schema))[ \t]+/, "", line)
  sub(/^if[ \t]+not[ \t]+exists[ \t]+/, "", line)
  sub(/[ \t;].*$/, "", line)
  return line
}
function is_system(name) { return name == "mysql" || name == "sys" || name == "performance_schema" || name == "information_schema" }
/^-- Current Database: ` + "`" + `/ { skip = is_system(database($0)) }
tolower($0) ~ /^[ \t]*use[ \t]/ { skip = is_system(database($0)) }
tolower($0) ~ /^[ \t]*create[ \t]+(database|schema)[ \t]/ { if (is_system(database($0))) { next } skip = 0 }
/^\/\*!40103 SET TIME_ZONE=@OLD_TIME_ZONE/ { skip = 0 }
!skip { print }`

// e12MySQLClientCommandPattern matches a short mysql client command anywhere
// (\!, \T, \P, \e, \.) that can run a shell command or use a file.
const e12MySQLClientCommandPattern = `(^|[^\\])(\\\\)*\\[!TPe.]`

// e12MySQLNamedClientCommandPattern matches the long client commands.
const e12MySQLNamedClientCommandPattern = `^[[:space:]]*(system|tee|pager|edit|source)([[:space:]]|;|$)`

// e12PostgresCopyDataFilter prints a PostgreSQL dump without the table data of
// its COPY ... FROM stdin blocks.
const e12PostgresCopyDataFilter = `data { if ($0 == "\\.") data = 0; next } { print } /^COPY .* FROM stdin;$/ { data = 1 }`

// SQLiteDataDirectory is where a standalone SQLite database keeps its files
// (StandaloneSqlite::DATA_DIRECTORY).
const SQLiteDataDirectory = "/var/lib/sqlite"

// ImportRestoreOptions are the choices of the restore form.
type ImportRestoreOptions struct {
	DumpAll           bool
	ReplaceExisting   bool
	KeepOwners        bool
	SQLiteDatabase    string
	RestoreMySQLUsers bool
}

// BuildRestoreCommand is the script that restores the backup at path inside the
// database container. The script checks the format before it changes anything.
func BuildRestoreCommand(resource ImportResource, path string, options ImportRestoreOptions) (string, error) {
	var script string
	switch DatabaseImportType(resource) {
	case "postgresql":
		script = postgresqlPrelude(resource) + postgresqlRestore(options.DumpAll, options.ReplaceExisting, options.KeepOwners)
	case "mysql":
		script = mysqlRestore("mysql", "MYSQL", options.DumpAll, options.RestoreMySQLUsers)
	case "mariadb":
		script = mysqlRestore("mariadb", "MARIADB", options.DumpAll, options.RestoreMySQLUsers)
	case "mongodb":
		script = mongodbRestore(options.ReplaceExisting)
	case "sqlite":
		if options.SQLiteDatabase == "" {
			return "", fmt.Errorf("the SQLite database file is not one of the files of this database")
		}
		script = sqliteRestoreScript(SQLiteDataDirectory + "/" + options.SQLiteDatabase)
	default:
		return "", fmt.Errorf("database import is not supported for this database type")
	}

	return "backup=" + docker.EscapeShellValue(path) + "\n" + e12Prelude + script, nil
}

// DatabaseImportType maps a resource to the import engine. A service database
// names its type in its own column.
func DatabaseImportType(resource ImportResource) string {
	value := strings.ToLower(resource.Type)
	if resource.IsServiceDatabase {
		if engine := strings.ToLower(resource.DatabaseType); engine != "" {
			value = engine
		}
	}
	switch {
	case strings.Contains(value, "postgres"):
		return "postgresql"
	case strings.Contains(value, "mariadb"):
		return "mariadb"
	case strings.Contains(value, "mysql"):
		return "mysql"
	case strings.Contains(value, "mongo"):
		return "mongodb"
	case strings.Contains(value, "sqlite"):
		return "sqlite"
	}

	return "unsupported"
}

// SupportsDatabaseImport reports whether the engines have a restore script.
func SupportsDatabaseImport(resource ImportResource) bool {
	switch DatabaseImportType(resource) {
	case "postgresql", "mysql", "mariadb", "mongodb", "sqlite":
		return true
	}

	return false
}

// BuildNormalizeScript prepares a backup inside the Coolify helper image. bz2,
// xz and single-file zip backups are decompressed; plain and gzip backups are
// moved unchanged.
func BuildNormalizeScript(source, target string) string {
	source = docker.EscapeShellValue(source)
	target = docker.EscapeShellValue(target)

	return `f=` + source + "\n" +
		`out=` + target + "\n" +
		`case "$(head -c 6 "$f" | od -An -tx1 | tr -d ' \n')" in` + "\n" +
		`  425a68*) bunzip2 -c "$f" > "$out" || { echo 'The bz2 backup cannot be decompressed.' >&2; exit 1; } ;;` + "\n" +
		`  fd377a585a00) unxz -c "$f" > "$out" || { echo 'The xz backup cannot be decompressed.' >&2; exit 1; } ;;` + "\n" +
		`  504b0304*)` + "\n" +
		`    d=$(mktemp -d) && unzip -q "$f" -d "$d" || { echo 'The zip backup cannot be extracted.' >&2; exit 1; }` + "\n" +
		`    [ "$(find "$d" -type f | wc -l | tr -d ' ')" = 1 ] || { echo 'A zip backup must contain exactly one file.' >&2; exit 1; }` + "\n" +
		`    mv "$(find "$d" -type f)" "$out" ;;` + "\n" +
		`  *) mv "$f" "$out" ;;` + "\n" +
		"esac"
}

// BuildPostgresRestoreScanScript blocks a PostgreSQL backup that can run a
// command on the server: COPY ... PROGRAM, psql shell meta-commands,
// lo_import/lo_export or ALTER SYSTEM.
func BuildPostgresRestoreScanScript(resource ImportResource, path string) *string {
	if DatabaseImportType(resource) != "postgresql" {
		return nil
	}
	escapedPath := docker.EscapeShellValue(path)

	sep := `([[:space:]]|~|/\*.*\*/|--[^~]*~)`
	sqlPattern := `(from|to)` + sep + `+program|lo_(import|export)` + sep + `*\(|alter` + sep + `+system` + sep + `+(set|reset)`
	psqlPattern := `(^|[^\\])(\\\\)*\\(!|(o|out|gx?|w|write)[[:space:]][^\\]*\||copy[[:space:]].*program|(setenv|e|edit|ef|ev|i|ir|include|include_relative)([[:space:]]|$)|([^nbv[:space:]\\]|[nbv][^[:space:]\\])[^[:space:]\\]*[[:space:]][^\\]*` + "`" + `)`
	escapedSQLPattern := docker.EscapeShellValue(sqlPattern)
	escapedPsqlPattern := docker.EscapeShellValue(psqlPattern)
	contents := `{ gunzip -cf ` + escapedPath + ` 2>/dev/null || cat ` + escapedPath + `; }`
	withoutCopyData := func(source string) string {
		return `{ ` + source + ` | LC_ALL=C awk ` + docker.EscapeShellValue(e12PostgresCopyDataFilter) + ` || echo '\! from program'; }`
	}
	scan := func(source string) string {
		return withoutCopyData(source) + ` | LC_ALL=C grep -Eiq ` + escapedPsqlPattern + ` || ` +
			withoutCopyData(source) + ` | tr -d '~' | tr '\n\r' '~~' | LC_ALL=C grep -Eiq ` + escapedSQLPattern
	}
	customScan := scan(`pg_restore -f - "$inspect" 2>/dev/null`)
	sqlScan := scan(contents)
	blockedProgram := `echo 'Blocked PostgreSQL restore: the backup contains a COPY ... PROGRAM, psql shell command, lo_import/lo_export, or ALTER SYSTEM pattern. If you trust this dump, restore it from the database container terminal.'; exit 1`
	blockedInspect := `echo 'Blocked PostgreSQL restore: unable to inspect custom archive.'; exit 1`

	script := `command -v awk >/dev/null 2>&1 || { echo 'Blocked PostgreSQL restore: awk is required to scan the backup.'; exit 1; }` + "\n" +
		`header=$(` + contents + ` | head -c 5)` + "\n" +
		`tar_magic=$(` + contents + ` | head -c 262 | tail -c 5)` + "\n" +
		`if [ "$header" = 'PGDMP' ] || [ "$tar_magic" = 'ustar' ]; then` + "\n" +
		`  inspect=$(mktemp)` + "\n" +
		`  trap 'rm -f "$inspect"' EXIT` + "\n" +
		`  if ! ` + contents + ` > "$inspect"; then` + "\n" +
		`    ` + blockedInspect + "\n" +
		`  fi` + "\n" +
		`  if ! pg_restore -l "$inspect" >/dev/null 2>&1; then` + "\n" +
		`    ` + blockedInspect + "\n" +
		`  fi` + "\n" +
		`  if ` + customScan + `; then` + "\n" +
		`    ` + blockedProgram + "\n" +
		`  fi` + "\n" +
		`elif ` + sqlScan + `; then` + "\n" +
		`  ` + blockedProgram + "\n" +
		"fi"

	return &script
}

// BuildPostgresSafetyCommand is the command that runs the scan in the container.
func BuildPostgresSafetyCommand(resource ImportResource, container, path string) *string {
	script := BuildPostgresRestoreScanScript(resource, path)
	if script == nil {
		return nil
	}
	command := "docker exec " + container + " sh -c " + docker.EscapeShellValue(*script)

	return &command
}

// postgresqlPrelude resolves the user, and the host for Supabase images.
func postgresqlPrelude(resource ImportResource) string {
	image := resource.Image
	host := backup.PostgresClientHost(&image)
	hostExport := ""
	if host != nil {
		hostExport = "export PGHOST=" + docker.EscapeShellValue(*host) + "\n"
	}

	return hostExport + "pg_user=" + backup.PostgresShellExpression() + "\n" + `check_connection() {
  psql -U "$pg_user" -d template1 -Atc 'SELECT 1' >/dev/null 2>&1 || fail "Cannot connect to PostgreSQL as user \"$pg_user\". Set POSTGRES_USER on the database container to its superuser. Nothing was changed."
}
check_superuser() {
  [ "$(psql -U "$pg_user" -d template1 -Atc 'SELECT rolsuper FROM pg_roles WHERE rolname = current_user' 2>/dev/null)" = t ] || fail "Restoring all databases needs a PostgreSQL superuser, and \"$pg_user\" is not one or cannot connect. Set POSTGRES_USER on the database container to its superuser. Nothing was changed."
}
`
}

// postgresqlRestore restores a single database, or every database of a dump-all
// backup.
func postgresqlRestore(dumpAll, replaceExisting, keepOwners bool) string {
	if dumpAll {
		return `db=${POSTGRES_DB:-$pg_user}
if [ "$(stream | head -c 5)" = PGDMP ] || is_tar; then
  kind=archive
  stream | pg_restore -l >/dev/null 2>&1 || fail 'pg_restore cannot read this backup archive. Nothing was changed.'
elif is_text; then
  kind=sql
else
  fail 'Unsupported PostgreSQL backup format. Use a pg_dump archive (custom or tar format) or an SQL file. Nothing was changed.'
fi
check_superuser
psql -U "$pg_user" -d template1 -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname IS NOT NULL AND pid <> pg_backend_pid()" || exit 1
psql -U "$pg_user" -d template1 -t -c "SELECT datname FROM pg_database WHERE NOT datistemplate" | xargs -I {} dropdb -U "$pg_user" --maintenance-db=template1 --if-exists {} || exit 1
createdb -U "$pg_user" "$db" || exit 1
[ "$db" = postgres ] || createdb -U "$pg_user" postgres || exit 1
if [ "$kind" = archive ]; then
  stream | pg_restore -U "$pg_user" -d "$db"
else
  stream | psql -U "$pg_user" -d "$db"
fi`
	}

	owners := " --no-owner --no-acl"
	if keepOwners {
		owners = ""
	}
	clean := ""
	if replaceExisting {
		clean = " --clean --if-exists"
	}
	sqlRestore := `
  check_connection
  stream | psql -v ON_ERROR_STOP=1 --single-transaction -U "$pg_user" -d "$db"
`
	if replaceExisting {
		suffix := e12RandomHex(16)
		newName := "coolify_restore_new_" + suffix
		oldName := "coolify_restore_old_" + suffix
		sqlRestore = `
  new=` + newName + `
  old=` + oldName + `

  check_connection
  echo 'SQL backups cannot replace single objects. The backup is restored into a new database first; the current database is replaced only when that restore succeeds.'
  if ! existing=$(printf '%s\n' "SELECT 1 FROM pg_database WHERE datname IN (:'new', :'old');" | psql -v ON_ERROR_STOP=1 -At -v new="$new" -v old="$old" -U "$pg_user" -d template1); then
    fail 'The temporary database names could not be checked. Nothing was changed.'
  fi
  [ -z "$existing" ] || fail 'A temporary database name is already in use. Nothing was changed.'
  createdb -U "$pg_user" "$new" || exit 1
  if ! stream | psql -v ON_ERROR_STOP=1 --single-transaction -U "$pg_user" -d "$new"; then
    PGOPTIONS='-c client_min_messages=warning' dropdb --maintenance-db=template1 -U "$pg_user" --if-exists "$new"
    fail 'The SQL restore failed. The current database was not changed.'
  fi
  if ! printf '%s\n' "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = :'db' AND pid <> pg_backend_pid();" 'ALTER DATABASE :"db" RENAME TO :"old";' 'ALTER DATABASE :"new" RENAME TO :"db";' | psql -v ON_ERROR_STOP=1 -v db="$db" -v old="$old" -v new="$new" -U "$pg_user" -d template1 >/dev/null; then
    # Undo a half-done swap: the current database keeps its name and data.
    printf '%s\n' 'ALTER DATABASE :"old" RENAME TO :"db";' | psql -v db="$db" -v old="$old" -U "$pg_user" -d template1 >/dev/null 2>&1
    PGOPTIONS='-c client_min_messages=warning' dropdb --maintenance-db=template1 -U "$pg_user" --if-exists "$new"
    fail 'The current database is in use and could not be replaced. Nothing was changed.'
  fi
  PGOPTIONS='-c client_min_messages=warning' dropdb --maintenance-db=template1 -U "$pg_user" --if-exists "$old" || exit 1
`
	}

	return `db=${POSTGRES_DB:-$pg_user}
if [ "$(stream | head -c 5)" = PGDMP ] || is_tar; then
  check_connection
  stream | pg_restore --exit-on-error --single-transaction` + owners + clean + ` -U "$pg_user" -d "$db"
elif ! is_text; then
  fail 'Unsupported PostgreSQL backup format. Use a pg_dump archive (custom or tar format) or an SQL file.'
elif stream | head -c 4096 | grep -q 'PostgreSQL database cluster dump'; then
  fail 'This backup contains all databases. Select "Backup contains all databases" to restore it.'
else` + sqlRestore + `fi`
}

// mysqlRestore restores a MySQL or MariaDB SQL dump. The dump steps run with the
// client commands that use a shell or a file disabled.
func mysqlRestore(binary, prefix string, dumpAll, restoreMySQLUsers bool) string {
	commandPattern := docker.EscapeShellValue(e12MySQLClientCommandPattern)
	namedCommandPattern := docker.EscapeShellValue(e12MySQLNamedClientCommandPattern)
	variables := ""
	if prefix != "MYSQL" {
		for _, name := range []string{"USER", "PASSWORD", "DATABASE", "ROOT_PASSWORD"} {
			variables += ": \"${" + prefix + "_" + name + ":=${MYSQL_" + name + ":-}}\"\n"
		}
	}

	preflight := variables + `if is_tar; then
  extract_tar
  use_single_tar_member || fail 'A tar backup must contain exactly one SQL dump. Nothing was changed.'
fi
is_text || fail 'Unsupported backup format. Use an SQL dump. Nothing was changed.'
if stream | LC_ALL=C grep -Eq ` + commandPattern + ` || stream | LC_ALL=C grep -Eiq ` + namedCommandPattern + `; then
  fail 'Blocked restore: the backup contains a ` + binary + ` client command (system, tee, pager, edit or source). If you trust this dump, restore it from the database container terminal. Nothing was changed.'
fi
`
	clientSafety := `client_safety=
if ` + binary + ` --help 2>/dev/null | grep -q -e '--sandbox'; then
  client_safety=--sandbox
elif ` + binary + ` --help 2>/dev/null | grep -q -e '--commands'; then
  client_safety=--commands=FALSE
fi
`

	rootLogin := `-u root ${root_password:+"-p$root_password"}`
	root := binary + " " + rootLogin
	selectRootLogin := `root_password=${` + prefix + `_ROOT_PASSWORD:-}
if ! ` + root + ` -N -e 'SELECT 1' >/dev/null 2>&1 && ` + binary + ` -u root -N -e 'SELECT 1' >/dev/null 2>&1; then
  root_password=
fi
`
	databasePrefix := "${" + prefix + "_DATABASE:-default}"

	if !dumpAll {
		return preflight + clientSafety + `if [ "$(stream | grep -c '^USE ` + "`" + `')" -gt 1 ]; then
  fail 'This backup contains more than one database. Select "Backup contains all databases" to restore it. Nothing was changed.'
fi
if [ -n "${` + prefix + `_USER:-}" ]; then
  stream | ` + binary + ` $client_safety -u $` + prefix + `_USER -p$` + prefix + `_PASSWORD $` + prefix + `_DATABASE
  exit $?
fi
` + selectRootLogin + `stream | ` + binary + ` $client_safety ` + rootLogin + ` $` + prefix + `_DATABASE`
	}

	source := "stream"
	if !restoreMySQLUsers {
		preflight += "command -v awk >/dev/null 2>&1 || fail 'awk is required to skip the system databases of the backup. Nothing was changed.'\n"
		source = `{ stream | awk ` + docker.EscapeShellValue(e12MySQLSystemDatabaseFilter) + ` || echo 'Coolify could not filter the system databases of the backup;'; }`
	}

	return preflight + clientSafety + selectRootLogin +
		`for pid in $(` + root + ` -N -e "SELECT id FROM information_schema.processlist WHERE user != 'root';"); do ` + root + ` -e "KILL $pid" 2>/dev/null || true; done` + "\n" +
		root + ` -N -e "SELECT CONCAT('DROP DATABASE IF EXISTS \` + "`" + `',schema_name,'\` + "`" + `;') FROM information_schema.schemata WHERE schema_name NOT IN ('information_schema','mysql','performance_schema','sys');" | ` + root + ` || exit 1` + "\n" +
		root + ` -e "CREATE DATABASE IF NOT EXISTS \` + "`" + databasePrefix + `\` + "`" + `;" || exit 1` + "\n" +
		source + ` | ` + binary + ` $client_safety ` + rootLogin + ` ` + databasePrefix
}

// mongodbRestore restores mongodump archives and dump directories packed as tar.
func mongodbRestore(replaceExisting bool) string {
	drop := ""
	if replaceExisting {
		drop = " --drop"
	}

	return `restore() { mongorestore --authenticationDatabase=admin --username $MONGO_INITDB_ROOT_USERNAME --password $MONGO_INITDB_ROOT_PASSWORD --uri mongodb://localhost:27017` + drop + ` "$@"; }
if is_tar; then
  extract_tar
  if ! use_single_tar_member; then
    bson=$(find "$work" -type f \( -name '*.bson' -o -name '*.bson.gz' \) | head -n 1)
    [ -n "$bson" ] || fail 'The tar backup does not contain a mongodump directory. Nothing was changed.'
    root=$(dirname "$(dirname "$bson")")
    if find "$root" -type f -name '*.bson.gz' | grep -q .; then restore --gzip --dir="$root"; else restore --dir="$root"; fi
    exit $?
  fi
fi
[ "$(header 4)" = 6de29981 ] || fail 'Unsupported MongoDB backup format. Use a mongodump archive or a dump directory packed as tar. Single .bson files are not supported. Nothing was changed.'
if is_gzip; then restore --gzip --archive="$backup"; else restore --archive="$backup"; fi`
}

// sqliteRestoreScript replaces the contents of the selected database file.
func sqliteRestoreScript(file string) string {
	return `stream > "$backup.db" || fail 'The backup cannot be read. Nothing was changed.'
[ "$(head -c 15 "$backup.db")" = 'SQLite format 3' ] || { rm -f "$backup.db"; fail 'The backup is not a SQLite database. Nothing was changed.'; }
sqlite3 -bail ` + docker.EscapeShellValue(file) + ` '.timeout 10000' ".restore $backup.db"; status=$?; rm -f "$backup.db"; exit $status`
}

// e12RandomHex is the hex suffix of the temporary database names of a replacing
// SQL restore.
func e12RandomHex(size int) string {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return strings.Repeat("0", size*2)
	}

	return hex.EncodeToString(buffer)
}
