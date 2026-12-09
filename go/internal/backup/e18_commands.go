package backup

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"app/internal/docker"
)

// e18SqliteDataDirectory is StandaloneSqlite::DATA_DIRECTORY.
const e18SqliteDataDirectory = "/var/lib/sqlite"

// e18SqliteDatabasesPattern is StandaloneSqlite::DATABASES_PATTERN.
var e18SqliteDatabasesPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(,[A-Za-z0-9][A-Za-z0-9._-]*)*$`)

// e18DirectoryCommands is backupDirectoryCommands(): create the folder and,
// on a server with a non-root SSH user, give that user the folder.
func (r E18Run) e18DirectoryCommands() []string {
	backupDirectory := r.e18BackupDir()
	commands := []string{"mkdir -p " + e18Escape(backupDirectory)}
	if r.Server.IsNonRoot() {
		path := e18Escape(backupDirectory)
		commands = append(commands, "find "+path+" -user root -exec chown -h "+
			r.Server.User+":"+r.Server.User+" {} + && chmod o-rwx "+path)
	}

	return commands
}

// e18WriteBackupFileAsRoot wraps every line that writes the backup file in one
// root shell, so a non-root SSH user's shell does not open the redirect.
func e18WriteBackupFileAsRoot(commands []string, backupLocation string) []string {
	redirect := "> " + e18Escape(backupLocation)
	wrapped := make([]string, 0, len(commands))
	for _, command := range commands {
		if strings.Contains(command, redirect) {
			command = "sh -c " + e18Escape(command)
		}
		wrapped = append(wrapped, command)
	}

	return wrapped
}

// e18BackupFilename is the file name of one database dump, with the leading
// slash that the PHP job keeps on backup_file.
func (r E18Run) e18BackupFilename(database string, executionUUID string) string {
	timestamp := r.e18Timestamp()

	switch r.Target.Kind {
	case "postgresql":
		if r.Target.DumpAll {
			return fmt.Sprintf("/pg-dump-all-%d-%s.gz", timestamp, executionUUID)
		}

		return fmt.Sprintf("/pg-dump-%s-%d-%s.dmp", e18BackupFilenamePart(database), timestamp, executionUUID)
	case "mysql":
		if r.Target.DumpAll {
			return fmt.Sprintf("/mysql-dump-all-%d-%s.gz", timestamp, executionUUID)
		}

		return fmt.Sprintf("/mysql-dump-%s-%d-%s.dmp", e18BackupFilenamePart(database), timestamp, executionUUID)
	case "mariadb":
		if r.Target.DumpAll {
			return fmt.Sprintf("/mariadb-dump-all-%d-%s.gz", timestamp, executionUUID)
		}

		return fmt.Sprintf("/mariadb-dump-%s-%d-%s.dmp", e18BackupFilenamePart(database), timestamp, executionUUID)
	case "mongodb":
		name := database
		if name == "*" {
			name = "all"
		} else if index := strings.IndexByte(name, ':'); index >= 0 {
			name = name[:index]
		}

		return fmt.Sprintf("/mongo-dump-%s-%d-%s.tar.gz", e18BackupFilenamePart(name), timestamp, executionUUID)
	case "clickhouse":
		return fmt.Sprintf("/clickhouse-backup-%d-%s.zip", timestamp, executionUUID)
	case "sqlite":
		return fmt.Sprintf("/sqlite-backup-%s-%d-%s.gz", database, timestamp, executionUUID)
	default:
		return fmt.Sprintf("/backup-%d-%s", timestamp, executionUUID)
	}
}

// e18DumpCommands builds the batch that writes one database dump.
func (r E18Run) e18DumpCommands(database, backupLocation string) ([]string, error) {
	switch r.Target.Kind {
	case "postgresql":
		return r.e18PostgresDumpCommands(database, backupLocation)
	case "mysql":
		return r.e18MysqlDumpCommands(database, backupLocation, "mysqldump", r.Target.MysqlRootPassword, r.mysqlAccount)
	case "mariadb":
		return r.e18MysqlDumpCommands(database, backupLocation, "mariadb-dump", r.Target.MariadbRootPassword, r.mariadbAccount)
	case "mongodb":
		return r.e18MongoDumpCommands(database, backupLocation)
	case "clickhouse":
		commands := r.e18DirectoryCommands()
		archiveName := strings.TrimPrefix(backupLocation, r.e18BackupDir())
		archiveName = strings.TrimPrefix(archiveName, "/")
		clickhouse, err := ClickhouseBackupCommands(r.Target.e18ContainerName(), database, archiveName, r.e18BackupDir())
		if err != nil {
			return nil, err
		}

		return append(commands, clickhouse...), nil
	case "sqlite":
		return r.e18SqliteDumpCommands(database, backupLocation)
	default:
		return nil, fmt.Errorf("unsupported database type %q", r.Target.Kind)
	}
}

// e18PostgresDumpCommands is backup_standalone_postgresql() with the output of
// the command exactly as the PHP job builds it.
func (r E18Run) e18PostgresDumpCommands(database, backupLocation string) ([]string, error) {
	commands := r.e18DirectoryCommands()
	backupCommand := "docker exec"
	if r.Target.PostgresPassword != "" {
		backupCommand += " -e PGPASSWORD=" + e18Escape(r.Target.PostgresPassword)
	}
	if host := PostgresClientHost(e18StringPointer(r.Target.Image)); host != nil {
		backupCommand += " -e PGHOST=" + e18Escape(*host)
	}
	container := e18Escape(r.Target.e18ContainerName())
	username := e18Escape(r.Target.PostgresUser)
	if r.Target.DumpAll {
		backupCommand += " " + container + " pg_dumpall --username " + username
		commands = append(commands, r.e18CompressedDumpCommand(backupCommand, backupLocation))
	} else {
		if err := ValidateShellSafePath(database, "database name"); err != nil {
			return nil, err
		}
		backupCommand += " " + container + " pg_dump --format=custom --username " + username +
			" " + e18Escape(database) + " > " + e18Escape(backupLocation)
		commands = append(commands, backupCommand)
	}

	return e18WriteBackupFileAsRoot(commands, backupLocation), nil
}

// e18MysqlDumpCommands is backup_standalone_mysql() or
// backup_standalone_mariadb(). account is the account that the service probe
// accepted, nil for a standalone database.
func (r E18Run) e18MysqlDumpCommands(database, backupLocation, dumpTool, rootPassword string, account *e18MysqlAccount) ([]string, error) {
	commands := r.e18DirectoryCommands()
	login := e18MysqlDumpLoginArguments(account, rootPassword)
	container := e18Escape(r.Target.e18ContainerName())
	if r.Target.DumpAll {
		dumpCommand := "docker exec " + container + " " + dumpTool + " " + login +
			" --all-databases --single-transaction --quick --lock-tables=false"
		commands = append(commands, r.e18CompressedDumpCommand(dumpCommand, backupLocation))
	} else {
		if err := ValidateShellSafePath(database, "database name"); err != nil {
			return nil, err
		}
		commands = append(commands, "docker exec "+container+" "+dumpTool+" "+login+
			" "+e18Escape(database)+" > "+e18Escape(backupLocation))
	}

	return e18WriteBackupFileAsRoot(commands, backupLocation), nil
}

// e18MysqlDumpLoginArguments is mysqlDumpLoginArguments().
func e18MysqlDumpLoginArguments(account *e18MysqlAccount, rootPassword string) string {
	user := "root"
	password := rootPassword
	if account != nil {
		user = account.User
		password = account.Password
	}
	arguments := e18MysqlLoginArguments(user, e18StringPointer(password))
	if user != "root" {
		arguments += " --no-tablespaces"
	}

	return arguments
}

// e18MysqlLoginArguments is mysqlLoginArguments().
func e18MysqlLoginArguments(user string, password *string) string {
	arguments := "-u root"
	if user != "root" {
		arguments = "-u " + e18Escape(user)
	}
	if password != nil && *password != "" {
		arguments += " -p" + e18Escape(*password)
	}

	return arguments
}

// e18MongoDumpCommands is backup_standalone_mongodb().
func (r E18Run) e18MongoDumpCommands(database, backupLocation string) ([]string, error) {
	url := r.Target.MongoInternalURL
	if e18Blank(url) {
		if e18Blank(r.Target.MongoRootUsername) || e18Blank(r.Target.MongoRootPassword) {
			return nil, fmt.Errorf("MongoDB credentials not found. Ensure MONGO_INITDB_ROOT_USERNAME and MONGO_INITDB_ROOT_PASSWORD environment variables are available in the container")
		}
		url = "mongodb://" + e18RawURLEncode(r.Target.MongoRootUsername) + ":" +
			e18RawURLEncode(r.Target.MongoRootPassword) + "@" + r.Target.e18ContainerName() + ":27017"
	}

	container := e18Escape(r.Target.e18ContainerName())
	escapedURL := e18Escape(url)
	escapedLocation := e18Escape(backupLocation)
	commands := r.e18DirectoryCommands()
	legacyImage := strings.HasPrefix(r.Target.Image, "mongo:4")

	if database == "all" {
		if legacyImage {
			commands = append(commands, "docker exec "+container+" mongodump --uri="+escapedURL+
				" --gzip --archive > "+escapedLocation)
		} else {
			commands = append(commands, "docker exec "+container+
				" mongodump --authenticationDatabase=admin --uri="+escapedURL+" --gzip --archive > "+escapedLocation)
		}

		return e18WriteBackupFileAsRoot(commands, backupLocation), nil
	}

	databaseName := database
	collections := []string{}
	if index := strings.IndexByte(database, ':'); index >= 0 {
		databaseName = database[:index]
		collections = strings.Split(database[index+1:], ",")
	}
	if err := ValidateShellSafePath(databaseName, "database name"); err != nil {
		return nil, err
	}
	escapedDatabase := e18Escape(databaseName)

	if len(collections) == 0 {
		if legacyImage {
			commands = append(commands, "docker exec "+container+" mongodump --uri="+escapedURL+
				" --gzip --archive > "+escapedLocation)
		} else {
			commands = append(commands, "docker exec "+container+" mongodump --authenticationDatabase=admin --uri="+
				escapedURL+" --db "+escapedDatabase+" --gzip --archive > "+escapedLocation)
		}

		return e18WriteBackupFileAsRoot(commands, backupLocation), nil
	}

	escapedCollections := make([]string, 0, len(collections))
	for _, collection := range collections {
		collection = strings.TrimSpace(collection)
		if err := ValidateShellSafePath(collection, "collection name"); err != nil {
			return nil, err
		}
		escapedCollections = append(escapedCollections, e18Escape(collection))
	}
	exclude := " --excludeCollection " + strings.Join(escapedCollections, " --excludeCollection ")
	if legacyImage {
		commands = append(commands, "docker exec "+container+" mongodump --uri="+escapedURL+
			" --gzip"+exclude+" --archive > "+escapedLocation)
	} else {
		commands = append(commands, "docker exec "+container+" mongodump --authenticationDatabase=admin --uri="+
			escapedURL+" --db "+escapedDatabase+" --gzip"+exclude+" --archive > "+escapedLocation)
	}

	return e18WriteBackupFileAsRoot(commands, backupLocation), nil
}

// e18SqliteDumpCommands is backup_standalone_sqlite().
func (r E18Run) e18SqliteDumpCommands(database, backupLocation string) ([]string, error) {
	if !e18SqliteDatabasesPattern.MatchString(database) {
		return nil, fmt.Errorf("Invalid database file name: %s", database)
	}
	script := `f=$(mktemp) && sqlite3 -readonly ` + e18Escape(e18SqliteDataDirectory+"/"+database) +
		` '.timeout 10000' "VACUUM INTO '$f'" && cat "$f"; s=$?; rm -f "$f"; exit $s`
	dumpCommand := "docker exec " + e18Escape(r.Target.e18ContainerName()) + " sh -c " + e18Escape(script)
	commands := append(r.e18DirectoryCommands(), r.e18CompressedDumpCommand(dumpCommand, backupLocation))

	return e18WriteBackupFileAsRoot(commands, backupLocation), nil
}

// e18CompressedDumpCommand pipes a dump through the compressor of the helper
// image and keeps the exit status of the dump, as pipeToFileKeepingExitStatus
// does.
func (r E18Run) e18CompressedDumpCommand(dumpCommand, backupLocation string) string {
	compressor := CompressorCommand(r.CompressionPercentage)
	script := "compressor=$(" + compressor + "); exec $compressor"
	sink := "docker run --rm -i " + e18Escape(r.HelperImage) + " sh -c " + e18Escape(script)

	return "status=$( { { " + dumpCommand + "; echo $? >&3; } | " + sink + " > " + e18Escape(backupLocation) +
		"; } 3>&1 ) && [ \"$status\" -eq 0 ]"
}

// e18SizeCommand is calculate_size().
func e18SizeCommand(backupLocation string) string {
	return "du -b " + e18Escape(backupLocation) + " | cut -f1"
}

// e18RawURLEncode is rawurlencode().
func e18RawURLEncode(value string) string {
	var encoded strings.Builder
	for i := 0; i < len(value); i++ {
		char := value[i]
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '-' || char == '_' || char == '.' || char == '~' {
			encoded.WriteByte(char)

			continue
		}
		encoded.WriteString(fmt.Sprintf("%%%02X", char))
	}

	return encoded.String()
}

// e18MysqlAccount is one account that a service database accepts.
type e18MysqlAccount struct {
	User     string
	Password string
}

// e18MysqlAccounts is the ordered candidate list of
// resolveServiceMysqlAccount(): root with its password, root without one, and
// the application user.
func e18MysqlAccounts(envs []string, prefixes []string) []e18MysqlAccount {
	value := func(name string) string {
		for _, prefix := range prefixes {
			for _, line := range envs {
				if strings.HasPrefix(line, prefix+"_"+name+"=") {
					if found := strings.TrimPrefix(line, prefix+"_"+name+"="); found != "" {
						return found
					}
				}
			}
		}

		return ""
	}

	candidates := []e18MysqlAccount{
		{User: "root", Password: value("ROOT_PASSWORD")},
		{User: "root"},
		{User: value("USER"), Password: value("PASSWORD")},
	}
	accounts := make([]e18MysqlAccount, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.User == "" {
			continue
		}
		duplicate := false
		for _, account := range accounts {
			if account == candidate {
				duplicate = true

				break
			}
		}
		if !duplicate {
			accounts = append(accounts, candidate)
		}
	}

	return accounts
}

// e18MysqlAccountProbe is the command that tests one account.
func (r E18Run) e18MysqlAccountProbe(client string, account e18MysqlAccount) string {
	password := e18StringPointer(account.Password)
	login := e18MysqlLoginArguments(account.User, password)

	return "docker exec " + e18Escape(r.Target.e18ContainerName()) + " " + client + " " + login +
		" -N -e 'SELECT 1' >/dev/null 2>&1 && echo ok"
}

// e18EnvCommand is the container environment read of a service database.
func (r E18Run) e18EnvCommand() string {
	container := e18Escape(r.Target.e18ContainerName())
	switch r.Target.Kind {
	case "postgresql":
		return "docker exec " + container + " env | grep -E '^(POSTGRES|PGUSER=)'"
	case "mysql":
		return "docker exec " + container + " env | grep MYSQL_"
	case "mariadb":
		return "docker exec " + container + " env"
	case "mongodb":
		return "docker exec " + container + " env | grep MONGO_INITDB_"
	default:
		return ""
	}
}

// e18DeleteLocalFiles is deleteBackupsLocally(): remove the files, then remove
// a folder that this left empty.
func e18DeleteLocalFiles(ctx context.Context, transport E18Transport, files []string) error {
	if len(files) == 0 {
		return nil
	}
	quoted := make([]string, 0, len(files))
	folders := []string{}
	seen := map[string]bool{}
	for _, file := range files {
		quoted = append(quoted, e18Escape(file))
		folder := e18Dirname(file)
		if !seen[folder] {
			seen[folder] = true
			folders = append(folders, folder)
		}
	}
	if _, err := transport.Run(ctx, []string{"rm -f " + strings.Join(quoted, " ")}); err != nil {
		return err
	}
	for _, folder := range folders {
		if err := e18DeleteEmptyBackupFolder(ctx, transport, folder); err != nil {
			return err
		}
	}

	return nil
}

func e18DeleteEmptyBackupFolder(ctx context.Context, transport E18Transport, folder string) error {
	escaped := e18Escape(folder)
	parent := e18Escape(e18Dirname(folder))
	check, err := transport.Run(ctx, []string{"[ -d " + escaped + " ] && [ -z \"$(ls -A " + escaped +
		")\" ] && echo 'empty' || echo 'not empty'"})
	if err != nil {
		return err
	}
	if strings.TrimSpace(check) != "empty" {
		return nil
	}
	if _, err := transport.Run(ctx, []string{"rmdir " + escaped}); err != nil {
		return err
	}
	parentCheck, err := transport.Run(ctx, []string{"[ -d " + parent + " ] && [ -z \"$(ls -A " + parent +
		")\" ] && echo 'empty' || echo 'not empty'"})
	if err != nil {
		return err
	}
	if strings.TrimSpace(parentCheck) == "empty" {
		if _, err := transport.Run(ctx, []string{"rmdir " + parent}); err != nil {
			return err
		}
	}

	return nil
}

// e18Dirname mirrors PHP dirname() for absolute paths.
func e18Dirname(path string) string {
	trimmed := strings.TrimRight(path, "/")
	if index := strings.LastIndexByte(trimmed, '/'); index >= 0 {
		if index == 0 {
			return "/"
		}

		return trimmed[:index]
	}

	return "."
}

// e18RemoteImageName is getFullImageName(): the helper image and its version.
func (r E18Run) e18RemoteImageName() string {
	return r.HelperImage
}

// e18DockerRemoveCommand is dockerRemoveCommand().
func e18DockerRemoveCommand(container string) string {
	return docker.IgnoreDockerError("docker rm -f "+e18Escape(container), "No such container:")
}
