package feature_test

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"
)

// f12Echo is the Pusher-protocol client the frontend's Echo instance speaks:
// it opens /app/{key}, sends pusher:subscribe with the auth the application
// signed, and reads the events the server publishes on the channel.
type f12Echo struct {
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
	id   string
}

const (
	f12OpText  = 0x1
	f12OpPing  = 0x9
	f12OpPong  = 0xA
	f12OpClose = 0x8
)

// f12Connect opens a WebSocket the way Echo's connector does, with protocol 7
// and the bundle's client name, and returns it once it is established.
func f12Connect(t *testing.T, addr, key string) *f12Echo {
	t.Helper()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial the Reverb server: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatalf("read a WebSocket key: %v", err)
	}
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/app/"+key+"?protocol=7&client=js&version=8.4.0", nil)
	if err != nil {
		t.Fatalf("build the WebSocket request: %v", err)
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", base64.StdEncoding.EncodeToString(nonce))
	req.Header.Set("Origin", "http://localhost")
	if err := req.Write(conn); err != nil {
		t.Fatalf("send the WebSocket handshake: %v", err)
	}

	reader := bufio.NewReader(conn)
	res, err := http.ReadResponse(reader, req)
	if err != nil {
		t.Fatalf("read the WebSocket handshake: %v", err)
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("the handshake answered %d, want 101", res.StatusCode)
	}

	echo := &f12Echo{t: t, conn: conn, r: reader}
	established := echo.receive()
	if established["event"] != "pusher:connection_established" {
		t.Fatalf("the first message is %v, want pusher:connection_established", established)
	}
	data, ok := established["data"].(map[string]any)
	if !ok {
		t.Fatalf("the connection message has no data: %v", established)
	}
	echo.id, _ = data["socket_id"].(string)
	if echo.id == "" {
		t.Fatalf("the connection message has no socket_id: %v", established)
	}

	return echo
}

// f12Subscribe subscribes to channel with the auth a browser receives from
// POST /broadcasting/auth.
func (e *f12Echo) f12Subscribe(channel, auth string) {
	e.t.Helper()

	e.send(map[string]any{
		"event": "pusher:subscribe",
		"data":  map[string]any{"channel": channel, "auth": auth},
	})
	subscribed := e.receive()
	if subscribed["event"] != "pusher_internal:subscription_succeeded" || subscribed["channel"] != channel {
		e.t.Fatalf("the subscription answered %v, want pusher_internal:subscription_succeeded on %s", subscribed, channel)
	}
}

// f12Receive returns the next event's name, channel, and decoded data.
func (e *f12Echo) f12Receive() (name, channel string, data map[string]any) {
	e.t.Helper()

	message := e.receive()
	name, _ = message["event"].(string)
	channel, _ = message["channel"].(string)
	data, _ = message["data"].(map[string]any)

	return name, channel, data
}

func (e *f12Echo) send(message any) {
	e.t.Helper()

	payload, err := json.Marshal(message)
	if err != nil {
		e.t.Fatalf("encode %v: %v", message, err)
	}
	e.writeFrame(f12OpText, payload)
}

// writeFrame sends a masked text frame, as a browser does.
func (e *f12Echo) writeFrame(opcode byte, payload []byte) {
	e.t.Helper()

	header := []byte{0x80 | opcode, 0x80}
	switch {
	case len(payload) <= 125:
		header[1] |= byte(len(payload))
	case len(payload) <= 0xFFFF:
		header[1] |= 126
		header = binary.BigEndian.AppendUint16(header, uint16(len(payload)))
	default:
		header[1] |= 127
		header = binary.BigEndian.AppendUint64(header, uint64(len(payload)))
	}
	mask := make([]byte, 4)
	if _, err := rand.Read(mask); err != nil {
		e.t.Fatalf("read a WebSocket mask: %v", err)
	}
	masked := slices.Clone(payload)
	for i := range masked {
		masked[i] ^= mask[i%4]
	}
	if _, err := e.conn.Write(slices.Concat(header, mask, masked)); err != nil {
		e.t.Fatalf("write a WebSocket frame: %v", err)
	}
}

// receive reads the next message within five seconds, answering pings, and
// decodes the data field that pusher-js decodes for Echo's listeners.
func (e *f12Echo) receive() map[string]any {
	e.t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for {
		opcode, payload := e.readFrame(deadline)
		switch opcode {
		case f12OpPing:
			e.writeFrame(f12OpPong, payload)
			continue
		case f12OpClose:
			e.t.Fatalf("the server closed the connection: %s", payload)
		case f12OpText:
			var message map[string]any
			if err := json.Unmarshal(payload, &message); err != nil {
				e.t.Fatalf("the server sent %q, which isn't a JSON object: %v", payload, err)
			}
			if encoded, ok := message["data"].(string); ok {
				var decoded any
				if json.Unmarshal([]byte(encoded), &decoded) == nil {
					message["data"] = decoded
				}
			}

			return message
		default:
			e.t.Fatalf("the server sent an unexpected frame with opcode %d", opcode)
		}
	}
}

func (e *f12Echo) readFrame(deadline time.Time) (byte, []byte) {
	e.t.Helper()

	if err := e.conn.SetReadDeadline(deadline); err != nil {
		e.t.Fatalf("set the read deadline: %v", err)
	}
	header := make([]byte, 2)
	if _, err := readFull(e.r, header); err != nil {
		e.t.Fatalf("read a WebSocket frame: %v", err)
	}
	length := uint64(header[1] & 0x7F)
	switch length {
	case 126:
		extended := make([]byte, 2)
		if _, err := readFull(e.r, extended); err != nil {
			e.t.Fatalf("read a WebSocket frame length: %v", err)
		}
		length = uint64(binary.BigEndian.Uint16(extended))
	case 127:
		extended := make([]byte, 8)
		if _, err := readFull(e.r, extended); err != nil {
			e.t.Fatalf("read a WebSocket frame length: %v", err)
		}
		length = binary.BigEndian.Uint64(extended)
	}
	payload := make([]byte, length)
	if _, err := readFull(e.r, payload); err != nil {
		e.t.Fatalf("read a WebSocket frame payload: %v", err)
	}

	return header[0] & 0x0F, payload
}

func readFull(r *bufio.Reader, buffer []byte) (int, error) {
	read := 0
	for read < len(buffer) {
		n, err := r.Read(buffer[read:])
		read += n
		if err != nil {
			return read, fmt.Errorf("read %d of %d bytes: %w", read, len(buffer), err)
		}
	}

	return read, nil
}
