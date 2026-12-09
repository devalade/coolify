package resourceops

import (
	"context"
	"testing"
)

// e26ContainersTransport answers the container listing of an application.
type e26ContainersTransport struct {
	output string
}

func (t *e26ContainersTransport) Run(context.Context, []string) (string, error) {
	return t.output, nil
}

func (*e26ContainersTransport) WriteFile(context.Context, string, string) error { return nil }

func TestE26ApplicationContainersFollowThePullRequestFilter(t *testing.T) {
	output := `{"ID":"base","Names":"app-base","Labels":"coolify.applicationUuid=app","State":"running"}
{"ID":"pr12","Names":"app-pr-12","Labels":"coolify.applicationUuid=app,coolify.pullRequestId=12","State":"running"}
{"ID":"pr7","Names":"app-pr-7","Labels":"coolify.applicationUuid=app,coolify.pullRequestId=7","State":"running"}
{"ID":"pr12","Names":"app-pr-12","Labels":"coolify.applicationUuid=app,coolify.pullRequestId=12","State":"running"}
`
	transport := &e26ContainersTransport{output: output}
	server := Server{IP: "10.0.0.1", User: "root", IsFunctional: true}

	cases := []struct {
		name                string
		pullRequestID       int
		includePullRequests bool
		want                []string
	}{
		{name: "base and previews", pullRequestID: 0, includePullRequests: true, want: []string{"app-base", "app-pr-12", "app-pr-7"}},
		{name: "one preview", pullRequestID: 12, includePullRequests: false, want: []string{"app-pr-12"}},
		{name: "base only", pullRequestID: 0, includePullRequests: false, want: []string{"app-base"}},
	}
	for _, testCase := range cases {
		names, err := e26ApplicationContainers(t.Context(), transport, server, "app", testCase.pullRequestID, testCase.includePullRequests)
		if err != nil {
			t.Fatalf("%s: %v", testCase.name, err)
		}
		if len(names) != len(testCase.want) {
			t.Fatalf("%s: got %v, want %v", testCase.name, names, testCase.want)
		}
		for index := range names {
			if names[index] != testCase.want[index] {
				t.Fatalf("%s: got %v, want %v", testCase.name, names, testCase.want)
			}
		}
	}
}

func TestE26ShouldNotifyStopped(t *testing.T) {
	cases := []struct {
		name     string
		status   string
		restart  bool
		expected bool
		deploy   bool
		want     bool
	}{
		{name: "exited", status: "exited", want: true},
		{name: "exited unhealthy", status: "exited:unhealthy", want: true},
		{name: "running", status: "running:healthy"},
		{name: "restart limit", status: "exited", restart: true},
		{name: "stopped by Coolify", status: "exited", expected: true},
		{name: "deploying", status: "exited", deploy: true},
	}
	for _, testCase := range cases {
		got := ShouldNotifyStopped(testCase.status, testCase.restart, testCase.expected, testCase.deploy)
		if got != testCase.want {
			t.Fatalf("%s: got %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

func TestE26ExpectedStopKeyMatchesThePhpKey(t *testing.T) {
	got := ExpectedStopKey(`App\Models\Application`, 12)
	want := `resource-stop-expected:App\Models\Application:12`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestE26ApplicationDeploymentWorkdir(t *testing.T) {
	if got := ApplicationDeploymentWorkdir("app", 12); got != "/data/coolify/applications/app-pr-12" {
		t.Fatalf("preview workdir = %q", got)
	}
	if got := ApplicationDeploymentWorkdir("app", 0); got != "/data/coolify/applications/app" {
		t.Fatalf("base workdir = %q", got)
	}
}
