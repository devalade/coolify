package backup_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"app/internal/backup"
	"app/models"
)

type p15Fixtures struct {
	Compression []struct {
		Configured     any    `json:"configured"`
		WantPercentage int    `json:"want_percentage"`
		WantCommand    string `json:"want_command"`
	} `json:"compression"`

	Extensions []struct {
		Name        string `json:"name"`
		WantAllowed bool   `json:"want_allowed"`
	} `json:"extensions"`

	Uploads []struct {
		Name     string `json:"name"`
		Content  string `json:"content"`
		MaxBytes int64  `json:"max_bytes"`
		Want     bool   `json:"want"`
	} `json:"uploads"`

	SQLContains []struct {
		SQL  string `json:"sql"`
		Want bool   `json:"want"`
	} `json:"sql_contains"`

	SQLFiles []struct {
		Name    string `json:"name"`
		Content string `json:"content"`
		Gzip    bool   `json:"gzip"`
		Want    bool   `json:"want"`
	} `json:"sql_files"`

	Clickhouse []struct {
		Container string   `json:"container"`
		Database  string   `json:"database"`
		Archive   string   `json:"archive"`
		Directory string   `json:"directory"`
		Want      []string `json:"want"`
		WantError *string  `json:"want_error_prefix"`
		Error     *string  `json:"error"`
	} `json:"clickhouse"`

	ClickhouseCleanup []struct {
		Container string  `json:"container"`
		Archive   string  `json:"archive"`
		Want      *string `json:"want"`
		Error     *string `json:"error"`
	} `json:"clickhouse_cleanup"`

	Postgres struct {
		IsSupabase []struct {
			Image *string `json:"image"`
			Want  bool    `json:"want"`
		} `json:"is_supabase"`
		ClientHost []struct {
			Image *string `json:"image"`
			Want  *string `json:"want"`
		} `json:"client_host"`
		ShellExpression string `json:"shell_expression"`
		FromEnv         []struct {
			Lines []string `json:"lines"`
			Want  string   `json:"want"`
		} `json:"from_env"`
	} `json:"postgres"`

	Rclone struct {
		Download []struct {
			Type      string  `json:"type"`
			Endpoint  *string `json:"endpoint"`
			Container string  `json:"container"`
			Remote    string  `json:"remote"`
			Local     string  `json:"local"`
			Want      string  `json:"want"`
		} `json:"download"`
		Upload []struct {
			Type      string  `json:"type"`
			Endpoint  *string `json:"endpoint"`
			Container string  `json:"container"`
			Local     string  `json:"local"`
			Remote    string  `json:"remote"`
			Want      string  `json:"want"`
		} `json:"upload"`
		Remove []struct {
			Container string `json:"container"`
			Want      string `json:"want"`
		} `json:"remove"`
		Image []struct {
			ConfiguredImage   string `json:"configured_image"`
			Registry          string `json:"registry"`
			EffectiveRegistry string `json:"effective_registry"`
			Want              string `json:"want"`
		} `json:"image"`
	} `json:"rclone"`
}

func p15LoadFixtures(t *testing.T) p15Fixtures {
	t.Helper()

	contents, err := os.ReadFile(filepath.Join("testdata", "fixtures.json"))
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}

	var fixtures p15Fixtures
	if err := json.Unmarshal(contents, &fixtures); err != nil {
		t.Fatalf("decode fixtures: %v", err)
	}

	return fixtures
}

func p15TempFile(t *testing.T, name string, contents []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}

	return path
}

// p15PHPInt casts a fixture value the way PHP casts it to int.
func p15PHPInt(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case string:
		trimmed := strings.TrimSpace(typed)
		digits := 0
		if len(trimmed) > 0 && (trimmed[0] == '+' || trimmed[0] == '-') {
			digits = 1
		}
		for digits < len(trimmed) && trimmed[digits] >= '0' && trimmed[digits] <= '9' {
			digits++
		}
		number, err := strconv.Atoi(trimmed[:digits])
		if err != nil {
			return 0
		}

		return number
	default:
		return 0
	}
}

func TestP15CompressionFixtures(t *testing.T) {
	for _, test := range p15LoadFixtures(t).Compression {
		configured := p15PHPInt(test.Configured)
		if got := backup.CPUPercentage(configured); got != test.WantPercentage {
			t.Errorf("CPUPercentage(%#v) = %d, want %d", test.Configured, got, test.WantPercentage)
		}
		if got := backup.CompressorCommand(configured); got != test.WantCommand {
			t.Errorf("CompressorCommand(%#v) = %q, want %q", test.Configured, got, test.WantCommand)
		}
	}
}

func TestP15ExtensionFixtures(t *testing.T) {
	for _, test := range p15LoadFixtures(t).Extensions {
		if got := backup.HasAllowedExtension(test.Name); got != test.WantAllowed {
			t.Errorf("HasAllowedExtension(%q) = %v, want %v", test.Name, got, test.WantAllowed)
		}
	}
}

func TestP15UploadFixtures(t *testing.T) {
	for _, test := range p15LoadFixtures(t).Uploads {
		contents, err := base64.StdEncoding.DecodeString(test.Content)
		if err != nil {
			t.Fatalf("decode %s: %v", test.Name, err)
		}
		path := p15TempFile(t, "upload", contents)
		upload := backup.Upload{OriginalName: test.Name, Size: int64(len(contents)), Path: path}

		if got := backup.IsUploadAllowed(upload, test.MaxBytes); got != test.Want {
			t.Errorf("IsUploadAllowed(%q, %d bytes, max %d) = %v, want %v", test.Name, len(contents), test.MaxBytes, got, test.Want)
		}
	}
}

func TestP15PostgresProgramScanFixtures(t *testing.T) {
	fixtures := p15LoadFixtures(t)

	for _, test := range fixtures.SQLContains {
		if got := backup.ContainsPostgresProgramExecution(test.SQL); got != test.Want {
			t.Errorf("ContainsPostgresProgramExecution(%q) = %v, want %v", test.SQL, got, test.Want)
		}
	}

	for _, test := range fixtures.SQLFiles {
		contents, err := base64.StdEncoding.DecodeString(test.Content)
		if err != nil {
			t.Fatalf("decode %s: %v", test.Name, err)
		}
		path := p15TempFile(t, test.Name, contents)

		if got := backup.FileContainsPostgresProgramExecution(path); got != test.Want {
			t.Errorf("FileContainsPostgresProgramExecution(%s, gzip %v) = %v, want %v", test.Name, test.Gzip, got, test.Want)
		}
	}
}

func TestP15ClickhouseFixtures(t *testing.T) {
	fixtures := p15LoadFixtures(t)

	for _, test := range fixtures.Clickhouse {
		commands, err := backup.ClickhouseBackupCommands(test.Container, test.Database, test.Archive, test.Directory)

		switch {
		case test.Error == nil && err != nil:
			t.Errorf("ClickhouseBackupCommands(%q, %q, %q, %q) error: %v", test.Container, test.Database, test.Archive, test.Directory, err)
		case test.Error != nil && err == nil:
			t.Errorf("ClickhouseBackupCommands(%q, %q, %q, %q) = %v, want error %q", test.Container, test.Database, test.Archive, test.Directory, commands, *test.Error)
		case test.Error != nil && err != nil:
			if err.Error() != *test.Error {
				t.Errorf("ClickhouseBackupCommands error = %q, want %q", err.Error(), *test.Error)
			}
		case !reflect.DeepEqual(commands, test.Want):
			t.Errorf("ClickhouseBackupCommands(%q, %q, %q, %q) = %#v, want %#v", test.Container, test.Database, test.Archive, test.Directory, commands, test.Want)
		}
	}

	for _, test := range fixtures.ClickhouseCleanup {
		command, err := backup.ClickhouseBackupCleanupCommand(test.Container, test.Archive)

		switch {
		case test.Error == nil && err != nil:
			t.Errorf("ClickhouseBackupCleanupCommand(%q, %q) error: %v", test.Container, test.Archive, err)
		case test.Error != nil && err == nil:
			t.Errorf("ClickhouseBackupCleanupCommand(%q, %q) = %q, want error %q", test.Container, test.Archive, command, *test.Error)
		case test.Error != nil && err != nil:
			if err.Error() != *test.Error {
				t.Errorf("ClickhouseBackupCleanupCommand error = %q, want %q", err.Error(), *test.Error)
			}
		case test.Want != nil && command != *test.Want:
			t.Errorf("ClickhouseBackupCleanupCommand(%q, %q) = %q, want %q", test.Container, test.Archive, command, *test.Want)
		}
	}
}

func TestP15PostgresUserFixtures(t *testing.T) {
	fixtures := p15LoadFixtures(t).Postgres

	for _, test := range fixtures.IsSupabase {
		if got := backup.IsSupabaseImage(test.Image); got != test.Want {
			t.Errorf("IsSupabaseImage(%v) = %v, want %v", p15Value(test.Image), got, test.Want)
		}
	}

	for _, test := range fixtures.ClientHost {
		got := backup.PostgresClientHost(test.Image)
		if !p15EqualPointers(got, test.Want) {
			t.Errorf("PostgresClientHost(%v) = %v, want %v", p15Value(test.Image), p15Value(got), p15Value(test.Want))
		}
	}

	if got := backup.PostgresShellExpression(); got != fixtures.ShellExpression {
		t.Errorf("PostgresShellExpression() = %q, want %q", got, fixtures.ShellExpression)
	}

	for _, test := range fixtures.FromEnv {
		if got := backup.PostgresUserFromEnvLines(test.Lines); got != test.Want {
			t.Errorf("PostgresUserFromEnvLines(%q) = %q, want %q", test.Lines, got, test.Want)
		}
	}
}

func TestP15RcloneFixtures(t *testing.T) {
	fixtures := p15LoadFixtures(t).Rclone

	for _, test := range fixtures.Download {
		transfer := p15Transfer(test.Type, test.Endpoint, test.Container)
		command, err := transfer.DownloadCommand(test.Remote, test.Local)
		if err != nil {
			t.Fatalf("DownloadCommand(%q, %q): %v", test.Remote, test.Local, err)
		}
		if command != test.Want {
			t.Errorf("DownloadCommand(%q, %q) = %q, want %q", test.Remote, test.Local, command, test.Want)
		}
	}

	for _, test := range fixtures.Upload {
		transfer := p15Transfer(test.Type, test.Endpoint, test.Container)
		command, err := transfer.UploadCommand(test.Local, test.Remote)
		if err != nil {
			t.Fatalf("UploadCommand(%q, %q): %v", test.Local, test.Remote, err)
		}
		if command != test.Want {
			t.Errorf("UploadCommand(%q, %q) = %q, want %q", test.Local, test.Remote, command, test.Want)
		}
	}

	for _, test := range fixtures.Remove {
		transfer := p15Transfer("sftp", p15Pointer("sftp://example.com/base"), test.Container)
		if got := transfer.RemoveCommand(); got != test.Want {
			t.Errorf("RemoveCommand(%q) = %q, want %q", test.Container, got, test.Want)
		}
	}

	for _, test := range fixtures.Image {
		got := backup.RcloneImage(test.ConfiguredImage, test.Registry, test.EffectiveRegistry)
		if got != test.Want {
			t.Errorf("RcloneImage(%q, %q, %q) = %q, want %q", test.ConfiguredImage, test.Registry, test.EffectiveRegistry, got, test.Want)
		}
	}
}

func p15Transfer(storageType string, endpoint *string, container string) *backup.RcloneTransfer {
	return &backup.RcloneTransfer{
		Storage: &models.S3Storage{
			Type:     models.BackupStorageType(storageType),
			Endpoint: endpoint,
		},
		Server:    &models.Server{User: "root"},
		Container: container,
	}
}

func p15Pointer(value string) *string {
	return &value
}

func p15Value(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}

func p15EqualPointers(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}

	return *left == *right
}
