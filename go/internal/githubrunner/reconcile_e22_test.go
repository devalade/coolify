package githubrunner

import (
	"reflect"
	"testing"
)

// TestE22ParseContainers reads the list output of a server the way the PHP
// parser does: only "<execution uuid> <name> <state>" lines count, and one
// uuid keeps every container it has.
func TestE22ParseContainers(t *testing.T) {
	output := "abc123 coolify-runner-abc123 running\n" +
		"abc123 coolify-runner-abc123-dind running\n" +
		"def456 coolify-runner-def456-dind exited\n" +
		"not-a-uuid coolify-runner-x running\n" +
		"abc123 only-two\n" +
		"\n" +
		"ghi789 coolify-runner-ghi789   restarting\n"

	want := map[string]map[string]string{
		"abc123": {
			"coolify-runner-abc123":      "running",
			"coolify-runner-abc123-dind": "running",
		},
		"def456": {"coolify-runner-def456-dind": "exited"},
		"ghi789": {"coolify-runner-ghi789": "restarting"},
	}

	if got := parseContainers(output); !reflect.DeepEqual(got, want) {
		t.Fatalf("parseContainers =\n%v\nwant\n%v", got, want)
	}
}

// TestE22RetryLaterCarriesItsDelay proves that a runner GitHub refused to
// remove asks its job to run again later, and that any other error does not.
func TestE22RetryLaterCarriesItsDelay(t *testing.T) {
	delay, retry := RetryLaterDelay(&retryLaterError{delay: 120, cause: errNoRetry{}})
	if !retry || delay != 120 {
		t.Fatalf("RetryLaterDelay = %v, %v", delay, retry)
	}
	if _, retry := RetryLaterDelay(errNoRetry{}); retry {
		t.Fatal("a plain error asks for a retry")
	}
	if _, retry := RetryLaterDelay(nil); retry {
		t.Fatal("nil asks for a retry")
	}
}

type errNoRetry struct{}

func (errNoRetry) Error() string { return "no retry" }
