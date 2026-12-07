package feature_test

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/event"

	"app/events"
	"app/models"
)

// TestTheExistingEchoClientReceivesAnEventFromGo is the F-12 gate: the Go
// Reverb server speaks the Pusher protocol to the frontend's Echo client.
//
// The client below connects and subscribes exactly as public/js/echo.js does:
// the pusher-js handshake at /app/{key}, then POST /broadcasting/auth for the
// private channel, then pusher:subscribe with the signed grant. The listener is
// a current page's: it asks Echo for "TestEvent" on private-team.1, and Echo's
// App.Events namespace makes that App\Events\TestEvent. A Go event must arrive
// under that name with the payload PHP broadcasts.
func TestTheExistingEchoClientReceivesAnEventFromGo(t *testing.T) {
	dsn := f12Database(t)
	addr := f12StartReverb(t, dsn)
	client := f12ClientOn(t, dsn, addr)

	user := &models.User{ID: 1}
	teamID := int64(1)

	echo := f12Connect(t, addr, f12Key)
	auth, _ := f12AuthorizeFor(t, client.ActingAs(user), "private-team.1", echo.id)["auth"].(string)
	echo.f12Subscribe("private-team.1", auth)

	// The page's handler dispatched the application's test event.
	if err := event.Dispatch(client.ActingAs(user).Context(), events.TestEvent{TeamID: &teamID}); err != nil {
		t.Fatalf("dispatch TestEvent: %v", err)
	}

	name, channel, data := echo.f12Receive()
	if name != `App\Events\TestEvent` {
		t.Errorf("the event is %q, but Echo's listener for TestEvent binds App\\Events\\TestEvent", name)
	}
	if channel != "private-team.1" {
		t.Errorf("the event arrived on %q, want private-team.1", channel)
	}
	if got := data["teamId"]; got != float64(1) {
		t.Errorf("the payload is %v, but PHP broadcasts {\"teamId\":1}", data)
	}
}

// TestTheReverbServerRefusesAGrantForAnotherSocket proves the subscription check
// is real: a grant signed for one browser's socket cannot subscribe another.
func TestTheReverbServerRefusesAGrantForAnotherSocket(t *testing.T) {
	dsn := f12Database(t)
	addr := f12StartReverb(t, dsn)
	client := f12ClientOn(t, dsn, addr)

	echo := f12Connect(t, addr, f12Key)
	auth, _ := f12AuthorizeFor(t, client.ActingAs(&models.User{ID: 1}), "private-team.1", "999.999")["auth"].(string)
	echo.send(map[string]any{
		"event": "pusher:subscribe",
		"data":  map[string]any{"channel": "private-team.1", "auth": auth},
	})

	if answer := echo.receive(); answer["event"] != "pusher:error" {
		t.Fatalf("the subscription answered %v, want pusher:error for a grant of another socket", answer)
	}
}

// f12StartReverb builds the application and runs its reverb:start command on a
// free port, and returns the address it listens on.
func f12StartReverb(t *testing.T, dsn string) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve a port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))

	binary := filepath.Join(t.TempDir(), "coolify")
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Dir = f12ModuleRoot(t)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the application: %v\n%s", err, output)
	}

	var output strings.Builder
	server := exec.Command(binary, "reverb:start", "--host=127.0.0.1", "--port="+strconv.Itoa(port))
	server.Dir = f12ModuleRoot(t)
	server.Env = append(os.Environ(),
		"DATABASE_URL="+dsn,
		"APP_ENV=testing",
		"CACHE_STORE=memory",
		"SESSION_DRIVER=memory",
		"QUEUE_CONNECTION=sync",
		"REDIS_URL=",
		"OTEL_SDK_DISABLED=true",
	)
	server.Env = append(server.Env, f12ReverbEnv(strconv.Itoa(port))...)
	server.Stdout = &output
	server.Stderr = &output
	if err := server.Start(); err != nil {
		t.Fatalf("start the Reverb server: %v", err)
	}
	t.Cleanup(func() {
		_ = server.Process.Kill()
		_ = server.Wait()
	})

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			conn.Close()

			return addr
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = server.Process.Kill()
	_ = server.Wait()
	t.Fatalf("the Reverb server did not listen on %s: %s", addr, output.String())

	return ""
}

// f12ReverbEnv returns the credentials and the port that the Reverb server and
// the application's broadcaster must share.
func f12ReverbEnv(port string) []string {
	return []string{
		"REVERB_APP_ID=coolify",
		"REVERB_APP_KEY=" + f12Key,
		"REVERB_APP_SECRET=" + f12Secret,
		"REVERB_SERVER_HOST=127.0.0.1",
		"REVERB_HOST=127.0.0.1",
		"REVERB_PORT=" + port,
		"REVERB_SCHEME=http",
	}
}

func f12ModuleRoot(t *testing.T) string {
	t.Helper()

	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("find the module root: %v", err)
	}

	return root
}
