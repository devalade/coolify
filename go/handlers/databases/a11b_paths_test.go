package databases

import "testing"

// TestA11bStoragePathsStayInsideTheResourceDirectory is the security gate of
// the storage endpoints: a tenant mount path never leaves the directory that
// Coolify manages.
func TestA11bStoragePathsStayInsideTheResourceDirectory(t *testing.T) {
	const base = "/data/coolify/databases/a11b-db"

	confined := []struct {
		path string
		want string
	}{
		{"/etc/app.conf", base + "/etc/app.conf"},
		{"//etc//app.conf", base + "/etc/app.conf"},
		{"conf/app.conf", base + "/conf/app.conf"},
	}
	for _, testCase := range confined {
		got, err := a11bConfineFileMountPath(base, testCase.path, "file storage path")
		if err != nil {
			t.Fatalf("%s: %v", testCase.path, err)
		}
		if got != testCase.want {
			t.Fatalf("%s: got %q, want %q", testCase.path, got, testCase.want)
		}
	}

	for _, path := range []string{"/../escape", "/a/../../escape", "/etc/../.."} {
		if _, err := a11bConfineFileMountPath(base, path, "file storage path"); err == nil {
			t.Fatalf("%s: accepted a path that leaves the resource directory", path)
		}
	}
	for _, path := range []string{"/etc/app;rm -rf /", "/etc/$(id)", "/etc/`id`"} {
		if _, err := a11bValidateFileMountPath(path, "file storage path"); err == nil {
			t.Fatalf("%s: accepted a shell metacharacter", path)
		}
	}

	absolute, err := a11bResolveHostPath(base, "/srv/app.conf", "storage source path")
	if err != nil || absolute != "/srv/app.conf" {
		t.Fatalf("an absolute host path: got %q, %v", absolute, err)
	}
	if _, err := a11bResolveHostPath(base, "../escape", "storage source path"); err == nil {
		t.Fatal("a relative path that leaves the resource directory was accepted")
	}
}
