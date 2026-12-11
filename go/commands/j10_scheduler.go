package commands

// J-10: schedule:leader runs the scheduler on exactly one instance.
//
// The framework's schedule:work runs every due task of the J-01 table every
// minute, and only the tasks with OnOneRunner skip a second scheduler. Tasks
// such as cleanup:database --yes or horizon:snapshot have no such lock (PHP
// ran one scheduler per instance), so two schedulers that run at once, as
// during a rolling restart or after an operator scales the service to two,
// would run them twice. schedule:leader takes a cache lock first and starts
// schedule:work as a child process only while it holds the lock. The other
// instances stay on standby and take over within one lock lifetime when the
// leader stops or loses the lock.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/console"
)

// J10SchedulerLockName is the cache lock that names the leader.
const J10SchedulerLockName = "j10:scheduler-leader"

func init() {
	All = append(All, &ScheduleLeader{})
}

// ScheduleLeader runs schedule:work on the instance that holds the leader lock.
type ScheduleLeader struct {
	// TTL is the lock lifetime in seconds. The leader renews it every third of
	// that time and stops the scheduler before the lock can expire unseen.
	TTL int
	// Poll is how often a standby instance tries to take the lock, in seconds.
	Poll int
	// AllowLocalLock lets the command run with a cache store that no other
	// process can see, which gives no leader election at all.
	AllowLocalLock bool
}

func (*ScheduleLeader) Name() string { return "schedule:leader" }

func (*ScheduleLeader) Description() string {
	return "Run schedule:work on the one instance that holds the scheduler lock"
}

func (*ScheduleLeader) LongRunning() bool { return true }

func (c *ScheduleLeader) Flags(flags *flag.FlagSet) {
	flags.IntVar(&c.TTL, "ttl", 30, "Lifetime of the leader lock in `seconds`")
	flags.IntVar(&c.Poll, "poll", 5, "Seconds between two tries of a standby instance to take the lock")
	flags.BoolVar(&c.AllowLocalLock, "allow-local-lock", false, "Run although the cache store is not shared between processes")
}

func (c *ScheduleLeader) Run(ctx context.Context, con *console.Console) error {
	if c.TTL < 3 || c.Poll < 1 {
		return errors.New("--ttl must be at least 3 seconds and --poll at least 1 second")
	}

	store := cache.From(ctx)
	if !c.AllowLocalLock && !j10SharedStore(store) {
		return errors.New("the cache store is not shared between processes, so the leader lock cannot keep a second scheduler away: set CACHE_STORE=redis (or database), or pass --allow-local-lock for a single scheduler")
	}

	ttl := time.Duration(c.TTL) * time.Second
	leader := &j10Leader{
		lock: store.Lock(J10SchedulerLockName, ttl),
		ttl:  ttl,
		poll: time.Duration(c.Poll) * time.Second,
		start: func(ctx context.Context) (j10Child, error) {
			return j10StartScheduleWork(ctx, con.Stdout(), con.Stderr())
		},
		state: func(state string) { j10Heartbeat(J10RoleScheduler, state) },
		note:  func(message string) { con.Info(message) },
	}

	return leader.run(ctx)
}

// j10SharedStore reports whether other processes can see the cache store.
func j10SharedStore(store *cache.Cache) bool {
	switch store.Store().(type) {
	case *cache.MemoryStore, cache.DiscardStore, *cache.DiscardStore:
		return false
	default:
		return true
	}
}

// j10Lock is the part of cache.AtomicLock the election uses.
type j10Lock interface {
	Acquire(ctx context.Context) (bool, error)
	Refresh(ctx context.Context) (bool, error)
	Release(ctx context.Context) (bool, error)
}

// j10Child is the scheduler process of a leader.
type j10Child interface {
	// Stop asks the scheduler to finish its running tasks and exit.
	Stop()
	// Kill ends the scheduler at once.
	Kill()
	// Done receives the exit result once, then closes.
	Done() <-chan error
}

// j10KillAfter is how long a scheduler that lost the lock may take to finish
// before it is killed.
const j10KillAfter = 5 * time.Second

type j10Leader struct {
	lock  j10Lock
	ttl   time.Duration
	poll  time.Duration
	start func(ctx context.Context) (j10Child, error)
	// killAfter is j10KillAfter when zero.
	killAfter time.Duration
	// state reports "standby" or "leader" for the health check. It is called
	// only after a call that reached the lock store returned.
	state func(state string)
	note  func(message string)
}

func (l *j10Leader) grace() time.Duration {
	if l.killAfter > 0 {
		return l.killAfter
	}

	return j10KillAfter
}

// call runs a lock operation with a deadline, so a hung Redis cannot hold the
// election loop.
func (l *j10Leader) call(ctx context.Context, operation func(context.Context) (bool, error)) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, l.ttl/6)
	defer cancel()

	return operation(ctx)
}

// run alternates between standby and leading until ctx ends. It returns an
// error when the scheduler exits by itself, so the container supervisor
// restarts the instance and another one may take over in the meantime.
func (l *j10Leader) run(ctx context.Context) error {
	for ctx.Err() == nil {
		acquired, err := l.call(ctx, l.lock.Acquire)
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil:
			// No heartbeat: the lock store is unreachable.
			l.note(fmt.Sprintf("Cannot reach the leader lock, retrying: %v", err))
		case !acquired:
			l.state("standby")
		default:
			l.state("leader")
			l.note("This instance is the scheduler leader.")
			if err := l.lead(ctx); err != nil {
				return err
			}

			continue
		}

		select {
		case <-ctx.Done():
		case <-time.After(l.poll):
		}
	}

	return nil
}

type j10Renewal struct {
	held bool
	err  error
}

// lead runs the scheduler while the lock is held. It returns nil when the
// leader stops or loses the lock, and an error when the scheduler dies.
//
// The renewal runs beside the loop and has its own deadline, and the
// scheduler is stopped at lastHeld+ttl-renewEvery whether or not a renewal
// returns, so it never runs past the point where another instance may take
// the lock.
func (l *j10Leader) lead(ctx context.Context) error {
	child, err := l.start(ctx)
	if err != nil {
		_, _ = l.call(context.WithoutCancel(ctx), l.lock.Release)

		return fmt.Errorf("start schedule:work: %w", err)
	}

	renewEvery := l.ttl / 3
	ticker := time.NewTicker(renewEvery)
	defer ticker.Stop()
	lastHeld := time.Now()
	expiry := time.NewTimer(l.ttl - renewEvery)
	defer expiry.Stop()
	renewals := make(chan j10Renewal, 1)
	renewing := false
	// settle waits for a renewal in flight (bounded by its deadline), so that
	// it cannot take the lock again after this instance gave it back.
	settle := func() {
		if renewing {
			<-renewals
			renewing = false
		}
	}

	for {
		select {
		case <-ctx.Done():
			// A deploy or a stop: keep the lock until the running tasks end,
			// so no standby starts the same tasks beside them.
			child.Stop()
			l.drain(child)
			settle()
			_, _ = l.call(context.WithoutCancel(ctx), l.lock.Release)

			return nil
		case err := <-child.Done():
			settle()
			_, _ = l.call(context.WithoutCancel(ctx), l.lock.Release)
			if err == nil {
				err = errors.New("it exited")
			}

			return fmt.Errorf("schedule:work stopped: %w", err)
		case <-ticker.C:
			if renewing {
				continue
			}
			renewing = true
			go func() {
				held, err := l.call(context.WithoutCancel(ctx), l.lock.Refresh)
				renewals <- j10Renewal{held: held, err: err}
			}()
		case renewal := <-renewals:
			renewing = false
			switch {
			case renewal.err != nil:
				l.note(fmt.Sprintf("Cannot renew the leader lock, retrying: %v", renewal.err))
			case renewal.held:
				lastHeld = time.Now()
				expiry.Reset(l.ttl - renewEvery)
				l.state("leader")
			default:
				l.state("standby")
				l.note("The leader lock belongs to another instance now, stopping the scheduler.")
				l.stepDown(ctx, child, settle)

				return nil
			}
		case <-expiry.C:
			l.note(fmt.Sprintf("Cannot renew the leader lock before it expires (last held %s ago), stopping the scheduler.", time.Since(lastHeld).Truncate(time.Millisecond)))
			l.stepDown(ctx, child, settle)

			return nil
		}
	}
}

// stepDown stops the scheduler of an instance that is no longer sure to hold
// the lock: it asks it to finish, kills it after the grace period, and then
// gives the lock back when it is still ours.
func (l *j10Leader) stepDown(ctx context.Context, child j10Child, settle func()) {
	child.Stop()
	select {
	case <-child.Done():
	case <-time.After(l.grace()):
		l.note("The scheduler did not stop in time, killing it.")
		child.Kill()
		<-child.Done()
	}
	settle()
	_, _ = l.call(context.WithoutCancel(ctx), l.lock.Release)
}

// drain waits for the scheduler to exit on a stop and keeps the lock alive
// meanwhile. The container's stop grace period bounds the wait.
func (l *j10Leader) drain(child j10Child) {
	ticker := time.NewTicker(l.ttl / 3)
	defer ticker.Stop()

	for {
		select {
		case <-child.Done():
			return
		case <-ticker.C:
			_, _ = l.call(context.Background(), l.lock.Refresh)
		}
	}
}

// j10Process is schedule:work running as a child of this process.
type j10Process struct {
	cmd  *exec.Cmd
	done chan error
}

// j10StartScheduleWork runs this binary's schedule:work, so the scheduler is
// the framework's own, with its due-task and OnOneRunner handling.
func j10StartScheduleWork(ctx context.Context, stdout, stderr io.Writer) (j10Child, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find the application binary: %w", err)
	}

	cmd := exec.Command(program, "schedule:work", "--no-interaction")
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	process := &j10Process{cmd: cmd, done: make(chan error, 1)}
	go func() {
		process.done <- cmd.Wait()
		close(process.done)
	}()

	return process, nil
}

func (p *j10Process) Stop() { _ = p.cmd.Process.Signal(syscall.SIGTERM) }

func (p *j10Process) Kill() { _ = p.cmd.Process.Kill() }

func (p *j10Process) Done() <-chan error { return p.done }
