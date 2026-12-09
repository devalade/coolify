package filedownload

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"app/models"
)

// A16ListBucket lists at most one object with the storage credentials, which
// proves that the endpoint, the bucket, the key, and the secret work. The
// storage connection check of the API uses it.
func A16ListBucket(ctx context.Context, client *http.Client, storage *models.S3Storage) error {
	target, err := resolve(storage)
	if err != nil {
		return err
	}

	values := url.Values{"list-type": {"2"}, "max-keys": {"1"}}
	request := target.signer(time.Now()).signedRequest(http.MethodGet, target.bucketPath(), values, nil)
	if request == nil {
		return errors.New("build the S3 list request")
	}
	request = request.WithContext(ctx)

	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 300 {
		return fmt.Errorf("S3 answered %d: %w", response.StatusCode, s3Error(response))
	}

	return nil
}
