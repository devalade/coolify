package deploy

import (
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/web"
)

// a09FieldErrors keeps the validation messages of one field, in the order the
// rules were checked.
type a09FieldErrors struct {
	Field    string
	Messages []string
}

// a09ValidationFailed answers the 422 body of Validator::make()->fails(), with
// the summary message that Laravel puts on top.
func a09ValidationFailed(errors []a09FieldErrors) *web.Response {
	return web.JSON(map[string]any{
		"message": a09ValidationSummary(errors),
		"errors":  a09ValidationErrors(errors),
	}).WithStatus(422)
}

// a09ValidationErrors is the errors object: each field with its messages.
func a09ValidationErrors(errors []a09FieldErrors) map[string][]string {
	payload := make(map[string][]string, len(errors))
	for _, field := range errors {
		payload[field.Field] = field.Messages
	}

	return payload
}

// a09ValidationSummary is the summary message of a failed validation: the
// first message, plus how many more errors the body holds.
func a09ValidationSummary(errors []a09FieldErrors) string {
	first := ""
	more := 0
	seen := false
	for _, field := range errors {
		for _, message := range field.Messages {
			if !seen {
				first = message
				seen = true

				continue
			}
			more++
		}
	}
	if more == 0 {
		return first
	}
	if more == 1 {
		return first + " (and 1 more error)"
	}

	return fmt.Sprintf("%s (and %d more errors)", first, more)
}

// a09Pagination reads the skip and take query parameters of the deployment
// list with the rules $request->validate() applies.
func a09Pagination(r *web.Request) (int, int, []a09FieldErrors) {
	errors := []a09FieldErrors{}
	skip := 0
	take := 10

	if value, present := a09QueryValue(r, "skip"); present {
		number, ok := a09Integer(value)
		if !ok {
			errors = append(errors, a09FieldErrors{Field: "skip", Messages: []string{"The skip field must be an integer."}})
		} else if number < 0 {
			errors = append(errors, a09FieldErrors{Field: "skip", Messages: []string{"The skip field must be at least 0."}})
		} else {
			skip = number
		}
	}
	if value, present := a09QueryValue(r, "take"); present {
		number, ok := a09Integer(value)
		if !ok {
			errors = append(errors, a09FieldErrors{Field: "take", Messages: []string{"The take field must be an integer."}})
		} else if number < 1 {
			errors = append(errors, a09FieldErrors{Field: "take", Messages: []string{"The take field must be at least 1."}})
		} else {
			take = number
		}
	}

	return skip, take, errors
}

// a09QueryValue returns a query parameter, treating an empty value as absent
// the way ConvertEmptyStringsToNull does.
func a09QueryValue(r *web.Request, name string) (string, bool) {
	values, present := r.URL.Query()[name]
	if !present || len(values) == 0 {
		return "", false
	}
	value := strings.TrimSpace(values[0])
	if value == "" {
		return "", false
	}

	return value, true
}

// a09Integer applies Laravel's integer rule: an optional sign and digits only.
func a09Integer(value string) (int, bool) {
	number, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, false
	}

	return number, true
}
