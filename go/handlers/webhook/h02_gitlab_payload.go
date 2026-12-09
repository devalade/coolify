package webhook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/web"

	"app/models"
)

// h02InvalidPayloadError is the Go form of InvalidWebhookPayloadException: a
// signed payload had a field with a wrong type or format.
type h02InvalidPayloadError struct {
	Field string
}

// Error matches the PHP message, so a malformed delivery answers the same text.
func (e *h02InvalidPayloadError) Error() string {
	return fmt.Sprintf("Nothing to do. Invalid '%s' in the request.", e.Field)
}

const h02MaxDatabaseInteger = 2147483647

const h02MaxPreviewURLLength = 255

var (
	h02CommitShaPattern  = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)
	h02PositiveIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	h02ZeroPattern       = regexp.MustCompile(`^0+$`)
	h02ControlPattern    = regexp.MustCompile(`[\s\x00-\x1F\x7F]`)
)

// h02DecodePayload reads the JSON body with numbers kept as json.Number, so a
// value like project.id stays an integer instead of becoming float64.
func h02DecodePayload(r *web.Request) (map[string]any, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("read the webhook body: %w", err)
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return map[string]any{}, nil
	}

	payload := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode the webhook payload: %w", err)
	}

	return payload, nil
}

// h02Value follows a dotted key path, as data_get does.
func h02Value(payload map[string]any, path string) any {
	var current any = payload
	for _, part := range strings.Split(path, ".") {
		container, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current, ok = container[part]
		if !ok {
			return nil
		}
	}

	return current
}

// h02StringValue is webhookString: a non-empty string from the payload, or nil
// for any other value.
func h02StringValue(payload map[string]any, path string) *string {
	value, ok := h02Value(payload, path).(string)
	if !ok || value == "" {
		return nil
	}

	return &value
}

// h02PayloadString reads a string field, rejecting a value of another type.
func h02PayloadString(payload map[string]any, path string, required bool) (*string, error) {
	raw := h02Value(payload, path)
	if raw == nil || raw == "" {
		if required {
			return nil, &h02InvalidPayloadError{Field: path}
		}

		return nil, nil
	}

	value, ok := raw.(string)
	if !ok {
		return nil, &h02InvalidPayloadError{Field: path}
	}

	return &value, nil
}

// h02PayloadDatabaseID reads a positive id of an integer database column.
func h02PayloadDatabaseID(payload map[string]any, path string, required bool) (*int32, error) {
	raw := h02Value(payload, path)
	if raw == nil {
		if required {
			return nil, &h02InvalidPayloadError{Field: path}
		}

		return nil, nil
	}

	value, ok := h02Integer(raw)
	if !ok || value < 1 || value > h02MaxDatabaseInteger {
		return nil, &h02InvalidPayloadError{Field: path}
	}

	number := int32(value)

	return &number, nil
}

// h02Integer turns a JSON integer, a float with an integral value, or a string
// of digits into an int64.
func h02Integer(raw any) (int64, bool) {
	switch value := raw.(type) {
	case json.Number:
		number, err := value.Int64()
		if err != nil {
			return 0, false
		}

		return number, true
	case float64:
		number := int64(value)
		if float64(number) != value {
			return 0, false
		}

		return number, true
	case int:
		return int64(value), true
	case int64:
		return value, true
	case string:
		if h02PositiveIDPattern.MatchString(value) {
			number, err := strconv.ParseInt(value, 10, 64)
			if err == nil {
				return number, true
			}
		}
	}

	return 0, false
}

// h02CommitSha reads a commit SHA, rejecting anything else.
func h02CommitSha(payload map[string]any, path string) (*string, error) {
	raw := h02Value(payload, path)
	if raw == nil || raw == "" {
		return nil, nil
	}

	value, ok := raw.(string)
	if !ok || !h02CommitShaPattern.MatchString(value) {
		return nil, &h02InvalidPayloadError{Field: path}
	}

	return &value, nil
}

// h02PayloadURL reads an absolute http or https URL that fits the preview
// column.
func h02PayloadURL(payload map[string]any, path string, required bool) (*string, error) {
	value, err := h02PayloadString(payload, path, required)
	if err != nil || value == nil {
		return nil, err
	}

	parsed, parseErr := url.Parse(*value)
	if len(*value) > h02MaxPreviewURLLength ||
		h02ControlPattern.MatchString(*value) ||
		parseErr != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Hostname() == "" {
		return nil, &h02InvalidPayloadError{Field: path}
	}

	return value, nil
}

// h02PushBranch is the branch of a refs/heads ref, or nil.
func h02PushBranch(payload map[string]any) *string {
	ref := h02StringValue(payload, "ref")
	if ref == nil {
		return nil
	}

	branch, found := strings.CutPrefix(*ref, "refs/heads/")
	if !found || branch == "" {
		return nil
	}

	return &branch
}

// h02IsBranchDeletionPush reports whether the push deletes its branch, so it
// carries no commit to deploy.
func h02IsBranchDeletionPush(payload map[string]any) bool {
	if deleted, ok := h02Value(payload, "deleted").(bool); ok && deleted {
		return true
	}

	after, ok := h02Value(payload, "after").(string)

	return ok && h02ZeroPattern.MatchString(after)
}

// h02PushChangedFiles lists the files the commits add, remove or modify, or
// nil when the payload carries no commit list.
func h02PushChangedFiles(payload map[string]any) []string {
	commits, ok := h02Value(payload, "commits").([]any)
	if !ok {
		return nil
	}

	seen := map[string]bool{}
	files := []string{}
	for _, entry := range commits {
		commit, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		for _, kind := range []string{"added", "removed", "modified"} {
			values, ok := commit[kind].([]any)
			if !ok {
				continue
			}
			for _, raw := range values {
				file, ok := raw.(string)
				if !ok || file == "" || seen[file] {
					continue
				}
				seen[file] = true
				files = append(files, file)
			}
		}
	}

	return files
}

// h02PushCommitMessages collects the messages of the push commits.
func h02PushCommitMessages(payload map[string]any, path string) []string {
	commits, ok := h02Value(payload, path).([]any)
	if !ok {
		return nil
	}

	messages := []string{}
	for _, entry := range commits {
		commit, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		message, ok := commit["message"].(string)
		if ok {
			messages = append(messages, message)
		}
	}

	return messages
}

// h02ShouldSkipDeploy reports whether every non-empty message names a skip
// marker.
func h02ShouldSkipDeploy(messages []string) bool {
	checked := 0
	for _, message := range messages {
		if strings.TrimSpace(message) == "" {
			continue
		}
		checked++
		lower := strings.ToLower(message)
		if !strings.Contains(lower, "[skip cd]") && !strings.Contains(lower, "[skip ci]") {
			return false
		}
	}

	return checked > 0
}

// h02ShouldSkipDeployAny reports whether any message names a skip marker.
func h02ShouldSkipDeployAny(messages []*string) bool {
	for _, message := range messages {
		if message == nil || strings.TrimSpace(*message) == "" {
			continue
		}
		lower := strings.ToLower(*message)
		if strings.Contains(lower, "[skip cd]") || strings.Contains(lower, "[skip ci]") {
			return true
		}
	}

	return false
}

// h02PushMatchesWatchPaths decides whether a push reaches the application. An
// unknown changed-file list never skips the deployment.
func h02PushMatchesWatchPaths(application *models.Application, changedFiles []string) bool {
	if application.WatchPaths == nil || strings.TrimSpace(*application.WatchPaths) == "" || changedFiles == nil {
		return true
	}

	return application.IsWatchPathsTriggered(changedFiles)
}

// h02NormalizeSystemHookPayload gives a system hook payload the project
// webhook shape that the handlers read.
func h02NormalizeSystemHookPayload(payload map[string]any) map[string]any {
	if _, present := payload["object_kind"]; !present {
		if eventName, ok := payload["event_name"]; ok {
			payload["object_kind"] = eventName
		}
	}

	project, isMap := payload["project"].(map[string]any)
	projectID := payload["project_id"]
	if isMap && projectID != nil {
		if _, hasID := project["id"]; !hasID {
			project["id"] = projectID
			payload["project"] = project
		}
	}

	return payload
}

// h02ReadMergeRequest reads the merge request fields the handlers use.
func h02ReadMergeRequest(payload map[string]any) (h02GitlabMergeRequest, error) {
	action, err := h02PayloadString(payload, "object_attributes.action", false)
	if err != nil {
		return h02GitlabMergeRequest{}, err
	}
	id, err := h02PayloadDatabaseID(payload, "object_attributes.iid", true)
	if err != nil {
		return h02GitlabMergeRequest{}, err
	}
	htmlURL, err := h02PayloadURL(payload, "object_attributes.url", false)
	if err != nil {
		return h02GitlabMergeRequest{}, err
	}
	commit, err := h02CommitSha(payload, "object_attributes.last_commit.id")
	if err != nil {
		return h02GitlabMergeRequest{}, err
	}

	title, _ := h02PayloadString(payload, "object_attributes.title", false)
	message, _ := h02PayloadString(payload, "object_attributes.last_commit.message", false)

	return h02GitlabMergeRequest{
		Action:     action,
		ID:         *id,
		HTMLURL:    htmlURL,
		Commit:     commit,
		SkipDeploy: h02ShouldSkipDeployAny([]*string{title, message}),
	}, nil
}

// h02PreviewRepositoryTrusted is isPreviewDeploymentRepositoryTrusted.
func h02PreviewRepositoryTrusted(source, target, webhookRepository any, publicPreviews bool) bool {
	sourceValue, sourceOK := h02ScalarString(source)
	targetValue, targetOK := h02ScalarString(target)
	webhookValue, webhookOK := h02ScalarString(webhookRepository)
	if !sourceOK || !targetOK || !webhookOK {
		return false
	}

	if targetValue != webhookValue {
		return false
	}

	return sourceValue == targetValue || publicPreviews
}

// h02PreviewFromSameRepository is isPreviewFromSameRepository.
func h02PreviewFromSameRepository(source, target any) bool {
	sourceValue, sourceOK := h02ScalarString(source)
	targetValue, targetOK := h02ScalarString(target)

	return sourceOK && targetOK && targetValue != "" && sourceValue == targetValue
}

func h02ScalarString(raw any) (string, bool) {
	switch value := raw.(type) {
	case string:
		return strings.TrimSpace(value), true
	case json.Number:
		return value.String(), true
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(value), true
	}

	return "", false
}

// h02IsOpenMergeRequest reports the merge request actions that deploy a
// preview.
func h02IsOpenMergeRequest(action *string) bool {
	if action == nil {
		return false
	}
	switch *action {
	case "open", "opened", "synchronize", "reopened", "reopen", "update":
		return true
	}

	return false
}

// h02IsClosedMergeRequest reports the merge request actions that close a
// preview.
func h02IsClosedMergeRequest(action *string) bool {
	if action == nil {
		return false
	}
	switch *action {
	case "closed", "close", "merge":
		return true
	}

	return false
}
