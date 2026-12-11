package commands_test

// J-10: every queue a Go job can be pushed to has a worker, and the compose
// file starts those workers.

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/queue"
	"go.yaml.in/yaml/v3"

	"app/commands"
	"app/jobs"
	"app/notifications"
)

func TestJ10EveryRegisteredJobHasAConsumer(t *testing.T) {
	if len(jobs.All) < 30 {
		t.Fatalf("jobs.All lists %d jobs, the registry is not loaded", len(jobs.All))
	}

	for _, job := range jobs.All {
		with, ok := job.(interface{ JobOptions() queue.Options })
		if !ok {
			// A job without options is pushed to the default queue.
			if !commands.J10HasConsumer("") {
				t.Errorf("%T has no JobOptions and the default queue has no consumer", job)
			}

			continue
		}
		options := with.JobOptions()
		if !commands.J10HasConsumer(options.Queue) {
			t.Errorf("%T uses the queue %q, which no worker pool in commands.J10Pools reads", job, options.Queue)
		}
	}
}

// TestJ10EveryQueueNameInTheSourceHasAConsumer catches a queue that a
// dispatch names with OnQueue or a Queue option but that is not a job type
// (a notification channel, a webhook dispatch).
func TestJ10EveryQueueNameInTheSourceHasAConsumer(t *testing.T) {
	// OnQueue("x"), Queue: "x", and a name a function returns or a constant
	// holds: func QueueName() string { return "go-x" }, GoQueue = "go-x".
	literal := regexp.MustCompile(`(?:OnQueue\(|\bQueue:\s*)"([^"]+)"|(?:\w*Queue\w*\(\)\s*string\s*\{\s*return|\w*Queue\w*\s*=)\s*"(go-[a-z]+)"`)
	skip := map[string]bool{"node_modules": true, "config": true, "tests": true, "testdata": true}

	var found int
	err := filepath.WalkDir("..", func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if skip[entry.Name()] && path != ".." {
				return filepath.SkipDir
			}

			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, match := range literal.FindAllStringSubmatch(string(source), -1) {
			found++
			name := match[1] + match[2]
			if !commands.J10HasConsumer(name) {
				t.Errorf("%s names the queue %q, which no worker pool in commands.J10Pools reads", path, name)
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 10 {
		t.Fatalf("found only %d queue names in the source, the scan is broken", found)
	}
}

// j10Compose is the part of the compose file the tests read.
type j10Compose struct {
	Services map[string]struct {
		Command     []string `yaml:"command"`
		Environment map[string]string
		Volumes     []string `yaml:"volumes"`
		Healthcheck *struct {
			Test []string `yaml:"test"`
		} `yaml:"healthcheck"`
		Deploy *struct {
			Replicas int `yaml:"replicas"`
		} `yaml:"deploy"`
		Scale           int    `yaml:"scale"`
		StopGracePeriod string `yaml:"stop_grace_period"`
	} `yaml:"services"`
}

func j10LoadCompose(t *testing.T) j10Compose {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "deploy", "docker-compose.go.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var compose j10Compose
	if err := yaml.Unmarshal(data, &compose); err != nil {
		t.Fatalf("parse the compose file: %v", err)
	}

	return compose
}

func TestJ10ComposeStartsEveryPool(t *testing.T) {
	compose := j10LoadCompose(t)

	pools := map[string]bool{}
	for _, pool := range commands.J10Pools {
		service, ok := compose.Services["go-"+pool.Name]
		if !ok {
			t.Errorf("the compose file has no service go-%s for the pool %s", pool.Name, pool.Name)

			continue
		}
		pools["go-"+pool.Name] = true

		line := strings.Join(service.Command, " ")
		if !strings.Contains(line, "queue:work redis") {
			t.Errorf("go-%s runs %q, want queue:work on the redis connection", pool.Name, line)
		}
		if want := "--queue=" + strings.Join(pool.Queues, ","); !strings.Contains(line, want) {
			t.Errorf("go-%s runs %q, want %s", pool.Name, line, want)
		}
		if want := "${" + pool.Env + ":-" + strconv.Itoa(pool.Concurrency) + "}"; !strings.Contains(line, "--concurrency="+want) {
			t.Errorf("go-%s runs %q, want --concurrency=%s", pool.Name, line, want)
		}
	}

	// No other service reads a queue, so the web replicas never run workers.
	for name, service := range compose.Services {
		if !pools[name] && strings.Contains(strings.Join(service.Command, " "), "queue:work") {
			t.Errorf("service %s runs a queue worker outside commands.J10Pools", name)
		}
	}
}

func TestJ10ComposeRunsOneSchedulerLeaderAndSharesStorage(t *testing.T) {
	compose := j10LoadCompose(t)

	var schedulers []string
	for name, service := range compose.Services {
		line := strings.Join(service.Command, " ")
		if strings.Contains(line, "schedule:") {
			schedulers = append(schedulers, name)
			if !strings.Contains(line, "schedule:leader") {
				t.Errorf("%s runs %q: a bare schedule:work has no leader lock", name, line)
			}
			if (service.Deploy != nil && service.Deploy.Replicas > 1) || service.Scale > 1 {
				t.Errorf("%s is scaled beyond one instance", name)
			}
		}

		storage := false
		for _, volume := range service.Volumes {
			storage = storage || strings.HasSuffix(volume, ":/app/storage")
		}
		if !storage {
			t.Errorf("%s does not mount a volume on /app/storage", name)
		}
		if env := service.Environment; env["CACHE_STORE"] != "redis" || env["QUEUE_CONNECTION"] != "redis" {
			t.Errorf("%s has CACHE_STORE=%q QUEUE_CONNECTION=%q, want redis for both", name, env["CACHE_STORE"], env["QUEUE_CONNECTION"])
		}
		for _, key := range []string{"DATABASE_URL", "REDIS_URL"} {
			if _, set := service.Environment[key]; set {
				t.Errorf("%s sets %s in the compose file: a password with / + = breaks a URL built by interpolation, bootstrap builds it", name, key)
			}
		}
		if got := service.Environment["REDIS_CACHE_DB"]; got != "2" {
			t.Errorf("%s has REDIS_CACHE_DB=%q, want 2 (PHP flushes database 1 at every start)", name, got)
		}
		if name != "go" && service.Healthcheck == nil {
			t.Errorf("%s has no health check", name)
		}
		if name != "go" && service.StopGracePeriod == "" {
			t.Errorf("%s has no stop_grace_period, Docker would kill a running job after 10 s", name)
		}
	}
	if got := compose.Services["go-scheduler"].Environment["GO_SCHEDULER_ENABLED"]; got != "${GO_SCHEDULER_ENABLED:-false}" {
		t.Errorf("go-scheduler GO_SCHEDULER_ENABLED = %q, want it off unless the operator sets it", got)
	}
	grace, err := time.ParseDuration(compose.Services["go-worker-webhooks"].StopGracePeriod)
	if err != nil || grace < 6*time.Minute {
		t.Errorf("go-worker-webhooks stop_grace_period = %q, the Stripe job runs up to 5 minutes", compose.Services["go-worker-webhooks"].StopGracePeriod)
	}
	if len(schedulers) != 1 {
		t.Fatalf("scheduler services = %v, want exactly one", schedulers)
	}
}

func TestJ10EveryNotificationQueueNameHasAConsumer(t *testing.T) {
	for name, queueName := range map[string]string{
		"GeneralNotification":     notifications.GeneralNotification{}.QueueName(),
		"CustomEmailNotification": notifications.CustomEmailNotification{}.QueueName(),
		"TestNotification":        notifications.TestNotification{}.QueueName(),
	} {
		if !commands.J10HasConsumer(queueName) {
			t.Errorf("%s names the queue %q, which no worker pool reads", name, queueName)
		}
	}
}
