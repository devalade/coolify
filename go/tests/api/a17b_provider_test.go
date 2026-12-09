package api_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"app/tests/api"
)

const (
	a17bProviderAddress = "127.0.0.1:18017"
	a17bProviderHealth  = "http://" + a17bProviderAddress + "/__health"
)

// a17bProcess is one fixture git provider of task A-17 that listens on the
// fixture port.
type a17bProcess struct {
	PID     int
	Command string
}

// TestMain owns the fixture git provider of task A-17 for the whole suite. The
// A-17 seed starts `php -S 127.0.0.1:18017` to record and to replay, and PHP
// cannot stop it afterwards, so the replay does: a provider whose script is not
// this checkout's is stopped before the seed runs, and the provider this run
// started is stopped when the last test ends.
func TestMain(m *testing.M) {
	os.Exit(a17bRun(m))
}

func a17bRun(m *testing.M) int {
	script, err := a17bProviderScript()
	if err != nil {
		fmt.Fprintf(os.Stderr, "a17b: %v\n", err)

		return 1
	}

	if err := a17bPrepareProvider(script); err != nil {
		fmt.Fprintf(os.Stderr, "a17b: %v\n", err)

		return 1
	}

	code := m.Run()

	if err := a17bStopProviderOf(script); err != nil {
		fmt.Fprintf(os.Stderr, "a17b: %v\n", err)
		if code == 0 {
			code = 1
		}
	}

	return code
}

// a17bProviderScript is the fixture file the A-17 seed serves.
func a17bProviderScript() (string, error) {
	root, err := api.A00RepoRoot()
	if err != nil {
		return "", err
	}

	return filepath.Join(root, "tests", "Fixtures", "api", "a17", "server.php"), nil
}

// a17bPrepareProvider leaves one healthy provider of this checkout on the port,
// or no provider at all, so the A-17 seed starts its own. A healthy provider of
// another checkout is replaced: its script file can be different.
func a17bPrepareProvider(script string) error {
	processes, err := a17bProviderProcesses()
	if err != nil {
		return err
	}
	if len(processes) == 0 {
		if a17bProviderHealthy() {
			return fmt.Errorf("a server answers on %s but no fixture provider process is visible", a17bProviderAddress)
		}

		return nil
	}

	healthy := a17bProviderHealthy()
	for _, process := range processes {
		if a17bOwnProvider(process, script) && healthy {
			continue
		}
		if err := a17bTerminate(process); err != nil {
			return err
		}
	}

	remaining, err := a17bProviderProcesses()
	if err != nil {
		return err
	}
	for _, process := range remaining {
		if !a17bOwnProvider(process, script) {
			return fmt.Errorf("the fixture provider %d serves another script and still holds %s", process.PID, a17bProviderAddress)
		}
	}

	return nil
}

// a17bStopProviderOf stops every provider that serves this checkout's script
// and proves none of them is left.
func a17bStopProviderOf(script string) error {
	processes, err := a17bProviderProcesses()
	if err != nil {
		return err
	}
	for _, process := range processes {
		if !a17bOwnProvider(process, script) {
			continue
		}
		if err := a17bTerminate(process); err != nil {
			return err
		}
	}

	remaining, err := a17bProviderProcesses()
	if err != nil {
		return err
	}
	for _, process := range remaining {
		if a17bOwnProvider(process, script) {
			return fmt.Errorf("the fixture provider %d still runs after the suite", process.PID)
		}
	}

	return nil
}

// a17bProviderProcesses lists the processes that serve the fixture port.
func a17bProviderProcesses() ([]a17bProcess, error) {
	output, err := exec.Command("ps", "-A", "-o", "pid=,command=").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("list the processes: %v: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}

		return nil, fmt.Errorf("list the processes: %w", err)
	}

	return a17bParseProcesses(string(output)), nil
}

func a17bParseProcesses(output string) []a17bProcess {
	processes := make([]a17bProcess, 0, 2)
	for _, line := range strings.Split(output, "\n") {
		pidText, command, found := strings.Cut(strings.TrimSpace(line), " ")
		if !found {
			continue
		}
		pid, err := strconv.Atoi(pidText)
		if err != nil {
			continue
		}
		command = strings.TrimSpace(command)
		if !a17bIsFixtureProvider(command) {
			continue
		}
		processes = append(processes, a17bProcess{PID: pid, Command: command})
	}

	return processes
}

// a17bIsFixtureProvider reports whether command is a PHP built-in server on the
// fixture port. The script it serves may belong to another checkout.
func a17bIsFixtureProvider(command string) bool {
	return strings.Contains(command, "-S "+a17bProviderAddress) && strings.Contains(command, ".php")
}

// a17bOwnProvider reports whether command serves this checkout's fixture script.
func a17bOwnProvider(process a17bProcess, script string) bool {
	if strings.Contains(process.Command, script) {
		return true
	}
	resolved, err := filepath.EvalSymlinks(script)
	if err != nil || resolved == script {
		return false
	}

	return strings.Contains(process.Command, resolved)
}

func a17bProviderHealthy() bool {
	client := &http.Client{Timeout: 500 * time.Millisecond}
	response, err := client.Get(a17bProviderHealth)
	if err != nil {
		return false
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 64))
	if err != nil {
		return false
	}

	return strings.TrimSpace(string(body)) == `{"ok":true}`
}

func a17bTerminate(process a17bProcess) error {
	target, err := os.FindProcess(process.PID)
	if err != nil {
		return fmt.Errorf("find the fixture provider %d: %w", process.PID, err)
	}
	if err := target.Signal(syscall.SIGTERM); err != nil {
		if a17bProcessGone(err) {
			return nil
		}

		return fmt.Errorf("stop the fixture provider %d: %w", process.PID, err)
	}
	if a17bWaitForExit(process.PID, 5*time.Second) {
		return nil
	}
	if err := target.Signal(syscall.SIGKILL); err != nil && !a17bProcessGone(err) {
		return fmt.Errorf("kill the fixture provider %d: %w", process.PID, err)
	}
	if !a17bWaitForExit(process.PID, 5*time.Second) {
		return fmt.Errorf("the fixture provider %d did not stop", process.PID)
	}

	return nil
}

func a17bWaitForExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if !a17bProcessExists(pid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func a17bProcessExists(pid int) bool {
	target, err := os.FindProcess(pid)
	if err != nil {
		return false
	}

	return target.Signal(syscall.Signal(0)) == nil
}

func a17bProcessGone(err error) bool {
	return errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH)
}

// TestA17bProviderProcesses pins the two decisions the lifecycle makes: which
// commands are fixture providers, and which of them serve this checkout.
func TestA17bProviderProcesses(t *testing.T) {
	script := filepath.Join("/repo", "tests", "Fixtures", "api", "a17", "server.php")
	output := strings.Join([]string{
		"    1 /sbin/launchd",
		"  424 /usr/bin/php -S 127.0.0.1:18017 " + script,
		"  425 /usr/bin/php -S 127.0.0.1:18017 /elsewhere/tests/Fixtures/api/a17/server.php",
		"  426 /usr/bin/php -S 127.0.0.1:18018 " + script,
		"  427 node server.php",
	}, "\n")

	processes := a17bParseProcesses(output)
	if len(processes) != 2 {
		t.Fatalf("parsed %d fixture providers, want 2: %+v", len(processes), processes)
	}
	if !a17bOwnProvider(processes[0], script) {
		t.Fatalf("process %d should serve this checkout's script", processes[0].PID)
	}
	if a17bOwnProvider(processes[1], script) {
		t.Fatalf("process %d serves another checkout and must not be reused", processes[1].PID)
	}
}
