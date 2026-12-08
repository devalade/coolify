package filedownload

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	signingAlgorithm = "AWS4-HMAC-SHA256"
	unsignedPayload  = "UNSIGNED-PAYLOAD"
	emptyPayloadHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

// Credentials are the access key and secret of an S3 storage.
type Credentials struct {
	Key    string
	Secret string
}

// signer signs one S3 request for one host and region.
type signer struct {
	credentials Credentials
	region      string
	scheme      string
	host        string
	now         time.Time
}

func (s signer) scope() string {
	return s.now.UTC().Format("20060102") + "/" + s.region + "/s3/aws4_request"
}

func (s signer) amzDate() string {
	return s.now.UTC().Format("20060102T150405Z")
}

// presign returns the query string of a presigned request. Header names in
// signedHeaders are signed and the caller must send them.
func (s signer) presign(method, path string, query url.Values, signedHeaders map[string]string, expires time.Duration) string {
	amzDate := s.amzDate()
	scope := s.scope()

	values := url.Values{}
	for key, items := range query {
		values[key] = append(values[key], items...)
	}
	values.Set("X-Amz-Algorithm", signingAlgorithm)
	values.Set("X-Amz-Credential", s.credentials.Key+"/"+scope)
	values.Set("X-Amz-Date", amzDate)
	values.Set("X-Amz-Expires", strconv.Itoa(int(expires.Seconds())))
	headers := map[string]string{"host": s.host}
	for name, value := range signedHeaders {
		headers[strings.ToLower(name)] = strings.TrimSpace(value)
	}
	values.Set("X-Amz-SignedHeaders", strings.Join(sortedKeys(headers), ";"))

	canonicalRequest := strings.Join([]string{
		method,
		awsEscapePath(path),
		canonicalQuery(values),
		canonicalHeaders(headers),
		strings.Join(sortedKeys(headers), ";"),
		unsignedPayload,
	}, "\n")

	signature := s.signature(amzDate, scope, canonicalRequest)
	values.Set("X-Amz-Signature", signature)

	return canonicalQuery(values)
}

// signedRequest adds the Authorization header of a signed request and returns
// it with its body hash.
func (s signer) signedRequest(method, path string, query url.Values, payload []byte) *http.Request {
	amzDate := s.amzDate()
	scope := s.scope()
	payloadHash := hashHex(payload)

	headers := map[string]string{
		"host":                 s.host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	canonicalRequest := strings.Join([]string{
		method,
		awsEscapePath(path),
		canonicalQuery(query),
		canonicalHeaders(headers),
		strings.Join(sortedKeys(headers), ";"),
		payloadHash,
	}, "\n")
	signature := s.signature(amzDate, scope, canonicalRequest)

	request, err := http.NewRequest(method, s.scheme+"://"+s.host+awsEscapePath(path)+querySuffix(query), bytes.NewReader(payload))
	if err != nil {
		return nil
	}
	request.Header.Set("x-amz-content-sha256", payloadHash)
	request.Header.Set("x-amz-date", amzDate)
	request.Header.Set("Authorization", fmt.Sprintf("%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		signingAlgorithm,
		s.credentials.Key,
		scope,
		strings.Join(sortedKeys(headers), ";"),
		signature,
	))

	return request
}

func (s signer) signature(amzDate, scope, canonicalRequest string) string {
	stringToSign := strings.Join([]string{
		signingAlgorithm,
		amzDate,
		scope,
		hashHex([]byte(canonicalRequest)),
	}, "\n")

	key := hmacSHA256([]byte("AWS4"+s.credentials.Secret), s.now.UTC().Format("20060102"))
	key = hmacSHA256(key, s.region)
	key = hmacSHA256(key, "s3")
	key = hmacSHA256(key, "aws4_request")

	return hex.EncodeToString(hmacSHA256(key, stringToSign))
}

func hmacSHA256(key []byte, value string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(value))

	return mac.Sum(nil)
}

func hashHex(value []byte) string {
	sum := sha256.Sum256(value)

	return hex.EncodeToString(sum[:])
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

// canonicalHeaders renders the signed headers, one "name:value\n" per line.
func canonicalHeaders(values map[string]string) string {
	var builder strings.Builder
	for _, key := range sortedKeys(values) {
		builder.WriteString(key)
		builder.WriteString(":")
		builder.WriteString(values[key])
		builder.WriteString("\n")
	}

	return builder.String()
}

// canonicalQuery renders the query in the order and escaping that SigV4 uses.
func canonicalQuery(values url.Values) string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		items := append([]string(nil), values[key]...)
		sort.Strings(items)
		for _, item := range items {
			parts = append(parts, awsEscape(key)+"="+awsEscape(item))
		}
	}

	return strings.Join(parts, "&")
}

func querySuffix(values url.Values) string {
	if query := canonicalQuery(values); query != "" {
		return "?" + query
	}

	return ""
}

// awsEscape is RFC 3986 percent encoding: only unreserved characters stay.
func awsEscape(value string) string {
	escaped := url.QueryEscape(value)
	escaped = strings.ReplaceAll(escaped, "+", "%20")
	escaped = strings.ReplaceAll(escaped, "%7E", "~")

	return escaped
}

// awsEscapePath escapes each segment of a path and keeps the separators.
func awsEscapePath(path string) string {
	if path == "" {
		return "/"
	}
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		segments[i] = awsEscape(segment)
	}

	return strings.Join(segments, "/")
}
