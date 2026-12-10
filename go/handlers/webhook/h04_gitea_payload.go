package webhook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"go.laravel.com/web"

	"app/models"
)

const (
	h04EventHeader            = "X-Gitea-Event"
	h04ForgejoEventHeader     = "X-Forgejo-Event"
	h04SignatureHeader        = "X-Gitea-Signature"
	h04ForgejoSignatureHeader = "X-Forgejo-Signature"
	h04HubSignatureHeader     = "X-Hub-Signature-256"
)

// h04PullRequest holds the pull request fields that a Gitea delivery carries.
type h04PullRequest struct {
	Action     *string
	ID         int32
	HTMLURL    *string
	Commit     *string
	SkipDeploy bool
}

// h04DecodePayload reads the body of a source delivery, as Webhook\Gitea::normal
// reads it: a JSON body, or the JSON string in the payload field of a form.
func h04DecodePayload(r *web.Request) (map[string]any, []byte, error) {
	return h04ReadPayload(r, r.IsJSON())
}

// h04DecodeManualPayload reads the body of a manual delivery. PHP compares the
// Content-Type with "application/json" exactly, so a JSON media type with
// parameters is read as a form.
func h04DecodeManualPayload(r *web.Request) (map[string]any, []byte, error) {
	return h04ReadPayload(r, r.Header.Get("Content-Type") == "application/json")
}

// h04ReadPayload decodes the payload from the raw body, which the signature
// check also needs.
func h04ReadPayload(r *web.Request, jsonBody bool) (map[string]any, []byte, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("read the webhook body: %w", err)
	}
	if jsonBody {
		return h04JSONObject(raw), raw, nil
	}

	values, _ := url.ParseQuery(string(raw))

	return h04JSONObject([]byte(values.Get("payload"))), raw, nil
}

// h04JSONObject decodes a JSON object, as json_decode does: invalid JSON, a
// list, or a scalar gives an empty payload.
func h04JSONObject(raw []byte) map[string]any {
	payload := map[string]any{}
	if len(bytes.TrimSpace(raw)) == 0 {
		return payload
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return map[string]any{}
	}
	if payload == nil {
		return map[string]any{}
	}

	return payload
}

// h04EventName is the lowercased event of a delivery. Gitea sends
// X-Gitea-Event, Forgejo X-Forgejo-Event.
func h04EventName(r *web.Request) string {
	return strings.ToLower(h04FirstHeader(r, h04EventHeader, h04ForgejoEventHeader))
}

// h04Signature is the hexadecimal HMAC of a source delivery: X-Gitea-Signature,
// X-Forgejo-Signature, or the value after "sha256=" of X-Hub-Signature-256.
func h04Signature(r *web.Request) string {
	signature := r.Header.Get(h04SignatureHeader)
	if signature == "" {
		signature = r.Header.Get(h04ForgejoSignatureHeader)
	}
	if signature == "" {
		return h04HubSignature(r)
	}

	return signature
}

// h04HubSignature strips the "sha256=" prefix of X-Hub-Signature-256, as
// Str::after does.
func h04HubSignature(r *web.Request) string {
	value := r.Header.Get(h04HubSignatureHeader)
	if index := strings.Index(value, "sha256="); index >= 0 {
		return value[index+len("sha256="):]
	}

	return value
}

// h04FirstHeader returns the header that the request carries first, even when
// it is empty, as the PHP null-coalescing lookup of the event header does.
func h04FirstHeader(r *web.Request, names ...string) string {
	for _, name := range names {
		values, ok := r.Header[http.CanonicalHeaderKey(name)]
		if ok && len(values) > 0 {
			return values[0]
		}
	}

	return ""
}

// h04ReadPullRequest reads the pull request fields the handlers use.
func h04ReadPullRequest(payload map[string]any) (h04PullRequest, error) {
	action, err := h02PayloadString(payload, "action", false)
	if err != nil {
		return h04PullRequest{}, err
	}
	id, err := h02PayloadDatabaseID(payload, "number", true)
	if err != nil {
		return h04PullRequest{}, err
	}
	htmlURL, err := h02PayloadURL(payload, "pull_request.html_url", false)
	if err != nil {
		return h04PullRequest{}, err
	}
	commit, err := h02CommitSha(payload, "pull_request.head.sha")
	if err != nil {
		return h04PullRequest{}, err
	}
	if commit == nil {
		commit, err = h02CommitSha(payload, "after")
		if err != nil {
			return h04PullRequest{}, err
		}
	}
	title, err := h02PayloadString(payload, "pull_request.title", false)
	if err != nil {
		return h04PullRequest{}, err
	}

	return h04PullRequest{
		Action:     action,
		ID:         *id,
		HTMLURL:    htmlURL,
		Commit:     commit,
		SkipDeploy: h02ShouldSkipDeployAny([]*string{title}),
	}, nil
}

// h04PushBranch mirrors webhookPushBranch: the text after "refs/heads/", or the
// whole ref when it names another type. A tag push therefore matches no branch
// instead of failing with "No branch found".
func h04PushBranch(payload map[string]any) *string {
	ref, ok := h02Value(payload, "ref").(string)
	if !ok || ref == "" {
		return nil
	}
	if index := strings.Index(ref, "refs/heads/"); index >= 0 {
		ref = ref[index+len("refs/heads/"):]
	}
	if ref == "" {
		return nil
	}

	return &ref
}

// h04WatchPaths lists the configured watch paths for the details of a refusal.
func h04WatchPaths(application *models.Application) []string {
	if application.WatchPaths == nil || *application.WatchPaths == "" {
		return []string{}
	}

	return strings.Split(*application.WatchPaths, "\n")
}

// h04UniqueKeys drops repeated failure keys, so one delivery counts once per
// application.
func h04UniqueKeys(keys []string) []string {
	seen := map[string]bool{}
	unique := make([]string, 0, len(keys))
	for _, key := range keys {
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, key)
	}

	return unique
}
