package githubrunner

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"

	"app/internal/git"
	"app/internal/ssh"
	"app/models"
	"app/tests/golden"
)

// e22GoldenTransport records the GitHub requests the port sends and answers
// them from the fixture, which is the recorded PHP behavior.
type e22GoldenTransport struct {
	t       *testing.T
	replies []golden.HTTPReply
	index   int
	calls   []golden.HTTPCall
}

func (t *e22GoldenTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	t.t.Helper()

	body := ""
	if request.Body != nil {
		payload, err := io.ReadAll(request.Body)
		if err != nil {
			t.t.Fatalf("read the request body: %v", err)
		}
		body = string(payload)
	}
	t.calls = append(t.calls, golden.HTTPCall{Method: request.Method, URL: request.URL.String(), Body: body})

	key := request.Method + " " + request.URL.String()
	for _, reply := range t.replies {
		if strings.Contains(key, reply.Match) {
			return &http.Response{
				StatusCode: reply.Status,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(reply.Body)),
				Request:    request,
			}, nil
		}
	}
	t.t.Fatalf("the fixture has no answer for %s", key)

	return nil, nil
}

// e22GoldenRemote records the command batches of a server.
type e22GoldenRemote struct {
	processes []golden.RecordedProcess
}

// sshBatchCommand is an ssh call that runs one script from stdin, in the shape
// that GoldenDecoder reads as a batch.
const e22BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

func (r *e22GoldenRemote) Run(_ context.Context, server *models.Server, commands []string) (ssh.Result, error) {
	script := strings.Join(commands, "\n") + "\n"
	r.processes = append(r.processes, golden.RecordedProcess{
		Command: "ssh -o ClearAllForwardings=yes -- '" + server.User + "'@'" + server.IP + "' '" + e22BatchShell + "'",
		Input:   &script,
	})

	// The readiness check gets an answer, so the wait loop runs once.
	return ssh.Result{Stdout: "29.8.0", ExitCode: 0}, nil
}

// TestE22ProvisionMatchesThePhpTranscript is the gate for the runner engine: a
// recorded fixture of one provisioning run must produce the same commands on
// the server and the same calls to GitHub that the PHP code sends.
func TestE22ProvisionMatchesThePhpTranscript(t *testing.T) {
	directory, err := golden.FixtureDir("github-runners")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := golden.Cases("github-runners")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatalf("%s has no case", directory)
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load the fixture: %v", err)
			}
			if fixture.Operation != "github-runner.provision" {
				t.Fatalf("operation = %q", fixture.Operation)
			}

			document := e22RunFixture(t, fixture)
			golden.AssertMatchesExpected(t, document, "github-runners", testCase.Name, fixture.Compare)
		})
	}
}

func e22RunFixture(t *testing.T, fixture *golden.Fixture) golden.Document {
	t.Helper()

	runner := fixture.Raw.Map("github_runner")
	config := runner.Map("config")
	appFixture := fixture.Raw.Map("github_app")

	execution := &models.GithubRunnerExecution{UUID: runner.String("execution_uuid")}
	server := &models.Server{
		UUID: fixture.Server.String("uuid"),
		Name: fixture.Server.String("name"),
		IP:   fixture.Server.String("ip"),
		User: fixture.Server.String("user"),
		Port: int32(fixture.Server.Int("port")),
	}
	runnerConfig := &models.GithubRunnerConfig{
		DockerMode:        models.GithubRunnerDockerMode(config.String("docker_mode")),
		AllowPullRequests: config.Bool("allow_pull_requests"),
		CPULimit:          optionalString(config.String("cpu_limit")),
		MemoryLimit:       optionalString(config.String("memory_limit")),
	}
	if labels, ok := config.Get("labels"); ok {
		runnerConfig.Labels.V = stringList(labels)
	}

	app := &models.GithubApp{
		UUID:           "e22app0000000000000001",
		Name:           appFixture.String("name"),
		Organization:   optionalString(appFixture.String("organization")),
		APIURL:         appFixture.String("api_url"),
		HTMLURL:        appFixture.String("html_url"),
		AppID:          optionalInt32(appFixture.Int("app_id")),
		InstallationID: optionalInt32(appFixture.Int("installation_id")),
		PrivateKeyID:   optionalInt64(1),
		TeamID:         1,
	}
	if appFixture.Int("runner_group_id") != 0 {
		app.RunnerGroupID = optionalInt64(appFixture.Int("runner_group_id"))
	}

	key := &models.PrivateKey{ID: 1, TeamID: 1}
	pem, err := os.ReadFile(filepath.Join("testdata", "e22", "key.pem"))
	if err != nil {
		t.Fatalf("read the app key: %v", err)
	}
	key.PrivateKey = &crypt.Encrypted[string]{Value: string(pem)}

	transport := &e22GoldenTransport{t: t, replies: fixture.HTTPReplies}
	client := git.NewClient()
	client.HTTP = &http.Client{Transport: transport}
	client.Now = func() time.Time { return fixture.Now }

	remote := &e22GoldenRemote{}
	starter := &Starter{
		Remote: remote,
		API: &API{
			Client: client,
			HTTP:   client.HTTP,
			App:    app,
			Key:    key,
			Now:    fixture.Now,
		},
		Sleep: func(context.Context, time.Duration) error { return nil },
	}

	container := &Container{Execution: execution, Config: runnerConfig, Server: server}
	_, runErr := starter.Start(context.Background(), container, server, runnerConfig, app)

	transcript, err := golden.Decode(remote.processes, map[string]string{server.IP: server.Name})
	if err != nil {
		t.Fatalf("decode the commands: %v", err)
	}

	document := golden.Document{
		Operation: fixture.Operation,
		Calls:     transcript.Calls,
		Files:     transcript.Files,
		HTTP:      transport.calls,
	}
	if runErr != nil {
		message := runErr.Error()
		document.Error = &message
	}

	return document
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

func optionalInt32(value int) *int32 {
	converted := int32(value)

	return &converted
}

func optionalInt64(value int) *int64 {
	converted := int64(value)

	return &converted
}

func stringList(value any) []string {
	switch value := value.(type) {
	case []any:
		items := make([]string, 0, len(value))
		for _, item := range value {
			if text, ok := item.(string); ok {
				items = append(items, text)
			}
		}

		return items
	case []string:
		return value
	default:
		return nil
	}
}
