package proxy

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// ErrInvalidACME is returned for a Traefik ACME file that is not a JSON object.
var ErrInvalidACME = errors.New("The Traefik ACME file contains invalid JSON.")

// ErrCertificateNotFound is returned when a certificate to delete is gone.
var ErrCertificateNotFound = errors.New("The selected certificate could not be found.")

// Certificate is one ACME certificate without its private material.
type Certificate struct {
	ID         string   `json:"id"`
	Resolver   string   `json:"resolver"`
	MainDomain string   `json:"main_domain"`
	SANs       []string `json:"sans"`
	Store      *string  `json:"store"`
	ExpiresAt  *string  `json:"expires_at"`
}

// ACMECertificates lists every certificate of every resolver in a Traefik
// ACME file, without exposing the certificate or key.
func ACMECertificates(contents string) ([]Certificate, error) {
	data, err := decodeOrderedJSON(contents)
	if err != nil {
		return nil, ErrInvalidACME
	}

	root, ok := data.(orderedMap)
	if !ok {
		return nil, ErrInvalidACME
	}

	certificates := []Certificate{}
	for _, resolver := range root.keys {
		resolverData, ok := root.values[resolver].(orderedMap)
		if !ok {
			continue
		}
		resolverCertificates, ok := resolverData.values["Certificates"].([]any)
		if !ok {
			continue
		}

		for _, item := range resolverCertificates {
			entry, ok := item.(orderedMap)
			if !ok {
				continue
			}
			mainDomain := nestedString(entry, "domain", "main")
			if !mainDomain.ok || mainDomain.value == "" {
				continue
			}

			sans := []string{}
			if list, ok := nestedValue(entry, "domain", "sans").([]any); ok {
				for _, domain := range list {
					if text, ok := domain.(string); ok && text != "" {
						sans = append(sans, text)
					}
				}
			}

			certificate := Certificate{
				ID:         certificateID(resolver, entry),
				Resolver:   resolver,
				MainDomain: mainDomain.value,
				SANs:       sans,
				ExpiresAt:  expirationDate(nestedValue(entry, "certificate")),
			}
			if store := nestedValue(entry, "Store"); store != nil {
				if text, ok := store.(string); ok {
					certificate.Store = &text
				}
			}
			certificates = append(certificates, certificate)
		}
	}

	return certificates, nil
}

// DeleteACMECertificates removes the certificates with the given identifiers
// from every resolver and keeps every other ACME value.
func DeleteACMECertificates(contents string, certificateIDs []string) (string, error) {
	data, err := decodeOrderedJSON(contents)
	if err != nil {
		return "", ErrInvalidACME
	}

	root, ok := data.(orderedMap)
	if !ok {
		return "", ErrInvalidACME
	}

	pending := map[string]bool{}
	for _, id := range certificateIDs {
		pending[id] = true
	}

	for _, resolver := range root.keys {
		resolverData, ok := root.values[resolver].(orderedMap)
		if !ok {
			continue
		}
		certificates, ok := resolverData.values["Certificates"].([]any)
		if !ok {
			continue
		}

		remaining := []any{}
		for _, item := range certificates {
			certificate, ok := item.(orderedMap)
			if ok {
				id := certificateID(resolver, certificate)
				if pending[id] {
					delete(pending, id)
					continue
				}
			}
			remaining = append(remaining, item)
		}
		resolverData.values["Certificates"] = remaining
		root.values[resolver] = resolverData
	}

	if len(certificateIDs) == 0 || len(pending) != 0 {
		return "", ErrCertificateNotFound
	}

	encoded, err := marshalOrdered(data)
	if err != nil {
		return "", err
	}

	var pretty bytes.Buffer
	if err := json.Indent(&pretty, encoded, "", "    "); err != nil {
		return "", err
	}

	return pretty.String() + "\n", nil
}

// Hostnames returns every host name in a text, such as a Traefik rule label,
// a configuration file or a resource URL.
func Hostnames(text string) map[string]bool {
	text = strings.ToLower(text)
	candidates := hostnameCandidate.FindAllStringIndex(text, -1)

	hostnames := map[string]bool{}
	for _, index := range candidates {
		start, end := index[0], index[1]
		if start > 0 && isHostnameCharacter(text[start-1]) {
			continue
		}
		if end < len(text) && isHostnameCharacter(text[end]) {
			continue
		}
		hostnames[text[start:end]] = true
	}

	return hostnames
}

var hostnameCandidate = regexp.MustCompile(`(?:\*\.)?(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}`)

func isHostnameCharacter(value byte) bool {
	return value >= 'a' && value <= 'z' || value >= '0' && value <= '9' || value == '-'
}

// IsCertificateInUse reports whether a host in use matches the main domain, an
// alternative name, or the one label a wildcard covers.
func IsCertificateInUse(certificate Certificate, hostnames map[string]bool) bool {
	for _, domain := range append([]string{certificate.MainDomain}, certificate.SANs...) {
		domain = strings.ToLower(domain)
		if hostnames[domain] {
			return true
		}

		if strings.HasPrefix(domain, "*.") {
			suffix := domain[1:]
			for hostname := range hostnames {
				if !strings.HasSuffix(hostname, suffix) {
					continue
				}
				label := strings.TrimSuffix(hostname, suffix)
				if label != "" && !strings.Contains(label, ".") {
					return true
				}
			}
		}
	}

	return false
}

type stringResult struct {
	value string
	ok    bool
}

func nestedValue(mapping orderedMap, path ...string) any {
	var current any = mapping
	for _, segment := range path {
		object, ok := current.(orderedMap)
		if !ok {
			return nil
		}
		current = object.values[segment]
	}

	return current
}

func nestedString(mapping orderedMap, path ...string) stringResult {
	value, ok := nestedValue(mapping, path...).(string)

	return stringResult{value: value, ok: ok}
}

func certificateID(resolver string, certificate orderedMap) string {
	encoded, err := marshalOrdered(certificate)
	if err != nil {
		return ""
	}

	hash := sha256.New()
	hash.Write([]byte(resolver))
	hash.Write([]byte{0})
	hash.Write(encoded)

	return hex.EncodeToString(hash.Sum(nil))
}

// expirationDate reads the expiry date from the base64-encoded PEM chain
// Traefik stores. The first certificate is the server certificate.
func expirationDate(encoded any) *string {
	text, ok := encoded.(string)
	if !ok || text == "" {
		return nil
	}

	decoded, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil
	}
	block, _ := pem.Decode(decoded)
	if block == nil {
		return nil
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	expires := certificate.NotAfter.UTC().Format("2006-01-02 15:04:05")

	return &expires
}

// orderedMap is a JSON object that keeps the key order of the file, like PHP's
// associative array, so a certificate identifier stays the same in both stacks.
type orderedMap struct {
	keys   []string
	values map[string]any
}

func (m orderedMap) MarshalJSON() ([]byte, error) {
	var buffer bytes.Buffer
	buffer.WriteByte('{')
	for index, key := range m.keys {
		if index > 0 {
			buffer.WriteByte(',')
		}
		buffer.WriteString(phpJSONString(key))
		buffer.WriteByte(':')
		value, err := marshalOrdered(m.values[key])
		if err != nil {
			return nil, err
		}
		buffer.Write(value)
	}
	buffer.WriteByte('}')

	return buffer.Bytes(), nil
}

func marshalOrdered(value any) ([]byte, error) {
	switch typed := value.(type) {
	case orderedMap:
		return typed.MarshalJSON()
	case []any:
		var buffer bytes.Buffer
		buffer.WriteByte('[')
		for index, item := range typed {
			if index > 0 {
				buffer.WriteByte(',')
			}
			encoded, err := marshalOrdered(item)
			if err != nil {
				return nil, err
			}
			buffer.Write(encoded)
		}
		buffer.WriteByte(']')

		return buffer.Bytes(), nil
	case string:
		return []byte(phpJSONString(typed)), nil
	case json.Number:
		return []byte(typed.String()), nil
	case bool:
		if typed {
			return []byte("true"), nil
		}
		return []byte("false"), nil
	case nil:
		return []byte("null"), nil
	default:
		return json.Marshal(typed)
	}
}

func decodeOrderedJSON(contents string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(contents))
	decoder.UseNumber()

	value, err := decodeOrderedValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrInvalidACME
	}

	return value, nil
}

func decodeOrderedValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}

	delimiter, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		return token, nil
	}

	switch delimiter {
	case '{':
		object := orderedMap{values: map[string]any{}}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, ErrInvalidACME
			}
			value, err := decodeOrderedValue(decoder)
			if err != nil {
				return nil, err
			}
			if _, seen := object.values[key]; !seen {
				object.keys = append(object.keys, key)
			}
			object.values[key] = value
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}

		return object, nil
	case '[':
		list := []any{}
		for decoder.More() {
			value, err := decodeOrderedValue(decoder)
			if err != nil {
				return nil, err
			}
			list = append(list, value)
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}

		return list, nil
	default:
		return nil, ErrInvalidACME
	}
}

// phpJSONString encodes a string the way json_encode does without
// JSON_UNESCAPED_UNICODE: ASCII stays readable, non-ASCII becomes \uXXXX.
func phpJSONString(value string) string {
	var buffer bytes.Buffer
	buffer.WriteByte('"')
	for _, character := range value {
		switch character {
		case '"':
			buffer.WriteString(`\"`)
		case '\\':
			buffer.WriteString(`\\`)
		case '\b':
			buffer.WriteString(`\b`)
		case '\f':
			buffer.WriteString(`\f`)
		case '\n':
			buffer.WriteString(`\n`)
		case '\r':
			buffer.WriteString(`\r`)
		case '\t':
			buffer.WriteString(`\t`)
		default:
			if character < 0x20 {
				buffer.WriteString(`\u00`)
				buffer.WriteString(hexPair(byte(character)))
				continue
			}
			if character < utf8.RuneSelf {
				buffer.WriteByte(byte(character))
				continue
			}
			if character > 0xFFFF {
				first, second := utf16.EncodeRune(character)
				buffer.WriteString(`\u`)
				buffer.WriteString(hexQuad(uint16(first)))
				buffer.WriteString(`\u`)
				buffer.WriteString(hexQuad(uint16(second)))
				continue
			}
			buffer.WriteString(`\u`)
			buffer.WriteString(hexQuad(uint16(character)))
		}
	}
	buffer.WriteByte('"')

	return buffer.String()
}

func hexPair(value byte) string {
	return string([]byte{hexDigit(value >> 4), hexDigit(value & 0x0F)})
}

func hexQuad(value uint16) string {
	return string([]byte{
		hexDigit(byte(value >> 12)),
		hexDigit(byte(value >> 8 & 0x0F)),
		hexDigit(byte(value >> 4 & 0x0F)),
		hexDigit(byte(value & 0x0F)),
	})
}

func hexDigit(value byte) byte {
	if value < 10 {
		return '0' + value
	}

	return 'a' + value - 10
}
