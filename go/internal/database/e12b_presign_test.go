package database_test

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"app/internal/database"
)

// e12bPresignFixture is presign.json, written by testdata/e12b/generate_presign.php
// from the AWS SDK signer that the PHP import uses.
type e12bPresignFixture struct {
	Now        int64 `json:"now"`
	TTLSeconds int   `json:"ttl_seconds"`
	Cases      []struct {
		Name      string `json:"name"`
		Bucket    string `json:"bucket"`
		Endpoint  string `json:"endpoint"`
		PathStyle bool   `json:"path_style"`
		Key       string `json:"key"`
		URL       string `json:"url"`
	} `json:"cases"`
}

// TestE12bPresignDownloadMatchesThePHPSigner proves that the presigned download
// URL of the curl helper is the URL that the PHP AWS signer builds, for a
// path-style endpoint, an endpoint with a path prefix (Supabase Storage), and a
// virtual-hosted-style endpoint.
func TestE12bPresignDownloadMatchesThePHPSigner(t *testing.T) {
	content, err := os.ReadFile("testdata/e12b/presign.json")
	if err != nil {
		t.Fatal(err)
	}
	fixture := e12bPresignFixture{}
	if err := json.Unmarshal(content, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("presign fixture has no cases")
	}

	now := time.Unix(fixture.Now, 0).UTC()
	for _, testCase := range fixture.Cases {
		pathStyle := testCase.PathStyle
		storage := database.E12bS3Storage{
			Name:         "golden-bucket-storage",
			Type:         "s3",
			Bucket:       testCase.Bucket,
			Endpoint:     testCase.Endpoint,
			Region:       "eu-west-1",
			Key:          "fixture-s3-key",
			Secret:       "fixture-s3-secret",
			UsePathStyle: &pathStyle,
		}
		presigned, err := database.E12bPresignDownload(storage, testCase.Key, now, time.Duration(fixture.TTLSeconds)*time.Second)
		if err != nil {
			t.Fatalf("%s: %v", testCase.Name, err)
		}
		if presigned != testCase.URL {
			t.Fatalf("%s:\n got %s\nwant %s", testCase.Name, presigned, testCase.URL)
		}
	}
}
