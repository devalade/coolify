package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/git"
	"app/models"
)

// h01Delivery is the GitHub delivery that the two webhook handlers read: the
// raw body (the HMAC covers it), the decoded payload, and the routing headers.
type h01Delivery struct {
	Raw       []byte
	Payload   map[string]any
	Event     string
	Signature string
	TargetID  string
}

// h01ReadDelivery reads a GitHub delivery once, so the signature and the
// payload come from the same bytes.
func h01ReadDelivery(r *web.Request) (h01Delivery, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return h01Delivery{}, err
	}

	delivery := h01Delivery{
		Raw:       raw,
		Payload:   h01DecodeJSON(raw),
		Event:     strings.ToLower(r.Header.Get("X-GitHub-Event")),
		Signature: h01SignatureValue(r.Header.Get("X-Hub-Signature-256")),
		TargetID:  r.Header.Get("X-GitHub-Hook-Installation-Target-Id"),
	}

	return delivery, nil
}

// h01SignatureValue is Str::after($header, 'sha256='): everything after the
// first occurrence of the prefix, or the whole value when it has none.
func h01SignatureValue(header string) string {
	if index := strings.Index(header, "sha256="); index >= 0 {
		return header[index+len("sha256="):]
	}

	return header
}

// h01DecodeJSON decodes the body with numbers kept as json.Number. A body that
// is not a JSON object gives an empty payload, which is what the PHP request
// collection holds after a failed decode.
func h01DecodeJSON(raw []byte) map[string]any {
	payload := map[string]any{}
	if len(bytes.TrimSpace(raw)) == 0 {
		return payload
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return map[string]any{}
	}

	return payload
}

// h01FormPayload decodes the `payload` field of a form-encoded delivery.
func h01FormPayload(raw []byte) map[string]any {
	values, err := url.ParseQuery(string(raw))
	if err != nil {
		return nil
	}
	text := values.Get("payload")
	if text == "" {
		return nil
	}

	payload := map[string]any{}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil
	}

	return payload
}

// h01SignatureValid reports whether the HMAC of the body with the secret
// matches the delivered signature.
func h01SignatureValid(raw []byte, signature, secret string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(raw)
	expected := hex.EncodeToString(mac.Sum(nil))

	return hmac.Equal([]byte(expected), []byte(signature))
}

// h01SignedPayloadAttempt is the attempt identity of an HMAC delivery: the same
// signature over another body is a new guess.
func h01SignedPayloadAttempt(raw []byte, signature string) string {
	digest := sha256.Sum256(raw)

	return "hmac:" + hex.EncodeToString(digest[:]) + ":" + signature
}

// h01PullRequest holds the pull_request payload fields that the handlers use.
type h01PullRequest struct {
	Action     *string
	ID         int32
	HTMLURL    *string
	Title      *string
	Branch     *string
	BaseBranch *string
	BeforeSHA  *string
	AfterSHA   *string
	CommitSHA  string
	IsFork     bool
}

// h01ReadPullRequest reads and validates the pull_request fields, as
// readPullRequestPayload() does.
func h01ReadPullRequest(payload map[string]any) (h01PullRequest, error) {
	headSHA, err := h02CommitSha(payload, "pull_request.head.sha")
	if err != nil {
		return h01PullRequest{}, err
	}
	action, err := h02PayloadString(payload, "action", true)
	if err != nil {
		return h01PullRequest{}, err
	}
	id, err := h02PayloadDatabaseID(payload, "number", true)
	if err != nil {
		return h01PullRequest{}, err
	}
	htmlURL, err := h02PayloadURL(payload, "pull_request.html_url", true)
	if err != nil {
		return h01PullRequest{}, err
	}
	title, err := h02PayloadString(payload, "pull_request.title", false)
	if err != nil {
		return h01PullRequest{}, err
	}
	beforeSHA, err := h02CommitSha(payload, "before")
	if err != nil {
		return h01PullRequest{}, err
	}
	afterSHA, err := h02CommitSha(payload, "after")
	if err != nil {
		return h01PullRequest{}, err
	}
	if afterSHA == nil {
		afterSHA = headSHA
	}
	commitSHA := "HEAD"
	if headSHA != nil {
		commitSHA = *headSHA
	}
	isFork, err := h01IsForkPullRequest(payload)
	if err != nil {
		return h01PullRequest{}, err
	}

	return h01PullRequest{
		Action:     action,
		ID:         *id,
		HTMLURL:    htmlURL,
		Title:      title,
		Branch:     h02StringValue(payload, "pull_request.head.ref"),
		BaseBranch: h02StringValue(payload, "pull_request.base.ref"),
		BeforeSHA:  beforeSHA,
		AfterSHA:   afterSHA,
		CommitSHA:  commitSHA,
		IsFork:     isFork,
	}, nil
}

// h01IsForkPullRequest decides whether the pull request comes from a fork. The
// repository id comparison is canonical; the fork flag and the full names are
// fallbacks, and an unknown head repository counts as a fork.
func h01IsForkPullRequest(payload map[string]any) (bool, error) {
	headRepoID, err := h02PayloadDatabaseID(payload, "pull_request.head.repo.id", false)
	if err != nil {
		return false, err
	}
	baseRepoID, err := h02PayloadDatabaseID(payload, "pull_request.base.repo.id", false)
	if err != nil {
		return false, err
	}
	if headRepoID != nil && baseRepoID != nil {
		return *headRepoID != *baseRepoID, nil
	}

	if isFork, ok := h02Value(payload, "pull_request.head.repo.fork").(bool); ok && isFork {
		return true, nil
	}

	headName := h02StringValue(payload, "pull_request.head.repo.full_name")
	baseName := h02StringValue(payload, "pull_request.base.repo.full_name")
	if headName != nil && baseName != nil {
		return strings.ToLower(*headName) != strings.ToLower(*baseName), nil
	}

	return true, nil
}

// h01GithubKey loads the private key of the App, so the git helpers can sign
// their calls. A missing key leaves nil, and the helper then reports the files
// as unknown.
func h01GithubKey(ctx context.Context, app *models.GithubApp) *models.PrivateKey {
	if app.PrivateKeyID == nil {
		return nil
	}
	key, err := model.Find[models.PrivateKey](ctx, *app.PrivateKeyID)
	if err != nil {
		return nil
	}

	return &key
}

// h01PushComparedFiles lists the files a push changes between its before and
// after commits. known is false for a new branch, a missing repository name,
// or an API failure, and the caller then uses the file lists of the commits.
func h01PushComparedFiles(ctx context.Context, app *models.GithubApp, payload map[string]any) ([]string, bool, error) {
	before, err := h02CommitSha(payload, "before")
	if err != nil {
		return nil, false, err
	}
	after, err := h02CommitSha(payload, "after")
	if err != nil {
		return nil, false, err
	}
	fullName := h02ManualRepositoryFullName(h02StringValue(payload, "repository.full_name"))
	if before == nil || after == nil || fullName == nil || h02ZeroPattern.MatchString(*before) {
		return nil, false, nil
	}

	owner, repository, found := strings.Cut(*fullName, "/")
	if !found {
		return nil, false, nil
	}

	files, known := git.GithubCommitRangeFiles(ctx, git.NewClient(), app, h01GithubKey(ctx, app), owner, repository, *before, *after, date.Now(ctx))
	if !known {
		return nil, false, nil
	}

	return files, true, nil
}

// h01WebhooksQueue is webhooks_queue(): webhooks have their own queue on cloud
// so a burst cannot use the workers of the other queues.
func h01WebhooksQueue(r *web.Request) string {
	if h01Cloud(r) {
		return "go-webhooks"
	}

	return "go-high"
}
