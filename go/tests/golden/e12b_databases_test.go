package golden_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"app/internal/database"
	"app/internal/ssh"
	"app/tests/golden"
)

// e12bTransport records every call of an import from a storage, answers the
// scripted replies of the fixture, and applies the sudo prefix of a non-root
// server as the SSH runner does. It also records the stdin that the download
// helper receives, which holds the credentials or the presigned URL.
type e12bTransport struct {
	user      string
	ip        string
	nonRoot   bool
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (t *e12bTransport) Run(_ context.Context, lines []string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	if t.nonRoot {
		lines = ssh.SudoLines(lines, t.user)
	}
	script := strings.Join(lines, "\n")
	command := "ssh -i '/tmp/e12b-key' -- '" + t.user + "'@'" + t.ip + "' '" + e12BatchShell + "'"
	t.processes = append(t.processes, golden.RecordedProcess{Command: command, Input: &script})

	return t.reply(command + "\n" + script)
}

func (t *e12bTransport) RunWithInput(_ context.Context, lines []string, input string) (string, error) {
	remote := strings.Join(lines, "\n")
	if t.nonRoot {
		remote = strings.Join(ssh.SudoLines(lines, t.user), "\n")
	}
	quoted := "'" + strings.ReplaceAll(remote, "'", `'\''`) + "'"
	command := "ssh -i '/tmp/e12b-key' -- '" + t.user + "'@'" + t.ip + "' " + quoted
	t.processes = append(t.processes, golden.RecordedProcess{Command: command, Input: &input})

	return t.reply(command + "\n" + input)
}

func (t *e12bTransport) Copy(_ context.Context, localPath, remotePath string) error {
	content, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	command := "scp -i '/tmp/e12b-key' -- '" + localPath + "' '" + t.user + "'@'" + t.ip + "':'" + remotePath + "'"
	t.processes = append(t.processes, golden.RecordedProcess{
		Command: command,
		Uploads: map[string]string{localPath: string(content)},
	})

	return nil
}

func (t *e12bTransport) reply(haystack string) (string, error) {
	for _, reply := range t.replies {
		if strings.Contains(haystack, reply.Match) {
			return reply.Stdout, nil
		}
	}

	return "", nil
}

// e12bObjects is the object lookup of the storage: the PHP adapter answers it
// from the fixture instead of a provider, so the lookup leaves no call in the
// transcript.
type e12bObjects struct {
	storage database.E12bS3Storage
	now     time.Time
	exists  bool
	size    int64
}

func (o e12bObjects) Exists(_ context.Context, _ string) (bool, error) { return o.exists, nil }
func (o e12bObjects) Size(_ context.Context, _ string) (int64, error)  { return o.size, nil }

func (o e12bObjects) DownloadURL(_ context.Context, key string) (string, error) {
	return database.E12bPresignDownload(o.storage, key, o.now, database.E12bS3ImportCurlTTL)
}

// TestDatabaseImportFromStorageMatchesThePHPTranscripts is the gate of E-12b:
// an import from an S3 storage produces the transcript that the PHP action
// recorded, including the MinIO client helper, the non-root sudo prefix, and
// the error branches.
func TestDatabaseImportFromStorageMatchesThePHPTranscripts(t *testing.T) {
	cases, err := golden.Cases("databases")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !strings.HasPrefix(testCase.Name, "e12-s3-") {
			continue
		}
		testCase := testCase
		ran++
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			user := fixture.Server.String("user")
			if user == "" {
				user = "root"
			}
			transport := &e12bTransport{
				user:    user,
				ip:      fixture.Server.String("ip"),
				nonRoot: user != "root",
				replies: fixture.ServerReplies,
			}

			errorText := e12bRunImport(t, fixture, transport)

			transcript, err := golden.Decode(transport.processes, map[string]string{transport.ip: fixture.Server.String("name")})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			transcript = golden.Normalize(transcript, nil)

			document := golden.Document{
				Operation: fixture.Operation,
				Calls:     transcript.Calls,
				Files:     transcript.Files,
				HTTP:      []golden.HTTPCall{},
				Error:     errorText,
			}
			golden.AssertMatchesExpected(t, document, "databases", testCase.Name, fixture.Compare)
		})
	}
	if ran == 0 {
		t.Fatal("no storage import fixture found")
	}
}

// e12bRunImport builds the import of the fixture and runs it. It returns the
// message that the user sees, in the shape of the PHP transcript.
func e12bRunImport(t *testing.T, fixture *golden.Fixture, transport *e12bTransport) *string {
	t.Helper()

	databaseFixture := fixture.Database
	importFixture := fixture.Raw.Map("import")
	storageFixture := fixture.Raw.Map("storage")
	user := fixture.Server.String("user")
	if user == "" {
		user = "root"
	}
	network := fixture.Destination.String("network")
	if network == "" {
		network = "coolify"
	}

	storage := database.E12bS3Storage{
		Name:     storageFixture.String("name"),
		Type:     e12bDefault(storageFixture.String("type"), "s3"),
		Bucket:   storageFixture.String("bucket"),
		Endpoint: storageFixture.String("endpoint"),
		Region:   storageFixture.String("region"),
		Key:      storageFixture.String("key"),
		Secret:   storageFixture.String("secret"),
	}
	if _, set := storageFixture.Get("use_path_style"); set {
		usePathStyle := storageFixture.Bool("use_path_style")
		storage.UsePathStyle = &usePathStyle
	}
	resource := database.ImportResource{
		Type:      "standalone-" + databaseFixture.String("type"),
		UUID:      databaseFixture.String("uuid"),
		Name:      databaseFixture.String("name"),
		Image:     databaseFixture.String("image"),
		Status:    databaseFixture.String("status"),
		ServerID:  1,
		Server:    database.Server{IP: fixture.Server.String("ip"), User: user, IsFunctional: true},
		Network:   network,
		Container: databaseFixture.String("uuid"),
	}
	source := database.ImportSource{
		Type:              importFixture.String("source"),
		UploadID:          importFixture.String("upload_id"),
		Path:              importFixture.String("path"),
		S3StorageUUID:     importFixture.String("s3_storage_uuid"),
		DumpAll:           importFixture.Bool("dump_all"),
		ReplaceExisting:   importFixture.Bool("replace_existing"),
		KeepOwners:        importFixture.Bool("keep_owners"),
		SQLiteDatabase:    importFixture.String("sqlite_database"),
		RestoreMySQLUsers: importFixture.Bool("restore_mysql_users"),
	}
	options := database.ImportOptions{
		OperationID: "11111111-1111-4111-8111-111111111111",
		HelperImage: "docker.io/coollabsio/coolify-helper:" + fixture.Versions.Helper,
		RcloneImage: "docker.io/rclone/rclone:" + fixture.Versions.Helper,
		TeamID:      int64(fixture.Team.Int("id")),
		Network:     network,
		Now:         fixture.Now,
		S3Storage:   &storage,
		S3Objects: e12bObjects{
			storage: storage,
			now:     fixture.Now,
			// exists and object_size answer the lookup of the PHP adapter.
			exists: e12bDefaultBool(storageFixture, "exists", true),
			size:   e12bDefaultSize(storageFixture),
		},
	}
	if uuid := importFixture.String("s3_storage_uuid"); uuid != storageFixture.String("uuid") {
		// The PHP lookup finds no usable storage of the team with that uuid.
		options.S3Storage = nil
	}

	_, err := database.ImportDatabase(context.Background(), transport, resource, source, options)
	if err == nil {
		return nil
	}
	text := err.Error()
	var importError database.ImportError
	if errors.As(err, &importError) {
		text = "DatabaseImportException: " + importError.Message
	}

	return &text
}

// e12bDefaultBool reads a fixture flag that may be left out.
func e12bDefaultBool(fixture golden.Map, key string, fallback bool) bool {
	if _, set := fixture.Get(key); !set {
		return fallback
	}

	return fixture.Bool(key)
}

// e12bDefaultSize is the object size that the fixture fixes, or the size that
// the PHP adapter answers when it leaves it out.
func e12bDefaultSize(fixture golden.Map) int64 {
	if _, set := fixture.Get("object_size"); !set {
		return 2048
	}

	return int64(fixture.Int("object_size"))
}

func e12bDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}
