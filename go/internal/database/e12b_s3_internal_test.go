package database

import (
	"context"
	"strings"
	"testing"
)

// e12bResolveTransport answers the probe of the pinned addresses.
type e12bResolveTransport struct {
	output string
	calls  []string
}

func (t *e12bResolveTransport) Run(_ context.Context, lines []string) (string, error) {
	t.calls = append(t.calls, strings.Join(lines, "\n"))

	return t.output, nil
}

func (t *e12bResolveTransport) Copy(_ context.Context, _, _ string) error { return nil }

// TestE12bMinioResolveProbesTheReachableAddress proves that a storage with more
// than one validated address pins the one that the helper network reaches, as
// S3Storage::minioClientResolveOptions() does.
func TestE12bMinioResolveProbesTheReachableAddress(t *testing.T) {
	transport := &e12bResolveTransport{output: "10.0.0.2\n"}
	storage := E12bS3Storage{ResolveEntries: []string{"s3.example.com:443=10.0.0.1", "s3.example.com:443=10.0.0.2"}}
	options := ImportOptions{Network: "coolify", HelperImage: "docker.io/coollabsio/coolify-helper:1.0.0-golden"}

	resolve := e12bMinioClientResolveOptions(context.Background(), transport, storage, options)
	if resolve != " --resolve 's3.example.com:443=10.0.0.2'" {
		t.Fatalf("resolve option = %q", resolve)
	}
	if len(transport.calls) != 1 {
		t.Fatalf("probe calls = %d", len(transport.calls))
	}
	probe := transport.calls[0]
	for _, want := range []string{"docker run --rm --network 'coolify'", "10.0.0.1", "10.0.0.2", "/dev/tcp/$ip/443"} {
		if !strings.Contains(probe, want) {
			t.Fatalf("probe %q does not contain %q", probe, want)
		}
	}
}

// TestE12bMinioResolveKeepsTheFirstAddressWhenNoneAnswers proves the fallback:
// mc then reports the real connection error of the first address.
func TestE12bMinioResolveKeepsTheFirstAddressWhenNoneAnswers(t *testing.T) {
	transport := &e12bResolveTransport{}
	storage := E12bS3Storage{ResolveEntries: []string{"s3.example.com:443=10.0.0.1", "s3.example.com:443=10.0.0.2"}}
	options := ImportOptions{Network: "coolify", HelperImage: "docker.io/coollabsio/coolify-helper:1.0.0-golden"}

	resolve := e12bMinioClientResolveOptions(context.Background(), transport, storage, options)
	if resolve != " --resolve 's3.example.com:443=10.0.0.1'" {
		t.Fatalf("resolve option = %q", resolve)
	}
}
