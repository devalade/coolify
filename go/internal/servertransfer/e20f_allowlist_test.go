package servertransfer

import (
	"strings"
	"testing"
)

// TestE20fBundleEndpointHonoursTheInstanceAllowlist is the gate of the E-20f import fix: a backup endpoint on a
// private address passes when the instance allowlist names its host, or lists its address or CIDR range, and fails
// otherwise. The import handler passed no allowlist, so every private endpoint was refused.
func TestE20fBundleEndpointHonoursTheInstanceAllowlist(t *testing.T) {
	resolve := func(host string) []string {
		if host == "coolify-minio" {
			return []string{"172.25.0.5"}
		}

		return nil
	}
	schemes := []string{"http", "https"}
	cases := []struct {
		name    string
		options BundleOptions
		allowed bool
	}{
		{"no allowlist", BundleOptions{ResolveHost: resolve}, false},
		{"host name", BundleOptions{ResolveHost: resolve, TrustedHosts: []string{"coolify-minio"}}, true},
		{"cidr range", BundleOptions{ResolveHost: resolve, AllowedAddresses: []string{"172.25.0.0/16"}}, true},
		{"address", BundleOptions{ResolveHost: resolve, AllowedAddresses: []string{"172.25.0.5"}}, true},
		{"another range", BundleOptions{ResolveHost: resolve, AllowedAddresses: []string{"10.0.0.0/8"}}, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			errs := e20S3EndpointErrors(0, "http://coolify-minio:9000", schemes, testCase.options)
			if allowed := len(errs) == 0; allowed != testCase.allowed {
				t.Fatalf("allowed = %v, want %v (errors: %s)", allowed, testCase.allowed, strings.Join(errs, "; "))
			}
		})
	}
}
