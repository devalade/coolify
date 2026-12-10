package applications

import (
	"encoding/json"
	"io"
	"net/url"
	"strconv"
	"strings"

	"go.laravel.com/web"

	"app/middleware"
)

// a09FieldErrors keeps the validation messages of one field, in the order the
// rules were checked.
type a09FieldErrors struct {
	Field    string
	Messages []string
}

// a09ValidationFailed answers the 422 body of ApplicationPreviewsController:
// the validator errors under the fixed "Validation failed." message.
func a09ValidationFailed(errors []a09FieldErrors) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  a09ValidationErrorMap(errors),
	}).WithStatus(422)
}

func a09ValidationErrorMap(errors []a09FieldErrors) map[string][]string {
	payload := make(map[string][]string, len(errors))
	for _, field := range errors {
		payload[field.Field] = field.Messages
	}

	return payload
}

// a09PreviewValidation runs the rules of ApplicationPreviewsController::store.
func a09PreviewValidation(body map[string]any, isDockerImage bool) []a09FieldErrors {
	errors := []a09FieldErrors{}
	add := func(field, message string) {
		errors = append(errors, a09FieldErrors{Field: field, Messages: []string{message}})
	}

	if !a09InputPresent(body, "pull_request_id") {
		add("pull_request_id", "The pull request id field is required.")
	} else if _, ok := a09NumericInput(body, "pull_request_id"); !ok {
		add("pull_request_id", "The pull request id field must be an integer.")
	} else {
		value := a09IntInput(body, "pull_request_id")
		if value < 1 {
			add("pull_request_id", "The pull request id field must be at least 1.")
		} else if value > a09PullRequestMax {
			add("pull_request_id", "The pull request id field must not be greater than 2147483647.")
		}
	}

	if a09InputPresent(body, "pull_request_html_url") {
		if _, ok := a09StringInput(body, "pull_request_html_url"); !ok {
			add("pull_request_html_url", "The pull request html url field must be a string.")
		} else {
			value := a09TrimmedInput(body, "pull_request_html_url")
			if !a09ValidURL(value) {
				add("pull_request_html_url", "The pull request html url field must be a valid URL.")
			} else if len(value) > 2048 {
				add("pull_request_html_url", "The pull request html url field may not be greater than 2048 characters.")
			}
		}
	}

	for _, field := range []string{"force", "instant_deploy"} {
		if a09InputPresent(body, field) && !a09BooleanInput(body, field) {
			add(field, "The "+a09Label(field)+" field must be true or false.")
		}
	}

	if isDockerImage {
		if a09InputPresent(body, "git_type") {
			add("git_type", "The git type field must be missing.")
		}
		if a09InputPresent(body, "commit") {
			add("commit", "The commit field must be missing.")
		}
		if a09InputPresent(body, "docker_tag") {
			if _, ok := a09StringInput(body, "docker_tag"); !ok {
				add("docker_tag", "The docker tag field must be a string.")
			} else if !a09DockerTagPattern.MatchString(a09TrimmedInput(body, "docker_tag")) {
				add("docker_tag", "The docker tag field format is invalid.")
			}
		}

		return errors
	}

	gitType := ""
	if a09InputPresent(body, "git_type") {
		if _, ok := a09StringInput(body, "git_type"); !ok {
			add("git_type", "The git type field must be a string.")
		} else {
			gitType = a09TrimmedInput(body, "git_type")
			if !a09GitTypes[gitType] {
				add("git_type", "The selected git type is invalid.")
			}
		}
	}

	if a09InputPresent(body, "commit") {
		if _, ok := a09StringInput(body, "commit"); !ok {
			add("commit", "The commit field must be a string.")
		} else {
			commit := a09TrimmedInput(body, "commit")
			if !a09CommitPattern.MatchString(commit) {
				add("commit", "The commit field format is invalid.")
			}
		}
	} else if gitType == "bitbucket" {
		add("commit", "The commit field is required when git type is bitbucket.")
	}

	if a09InputPresent(body, "docker_tag") {
		add("docker_tag", "The docker tag field must be missing.")
	}

	return errors
}

// a09ValidURL is the url rule: an absolute URL with an allowed scheme.
func a09ValidURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return false
	}

	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "ftp", "ftps":
		return true
	}

	return false
}

// a09PreviewBody reads the JSON object of a preview request, with the global
// trim and empty-to-null middleware. A body that cannot be read reads as no
// input, which is what $request->all() returns.
func a09PreviewBody(r *web.Request) map[string]any {
	if r.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil || len(raw) == 0 {
		return nil
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil
	}
	object, ok := decoded.(map[string]any)
	if !ok {
		return nil
	}
	normalized := make(map[string]any, len(object))
	for key, value := range object {
		normalized[key] = a09NormalizeInput(value)
	}

	return normalized
}

func a09NormalizeInput(value any) any {
	switch typed := value.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return nil
		}

		return trimmed
	case []any:
		for index := range typed {
			typed[index] = a09NormalizeInput(typed[index])
		}

		return typed
	case map[string]any:
		for key, child := range typed {
			typed[key] = a09NormalizeInput(child)
		}

		return typed
	}

	return value
}

// a09InputPresent reports whether the request carries a value for the field.
func a09InputPresent(body map[string]any, field string) bool {
	value, present := body[field]

	return present && value != nil
}

// a09StringInput reports whether the field holds a string.
func a09StringInput(body map[string]any, field string) (string, bool) {
	value, ok := body[field].(string)

	return value, ok
}

// a09TrimmedInput returns a string field, or the empty string.
func a09TrimmedInput(body map[string]any, field string) string {
	value, _ := a09StringInput(body, field)

	return strings.TrimSpace(value)
}

// a09IntInput reads an integer field, as (int) does.
func a09IntInput(body map[string]any, field string) int {
	value, present := body[field]
	if !present {
		return 0
	}
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case string:
		number, err := strconv.Atoi(strings.TrimSpace(typed))
		if err != nil {
			return 0
		}

		return number
	}

	return 0
}

// a09NumericInput reports whether the field holds an integer, with the integer
// rule of Laravel.
func a09NumericInput(body map[string]any, field string) (int, bool) {
	switch typed := body[field].(type) {
	case float64:
		if typed != float64(int64(typed)) {
			return 0, false
		}

		return int(typed), true
	case string:
		number, err := strconv.Atoi(strings.TrimSpace(typed))
		if err != nil {
			return 0, false
		}

		return number, true
	}

	return 0, false
}

// a09BooleanInput reports whether the field holds a boolean the boolean rule
// accepts.
func a09BooleanInput(body map[string]any, field string) bool {
	switch typed := body[field].(type) {
	case bool:
		return true
	case float64:
		return typed == 0 || typed == 1
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "0", "1", "true", "false":
			return true
		}
	}

	return false
}

// a09BoolInputDefault reads a boolean field, with the fallback of the second
// argument to Request::boolean().
func a09BoolInputDefault(body map[string]any, field string, fallback bool) bool {
	value, present := body[field]
	if !present || value == nil {
		return fallback
	}
	switch typed := value.(type) {
	case bool:
		return typed
	case float64:
		return typed != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "on", "yes":
			return true
		}
	}

	return false
}

// a09Label is the attribute name that Laravel shows in a validation message.
func a09Label(field string) string {
	return strings.ReplaceAll(field, "_", " ")
}

// a09TokenCan reports whether the API token carries an ability.
func a09TokenCan(r *web.Request, ability string) bool {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return false
	}

	return token.Can(ability)
}
