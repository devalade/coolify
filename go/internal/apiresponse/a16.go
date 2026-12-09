// Package apiresponse builds the JSON bodies of the Coolify REST API the way
// the PHP controllers serialize them.
package apiresponse

import (
	"errors"
	"net/http"
	"reflect"
	"sort"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

// A16Validate decodes the request body, rejects the keys that allowed does not
// list, and validates the body into a new form. It returns the form, or the
// response to send when the body is not acceptable.
//
// The PHP controllers of the API reports a failed body as
// {"message":"Validation failed.","errors":{...}} and a body that is not JSON
// as {"message":"Invalid request.","error":"..."}; this keeps both.
func A16Validate[T any](r *web.Request, allowed []string) (*T, *web.Response) {
	body, invalid := A16DecodeBody(r)
	if invalid != nil {
		return nil, invalid
	}

	extra := a16ExtraKeys(body, allowed)

	var form T
	err := r.ValidateInto(&form)
	if err != nil {
		return nil, A16ValidationFailedWithExtraFields(err, extra)
	}
	if len(extra) > 0 {
		return nil, A16ValidationFailedWithExtraFields(nil, extra)
	}

	return &form, nil
}

// A16DecodeBody reads the JSON object of a request body, or the response of an
// invalid request. The body must be a non-empty JSON object, as
// validateIncomingRequest() requires in PHP.
func A16DecodeBody(r *web.Request) (map[string]any, *web.Response) {
	if !r.IsJSON() {
		return nil, a16InvalidRequest("Content-Type must be application/json.")
	}

	body, err := r.JSON[map[string]any]()
	if err != nil {
		return nil, a16InvalidRequest("Invalid JSON.")
	}
	if len(body) == 0 {
		return nil, a16InvalidRequest("Empty JSON.")
	}

	return body, nil
}

func a16InvalidRequest(reason string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid request.",
		"error":   reason,
	}).WithStatus(http.StatusBadRequest)
}

// A16ValidationFailed answers a validation error the way the API does, with a
// 422 status. An error that is not a validation error keeps its own response.
func A16ValidationFailed(err error) *web.Response {
	return A16ValidationFailedWithExtraFields(err, nil)
}

// A16ValidationFailedWithExtraFields answers a failed body with the validation
// errors plus one "This field is not allowed." error for each extra key.
func A16ValidationFailedWithExtraFields(err error, extra []string) *web.Response {
	var fields validation.Errors
	if err != nil {
		var input *web.InputError
		if !errors.As(err, &input) {
			return web.Fail(err)
		}
		fields = input.Fields
	}
	for _, key := range extra {
		fields.Add(key, "This field is not allowed.")
	}

	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  fields,
	}).WithStatus(http.StatusUnprocessableEntity)
}

// a16ExtraKeys returns the body keys that allowed does not list, sorted so the
// response does not depend on map order.
func a16ExtraKeys(body map[string]any, allowed []string) []string {
	if allowed == nil {
		return nil
	}

	permitted := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		permitted[key] = true
	}

	extra := make([]string, 0)
	for key := range body {
		if !permitted[key] {
			extra = append(extra, key)
		}
	}
	sort.Strings(extra)

	return extra
}

// a16EncryptedValue is the method of a crypt.Encrypted column that marks a
// field as a secret.
type a16EncryptedValue interface {
	Decrypt(encrypter *crypt.Encrypter, payload string) error
}

// A16Columns returns the JSON body of one model: every column that the PHP
// model serializes. A field tagged `json:"-"` is a secret PHP hides unless the
// token may read sensitive data, so it is included only when revealSecrets is
// true. A relationship is left out; a controller that shows one adds it.
func A16Columns(value any, revealSecrets bool) map[string]any {
	rv := reflect.ValueOf(value)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return map[string]any{}
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return map[string]any{}
	}

	rt := rv.Type()
	columns := make(map[string]any, rt.NumField())
	for index := 0; index < rt.NumField(); index++ {
		field := rt.Field(index)
		if field.PkgPath != "" || field.Tag.Get("model") != "" {
			continue
		}

		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		fieldValue := rv.Field(index)
		if name == "-" {
			if !revealSecrets || !a16IsEncrypted(field.Type) {
				continue
			}
			columns[a16ColumnName(field)] = a16PlainValue(fieldValue)
			continue
		}
		if name == "" {
			continue
		}
		columns[name] = fieldValue.Interface()
	}

	return columns
}

func a16ColumnName(field reflect.StructField) string {
	if column, _, _ := strings.Cut(field.Tag.Get("db"), ","); column != "" {
		return column
	}

	return str.Snake(field.Name)
}

func a16IsEncrypted(t reflect.Type) bool {
	encrypted := reflect.TypeFor[a16EncryptedValue]()

	return t.Implements(encrypted) || reflect.PointerTo(t).Implements(encrypted)
}

func a16PlainValue(value reflect.Value) any {
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil
		}
		value = value.Elem()
	}
	plain := value.FieldByName("Value")
	if !plain.IsValid() {
		return nil
	}

	return plain.Interface()
}
