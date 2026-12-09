package services

import (
	"encoding/base64"
	"strings"
	"unicode/utf8"

	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

var (
	// a12NamePattern is ValidationPatterns::NAME_PATTERN.
	a12NamePattern = rule.Regex(`^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`)
	// a12DescriptionPattern is ValidationPatterns::DESCRIPTION_PATTERN.
	a12DescriptionPattern = rule.Regex(`^[\p{L}\p{M}\p{N}\s\-_.,!?()'"+=*@/&]+$`)
)

// a12DecodeBase64Compose decodes a base64 compose file the way the PHP
// controller does, and reports whether the value is canonical base64 that
// decodes to UTF-8 text. A null value is valid and keeps the stored file.
func a12DecodeBase64Compose(value *string) (*string, bool) {
	if value == nil {
		return nil, true
	}
	decoded, err := base64.StdEncoding.DecodeString(*value)
	if err != nil || base64.StdEncoding.EncodeToString(decoded) != *value || !utf8.Valid(decoded) {
		return nil, false
	}
	compose := string(decoded)

	return &compose, true
}

// a12QueryBoolean reads a query flag the way Request::boolean() does: "1",
// "true", "on", and "yes" are true.
func a12QueryBoolean(r *web.Request, name string) bool {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get(name))) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

// a12QueryBooleanDefault reads a query flag that defaults to true when the
// request leaves it out.
func a12QueryBooleanDefault(r *web.Request, name string, fallback bool) bool {
	if _, present := r.URL.Query()[name]; !present {
		return fallback
	}

	return a12QueryBoolean(r, name)
}
