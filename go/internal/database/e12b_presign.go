package database

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// e12bUnsignedPayload is the payload hash of a presigned URL that the caller
// fills in, as the AWS S3 signer sends it.
const e12bUnsignedPayload = "UNSIGNED-PAYLOAD"

// E12bPresignDownload is the presigned GET URL of an object, signed with the
// credentials of the storage and valid for ttl. It is the URL that
// prepareCurlDownload() puts in the curl config of the helper container, so the
// endpoint may carry a path (Supabase Storage) that the MinIO client rejects.
func E12bPresignDownload(storage E12bS3Storage, key string, now time.Time, ttl time.Duration) (string, error) {
	return e12bPresign(http.MethodGet, storage, key, now, ttl)
}

// e12bPresign is the presigned URL of one method. The lookup of the object uses
// a presigned HEAD, so it signs the method too.
func e12bPresign(method string, storage E12bS3Storage, key string, now time.Time, ttl time.Duration) (string, error) {
	target, err := storage.e12bTarget()
	if err != nil {
		return "", err
	}

	now = now.UTC()
	amzDate := now.Format("20060102T150405Z")
	scope := now.Format("20060102") + "/" + target.region + "/s3/aws4_request"
	// The canonical query is sorted; the URL keeps the order of the PHP client,
	// so the same storage signs the same URL on both stacks.
	values := [][2]string{
		{"X-Amz-Content-Sha256", e12bUnsignedPayload},
		{"X-Amz-Algorithm", "AWS4-HMAC-SHA256"},
		{"X-Amz-Credential", storage.Key + "/" + scope},
		{"X-Amz-Date", amzDate},
		{"X-Amz-SignedHeaders", "host"},
		{"X-Amz-Expires", strconv.Itoa(int(ttl.Seconds()))},
	}
	canonicalRequest := strings.Join([]string{
		method,
		target.path(key),
		e12bCanonicalQuery(values),
		"host:" + target.host + "\n",
		"host",
		e12bUnsignedPayload,
	}, "\n")
	signature := e12bSignature(storage.Secret, now, scope, canonicalRequest)
	values = append(values, [2]string{"X-Amz-Signature", signature})

	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, e12bAWSEscape(value[0])+"="+e12bAWSEscape(value[1]))
	}

	return target.scheme + "://" + target.host + target.path(key) + "?" + strings.Join(parts, "&"), nil
}

// e12bTarget is the address of the bucket of a storage.
type e12bTarget struct {
	scheme string
	host   string
	bucket string
	// basePath is the path of the endpoint (Supabase Storage keeps its API path
	// in it), empty for a plain endpoint.
	basePath  string
	pathStyle bool
	region    string
}

func (s E12bS3Storage) e12bTarget() (e12bTarget, error) {
	bucket := strings.TrimSpace(s.Bucket)
	if bucket == "" {
		return e12bTarget{}, NewImportError("S3 storage was not found or has an invalid bucket.", 422)
	}
	endpoint := strings.TrimSpace(s.Endpoint)
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" {
		return e12bTarget{}, NewImportError("S3 storage was not found or has an invalid bucket.", 422)
	}
	scheme := parsed.Scheme
	if scheme == "" {
		scheme = "https"
	}
	host := parsed.Host
	pathStyle := s.UsesPathStyle()
	if !pathStyle {
		host = bucket + "." + host
	}
	region := strings.TrimSpace(s.Region)
	if region == "" {
		region = "us-east-1"
	}

	return e12bTarget{
		scheme:    scheme,
		host:      host,
		bucket:    bucket,
		basePath:  strings.TrimRight(parsed.Path, "/"),
		pathStyle: pathStyle,
		region:    region,
	}, nil
}

// path is the escaped address of one object.
func (t e12bTarget) path(key string) string {
	object := "/" + strings.TrimLeft(key, "/")
	if t.pathStyle {
		object = "/" + t.bucket + object
	}

	return e12bEscapePath(t.basePath + object)
}

// e12bSignature is the SigV4 signature of a canonical request.
func e12bSignature(secret string, now time.Time, scope, canonicalRequest string) string {
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		now.Format("20060102T150405Z"),
		scope,
		e12bHashHex([]byte(canonicalRequest)),
	}, "\n")
	key := e12bHMAC([]byte("AWS4"+secret), now.Format("20060102"))
	for _, part := range strings.Split(scope, "/")[1:3] {
		key = e12bHMAC(key, part)
	}
	key = e12bHMAC(key, "aws4_request")

	return hex.EncodeToString(e12bHMAC(key, stringToSign))
}

// e12bCanonicalQuery renders a query the way SigV4 signs it: sorted by name and
// value.
func e12bCanonicalQuery(values [][2]string) string {
	sorted := make([][2]string, len(values))
	copy(sorted, values)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i][0] == sorted[j][0] {
			return sorted[i][1] < sorted[j][1]
		}

		return sorted[i][0] < sorted[j][0]
	})

	parts := make([]string, 0, len(sorted))
	for _, value := range sorted {
		parts = append(parts, e12bAWSEscape(value[0])+"="+e12bAWSEscape(value[1]))
	}

	return strings.Join(parts, "&")
}

// e12bAWSEscape is the RFC 3986 encoding of SigV4: only unreserved characters
// stay as they are.
func e12bAWSEscape(value string) string {
	escaped := url.QueryEscape(value)
	escaped = strings.ReplaceAll(escaped, "+", "%20")
	escaped = strings.ReplaceAll(escaped, "%7E", "~")

	return escaped
}

// e12bEscapePath escapes each segment of a path and keeps the separators.
func e12bEscapePath(path string) string {
	if path == "" {
		return "/"
	}
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		segments[i] = e12bAWSEscape(segment)
	}

	return strings.Join(segments, "/")
}

func e12bHashHex(value []byte) string {
	sum := sha256.Sum256(value)

	return hex.EncodeToString(sum[:])
}

func e12bHMAC(key []byte, value string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(value))

	return mac.Sum(nil)
}
