package reicons

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSpriteMatchesPHP proves the embedded sprite and its version are the output
// of the PHP class. It skips when PHP or the PHP sources are not available.
func TestSpriteMatchesPHP(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not installed")
	}
	source, err := filepath.Abs("../../../app/Support/Reicons.php")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source); err != nil {
		t.Skip("the PHP sources are not available")
	}

	script := `require $argv[1]; echo App\Support\Reicons::spriteUrl(), "\n", App\Support\Reicons::sprite();`
	output, err := exec.Command(php, "-r", script, source).Output()
	if err != nil {
		t.Fatalf("run PHP: %v", err)
	}
	url, expected, found := strings.Cut(string(output), "\n")
	if !found {
		t.Fatalf("unexpected PHP output %q", output[:min(len(output), 80)])
	}
	if url != SpriteURL() {
		t.Fatalf("SpriteURL() = %q, PHP says %q", SpriteURL(), url)
	}
	if Sprite() != expected {
		t.Fatal("the embedded sprite differs from Reicons::sprite()")
	}
}

func TestSpriteIsAnSVGOfSymbols(t *testing.T) {
	if !strings.HasPrefix(Sprite(), `<svg xmlns="http://www.w3.org/2000/svg"><symbol id="`) || !strings.HasSuffix(Sprite(), "</symbol></svg>") {
		t.Fatal("the sprite is not an svg document of symbols")
	}
	for _, icon := range []string{`id="fire"`, `id="shield-alert"`, `id="star-filled"`} {
		if !strings.Contains(Sprite(), icon) {
			t.Fatalf("the sprite has no %s", icon)
		}
	}
}
