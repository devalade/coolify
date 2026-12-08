package api_test

import (
	"testing"

	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/tests/api"
)

// TestRecordedAPICasesReplayOnGo is the A-00 gate. Every area under
// tests/Fixtures/api seeds its database with the PHP seed script, and every
// request PHP recorded is replayed against the Go router; the normalized
// responses must be identical.
func TestRecordedAPICasesReplayOnGo(t *testing.T) {
	areas, err := api.A00Areas()
	if err != nil {
		t.Fatal(err)
	}
	if len(areas) == 0 {
		t.Fatal("tests/Fixtures/api has no area with a seed.php")
	}

	// The Go version endpoint reads the running version from the environment,
	// as the production image sets it.
	t.Setenv("COOLIFY_VERSION", api.A00Version)

	for _, area := range areas {
		area := area
		t.Run(area, func(t *testing.T) {
			cases := api.A00Cases(t, area)
			databaseURL := api.A00Seed(t, area)
			normalizer := api.A00NormalizerFor(t, area)

			client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(api.A00Env(databaseURL)))
			httpClient := client.WithoutRedirects()

			for _, testCase := range cases {
				testCase := testCase
				t.Run(testCase.Name, func(t *testing.T) {
					if diff := api.A00Replay(t, httpClient, testCase, normalizer); diff != "" {
						t.Fatalf("%s\n%s", api.A00CaseFile(area, testCase.Sequence, testCase.Name), diff)
					}
				})
			}
		})
	}
}
