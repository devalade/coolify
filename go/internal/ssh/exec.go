package ssh

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// localResult is the raw result of one local command. TimedOut and Canceled
// distinguish the two ways a context stops a process: the first is the command
// timeout, the second is the caller giving up.
type localResult struct {
	Stdout    string
	Stderr    string
	ExitCode  int
	TimedOut  bool
	Canceled  bool
	StartErr  error
	WaitError error
}

// runLocal runs one command line through sh and captures its output. Output is
// also copied to the provided writers as it arrives. The whole process group is
// killed when the context or the timeout ends it, so a child ssh does not
// outlive its runner.
//
// The pipes are read and written here instead of letting os/exec copy them,
// because a mux client can leave a background master that inherited a pipe: on
// a timeout every end is closed, so a wait never blocks on that inheritance.
func runLocal(ctx context.Context, command, input string, timeout time.Duration, stdout, stderr io.Writer) localResult {
	result := localResult{}

	runCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	stdinRead, stdinWrite, err := os.Pipe()
	if err != nil {
		result.StartErr = err

		return result
	}
	stdoutRead, stdoutWrite, err := os.Pipe()
	if err != nil {
		closeAll(stdinRead, stdinWrite)
		result.StartErr = err

		return result
	}
	stderrRead, stderrWrite, err := os.Pipe()
	if err != nil {
		closeAll(stdinRead, stdinWrite, stdoutRead, stdoutWrite)
		result.StartErr = err

		return result
	}

	cmd := exec.Command("sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdin = stdinRead
	cmd.Stdout = stdoutWrite
	cmd.Stderr = stderrWrite

	if err := cmd.Start(); err != nil {
		closeAll(stdinRead, stdinWrite, stdoutRead, stdoutWrite, stderrRead, stderrWrite)
		result.StartErr = err

		return result
	}
	_ = stdinRead.Close()
	_ = stdoutWrite.Close()
	_ = stderrWrite.Close()

	var stdoutBuffer, stderrBuffer bytes.Buffer
	var readers sync.WaitGroup
	readers.Add(2)
	go copyOutput(&readers, stdoutRead, &stdoutBuffer, stdout)
	go copyOutput(&readers, stderrRead, &stderrBuffer, stderr)

	var writers sync.WaitGroup
	writers.Add(1)
	go func() {
		defer writers.Done()
		defer stdinWrite.Close()
		_, _ = io.Copy(stdinWrite, strings.NewReader(input))
	}()

	wait := make(chan error, 1)
	go func() {
		wait <- cmd.Wait()
	}()

	select {
	case err := <-wait:
		result.WaitError = err
	case <-runCtx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		// A background master can hold an end of the pipes; closing our ends
		// stops the copiers without waiting for it.
		_ = stdinWrite.Close()
		_ = stdoutRead.Close()
		_ = stderrRead.Close()
		result.WaitError = <-wait
		result.TimedOut = errors.Is(runCtx.Err(), context.DeadlineExceeded)
		result.Canceled = !result.TimedOut
	}

	writers.Wait()
	readers.Wait()
	result.Stdout = stdoutBuffer.String()
	result.Stderr = stderrBuffer.String()
	result.ExitCode = exitCode(result.WaitError)

	return result
}

func copyOutput(readers *sync.WaitGroup, read *os.File, buffer *bytes.Buffer, extra io.Writer) {
	defer readers.Done()
	defer read.Close()
	_, _ = io.Copy(mergeWriter(buffer, extra), read)
}

func mergeWriter(buffer io.Writer, extra io.Writer) io.Writer {
	if extra == nil {
		return buffer
	}

	return io.MultiWriter(buffer, extra)
}

func closeAll(files ...*os.File) {
	for _, file := range files {
		_ = file.Close()
	}
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		return exitError.ExitCode()
	}

	return -1
}
