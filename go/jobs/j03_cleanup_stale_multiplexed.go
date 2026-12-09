package jobs

// J-03: CleanupStaleMultiplexedConnections is the Go port of the PHP job of
// the same name. It removes the mux sockets of deleted servers, kills the ssh
// masters that lost the socket race, and kills the cloudflared proxies whose
// ssh is gone. Reaping is a dry run until SSH_MUX_ORPHAN_REAP_ENABLED is on.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/ssh"
	"app/models"
)

const (
	// j03MuxRetirementTTL stands for Cache::forever on a retirement mark.
	j03MuxRetirementTTL = 100 * 365 * 24 * time.Hour
	// j03ReapKillTimeout bounds one kill or ssh -O call.
	j03ReapKillTimeout = 5 * time.Second
)

var (
	j03ProcessLine   = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s+(\d+)\s+(.*)$`)
	j03SshBinary     = regexp.MustCompile(`(^|/)ssh[\s:]`)
	j03SshMasterFork = regexp.MustCompile(`(^|/)ssh -fN`)
	j03MuxPid        = regexp.MustCompile(`pid=(\d+)`)
)

// j03ProcessInfo is one row of `ps -ww -eo pid=,ppid=,etimes=,args=`.
type j03ProcessInfo struct {
	PID    string
	PPID   string
	ETimes int
	Args   string
}

// j03SocketOwner is the master that owns a socket, or that its owner is
// unknown.
type j03SocketOwner struct {
	PID   string
	Known bool
}

// CleanupStaleMultiplexedConnections cleans the shared SSH state of the
// instance.
type CleanupStaleMultiplexedConnections struct {
	MuxDir string
	// MinAge is mux_orphan_min_age: a younger process may still be connecting.
	MinAge time.Duration
	// ReapEnabled is mux_orphan_reap_enabled. Nil reads the setting.
	ReapEnabled *bool
	// ListProcesses returns the running processes. Nil runs ps.
	ListProcesses func(ctx context.Context) []j03ProcessInfo `json:"-"`
	// RunSSH runs `ssh -O <operation>` against a socket and returns its output.
	RunSSH func(ctx context.Context, operation, socket string) (string, error) `json:"-"`
	// RunKill sends a signal to a process.
	RunKill func(ctx context.Context, signal, pid string) error `json:"-"`
}

// JobOptions matches the PHP schedule entry: one try, every hour.
func (CleanupStaleMultiplexedConnections) JobOptions() queue.Options {
	return queue.Options{Queue: "go-maintenance", Tries: 1, Timeout: 5 * time.Minute}
}

// Handle runs the four sweeps of the PHP job.
func (j CleanupStaleMultiplexedConnections) Handle(ctx context.Context) error {
	if err := j.cleanupStaleConnections(ctx); err != nil {
		return err
	}
	if err := j.cleanupNonExistentServerConnections(ctx); err != nil {
		return err
	}
	j.cleanupOrphanedSshProcesses(ctx)
	j.cleanupOrphanedCloudflaredProcesses(ctx)

	return nil
}

func (j CleanupStaleMultiplexedConnections) muxDir() string {
	if j.MuxDir != "" {
		return j.MuxDir
	}

	return ssh.DefaultMuxDir
}

func (j CleanupStaleMultiplexedConnections) minAge(ctx context.Context) time.Duration {
	if j.MinAge > 0 {
		return j.MinAge
	}

	return time.Duration(j03EnvInt("SSH_MUX_ORPHAN_MIN_AGE", 600)) * time.Second
}

func (j CleanupStaleMultiplexedConnections) reapEnabled(ctx context.Context) bool {
	if j.ReapEnabled != nil {
		return *j.ReapEnabled
	}

	return j03EnvBool("SSH_MUX_ORPHAN_REAP_ENABLED", false)
}

func (j CleanupStaleMultiplexedConnections) listProcesses(ctx context.Context) []j03ProcessInfo {
	if j.ListProcesses != nil {
		return j.ListProcesses(ctx)
	}

	output, err := exec.CommandContext(ctx, "ps", "-ww", "-eo", "pid=,ppid=,etimes=,args=").Output()
	if err != nil {
		return nil
	}

	return j03ParseProcesses(string(output))
}

func (j CleanupStaleMultiplexedConnections) runSSH(ctx context.Context, operation, socket string) (string, error) {
	if j.RunSSH != nil {
		return j.RunSSH(ctx, operation, socket)
	}

	callCtx, cancel := context.WithTimeout(ctx, j03ReapKillTimeout)
	defer cancel()
	output, err := exec.CommandContext(callCtx, "ssh", "-F", "/dev/null", "-O", operation, "-o", "ControlPath="+socket, "localhost").CombinedOutput()

	return string(output), err
}

func (j CleanupStaleMultiplexedConnections) runKill(ctx context.Context, signal, pid string) error {
	if j.RunKill != nil {
		return j.RunKill(ctx, signal, pid)
	}

	callCtx, cancel := context.WithTimeout(ctx, j03ReapKillTimeout)
	defer cancel()
	args := []string{}
	if signal != "" {
		args = append(args, "-"+signal)
	}
	args = append(args, pid)

	return exec.CommandContext(callCtx, "kill", args...).Run()
}

// j03ParseProcesses reads the ps output and skips the lines it cannot read.
func j03ParseProcesses(output string) []j03ProcessInfo {
	processes := []j03ProcessInfo{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		match := j03ProcessLine.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		etimes, err := strconv.Atoi(match[3])
		if err != nil {
			continue
		}
		processes = append(processes, j03ProcessInfo{PID: match[1], PPID: match[2], ETimes: etimes, Args: match[4]})
	}

	return processes
}

func (j CleanupStaleMultiplexedConnections) muxFiles() []string {
	entries, err := os.ReadDir(j.muxDir())
	if err != nil {
		return nil
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		files = append(files, entry.Name())
	}

	return files
}

// j03MuxServerUUID is substr($muxFile, 4): the file is named mux_<uuid>.
func j03MuxServerUUID(muxFile string) string {
	if len(muxFile) <= 4 {
		return ""
	}

	return muxFile[4:]
}

func (j CleanupStaleMultiplexedConnections) cleanupStaleConnections(ctx context.Context) error {
	for _, muxFile := range j.muxFiles() {
		serverUUID := j03MuxServerUUID(muxFile)
		_, err := model.Query[models.Server]().WhereEq("uuid", serverUUID).First(ctx)
		if err != nil {
			if db.IsNotFound(err) {
				j.removeMultiplexFile(ctx, muxFile, "server_not_found")

				continue
			}

			return fmt.Errorf("load the server of the mux file %s: %w", muxFile, err)
		}

		socket := filepath.Join(j.muxDir(), muxFile)
		if _, err := j.runSSH(ctx, "check", socket); err != nil {
			j.removeMultiplexFile(ctx, muxFile, "connection_check_failed")
		}
	}

	return nil
}

func (j CleanupStaleMultiplexedConnections) cleanupNonExistentServerConnections(ctx context.Context) error {
	servers, err := model.Query[models.Server]().Get(ctx)
	if err != nil {
		return fmt.Errorf("list the servers: %w", err)
	}
	existing := make(map[string]bool, len(servers))
	for _, server := range servers {
		existing[server.UUID] = true
	}

	for _, muxFile := range j.muxFiles() {
		if !existing[j03MuxServerUUID(muxFile)] {
			j.removeMultiplexFile(ctx, muxFile, "server_does_not_exist")
		}
	}

	return nil
}

// removeMultiplexFile closes the master of a stale socket and deletes it, or
// only logs it while reaping is off.
func (j CleanupStaleMultiplexedConnections) removeMultiplexFile(ctx context.Context, muxFile, reason string) {
	if !j.reapEnabled(ctx) {
		slog.InfoContext(ctx, "Stale mux file detected (dry-run, not removed)", "file", muxFile, "reason", reason)

		return
	}

	socket := filepath.Join(j.muxDir(), muxFile)
	check, _ := j.runSSH(ctx, "check", socket)
	pid := ""
	if match := j03MuxPid.FindStringSubmatch(check); match != nil {
		pid = match[1]
	}
	if pid != "" {
		j03MarkMuxProcessRetiring(ctx, pid, socket)
	}
	if _, err := j.runSSH(ctx, "stop", socket); err != nil && pid != "" {
		j03UnmarkMuxProcessRetiring(ctx, pid, socket)
	}
	if err := os.Remove(socket); err != nil && !os.IsNotExist(err) {
		slog.WarnContext(ctx, "could not remove a stale mux file", "file", muxFile, "error", err)
	}
	slog.InfoContext(ctx, "Removed stale mux file", "file", muxFile, "reason", reason)
}

// j03MasterMuxSocket is masterMuxSocket(): the ControlPath of a backgrounded
// ssh master in Coolify's mux directory, or "" for any other process.
func j03MasterMuxSocket(args, muxDir string) string {
	quoted := regexp.QuoteMeta(muxDir) + `/\S+`
	if match := regexp.MustCompile(`^ssh: (` + quoted + `) \[mux\]`).FindStringSubmatch(args); match != nil {
		return match[1]
	}
	if j03SshMasterFork.MatchString(args) {
		if match := regexp.MustCompile(`ControlPath=(` + quoted + `)`).FindStringSubmatch(args); match != nil {
			return match[1]
		}
	}

	return ""
}

// j03MuxSocketOwner is muxSocketOwner(): the pid of the master that owns the
// socket, "" when the socket file is missing, and unknown when it does not
// answer.
func j03MuxSocketOwner(ctx context.Context, socket string, runSSH func(context.Context, string, string) (string, error)) j03SocketOwner {
	if _, err := os.Stat(socket); err != nil {
		return j03SocketOwner{Known: true}
	}
	check, _ := runSSH(ctx, "check", socket)
	if match := j03MuxPid.FindStringSubmatch(check); match != nil {
		return j03SocketOwner{PID: match[1], Known: true}
	}

	return j03SocketOwner{Known: false}
}

func (j CleanupStaleMultiplexedConnections) cleanupOrphanedSshProcesses(ctx context.Context) {
	muxDir := j.muxDir()
	minAge := int(j.minAge(ctx).Seconds())
	owners := map[string]j03SocketOwner{}

	for _, process := range j.listProcesses(ctx) {
		socket := j03MasterMuxSocket(process.Args, muxDir)
		if socket == "" || process.ETimes < minAge || j03IsMuxProcessRetiring(ctx, process.PID, socket) {
			continue
		}

		owner, ok := owners[socket]
		if !ok {
			owner = j03MuxSocketOwner(ctx, socket, j.runSSH)
			owners[socket] = owner
		}
		if owner.Known && owner.PID != process.PID {
			j.reapOrphan(ctx, "ssh", process)
		}
	}
}

func (j CleanupStaleMultiplexedConnections) cleanupOrphanedCloudflaredProcesses(ctx context.Context) {
	minAge := int(j.minAge(ctx).Seconds())
	processes := j.listProcesses(ctx)

	sshPids := map[string]bool{}
	holderPids := []string{}
	for _, process := range processes {
		if j03SshBinary.MatchString(process.Args) {
			sshPids[process.PID] = true
			holderPids = append(holderPids, process.PID)
		}
	}

	for _, process := range processes {
		if sshPids[process.PID] || !strings.Contains(process.Args, "cloudflared access ssh") {
			continue
		}
		if process.ETimes >= minAge && !sshPids[process.PPID] && !j03StdinPipeHeldByAny(process.PID, holderPids) {
			j.reapOrphan(ctx, "cloudflared", process)
		}
	}
}

// j03StdinPipeHeldByAny reports whether one of holderPids holds the other end
// of the stdin pipe of pid. An unreadable stdin counts as held.
func j03StdinPipeHeldByAny(pid string, holderPids []string) bool {
	target, err := os.Readlink("/proc/" + pid + "/fd/0")
	if err != nil || !strings.HasPrefix(target, "pipe:") {
		return true
	}
	for _, holderPid := range holderPids {
		descriptors, globErr := filepath.Glob("/proc/" + holderPid + "/fd/*")
		if globErr != nil {
			continue
		}
		for _, descriptor := range descriptors {
			if link, linkErr := os.Readlink(descriptor); linkErr == nil && link == target {
				return true
			}
		}
	}

	return false
}

// reapOrphan kills a process, or only logs it while reaping is off.
func (j CleanupStaleMultiplexedConnections) reapOrphan(ctx context.Context, kind string, process j03ProcessInfo) {
	if !j.reapEnabled(ctx) {
		slog.InfoContext(ctx, "Orphaned "+kind+" process detected (dry-run, not killed)", "pid", process.PID, "etimes", process.ETimes, "command", process.Args)

		return
	}

	// SIGKILL ssh: a former master unlinks its ControlPath on SIGTERM, even
	// when a newer master owns that path now.
	signal := ""
	if kind == "ssh" {
		signal = "9"
	}
	if err := j.runKill(ctx, signal, process.PID); err != nil {
		slog.WarnContext(ctx, "could not kill an orphaned process", "kind", kind, "pid", process.PID, "error", err)

		return
	}
	slog.InfoContext(ctx, "Killed orphaned "+kind+" process", "pid", process.PID, "etimes", process.ETimes, "command", process.Args)
}

// j03MarkMuxProcessRetiring remembers a master that is being stopped.
func j03MarkMuxProcessRetiring(ctx context.Context, pid, socket string) {
	_ = cache.Put(ctx, j03MuxRetirementKey(pid, socket), true, j03MuxRetirementTTL)
}

// j03IsMuxProcessRetiring reports whether a master is being stopped.
func j03IsMuxProcessRetiring(ctx context.Context, pid, socket string) bool {
	retiring, err := cache.Has(ctx, j03MuxRetirementKey(pid, socket))

	return err == nil && retiring
}

// j03UnmarkMuxProcessRetiring forgets the mark of a master that did not stop.
func j03UnmarkMuxProcessRetiring(ctx context.Context, pid, socket string) {
	_ = cache.Forget(ctx, j03MuxRetirementKey(pid, socket))
}

// j03MuxRetirementKey is muxProcessRetirementKey().
func j03MuxRetirementKey(pid, socket string) string {
	sum := sha256.Sum256([]byte(j03ProcessScope() + "|" + pid + "|" + j03ProcessStartTime(pid) + "|" + socket))

	return "ssh_mux_retiring_" + hex.EncodeToString(sum[:])
}

// j03ProcessScope is processScope(): the host and the pid namespace.
func j03ProcessScope() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	namespace, err := os.Readlink("/proc/self/ns/pid")
	if err != nil || namespace == "" {
		namespace = "unknown"
	}

	return host + "|" + namespace
}

// j03ProcessStartTime is field 22 of /proc/<pid>/stat.
func j03ProcessStartTime(pid string) string {
	stat, err := os.ReadFile("/proc/" + pid + "/stat")
	if err != nil {
		return ""
	}
	// The second field is the command in parentheses, which may hold spaces.
	closing := strings.LastIndex(string(stat), ")")
	if closing < 0 || closing+2 >= len(stat) {
		return ""
	}
	fields := strings.Fields(string(stat)[closing+2:])
	if len(fields) < 20 {
		return ""
	}

	return fields[19]
}
