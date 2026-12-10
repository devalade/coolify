package feature_test

import (
	"os"
	"strings"
	"testing"
)

// TestE20gGoImagesCarryAnSSHClient is the gate of the sixth E-20g fix: the SSH
// transport shells out to ssh, and an image without openssh-client fails every
// server action that needs it.
func TestE20gGoImagesCarryAnSSHClient(t *testing.T) {
	for _, path := range []string{"../../Dockerfile", "../../docker/development/Dockerfile"} {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if !strings.Contains(string(contents), "openssh-client") {
			t.Errorf("%s has no openssh-client, so the SSH transport cannot run", path)
		}
	}
}
