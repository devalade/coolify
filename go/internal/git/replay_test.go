package git

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
)

// p13Exchange is one recorded HTTP request and the answer it got.
type p13Exchange struct {
	Method          string            `json:"method"`
	URL             string            `json:"url"`
	Headers         map[string]string `json:"headers"`
	Body            string            `json:"body"`
	Status          int               `json:"status"`
	ResponseHeaders map[string]string `json:"response_headers"`
	ResponseBody    string            `json:"response_body"`
}

// p13Replay serves the recorded answers and checks every request the port
// sends against the recorded request.
type p13Replay struct {
	t         *testing.T
	exchanges []p13Exchange
	index     int
}

func (r *p13Replay) RoundTrip(request *http.Request) (*http.Response, error) {
	r.t.Helper()

	if r.index >= len(r.exchanges) {
		r.t.Fatalf("request %d is not recorded: %s %s", r.index+1, request.Method, request.URL)
	}

	exchange := r.exchanges[r.index]
	r.index++

	if request.Method != exchange.Method {
		r.t.Fatalf("request %d method = %s, PHP sent %s", r.index, request.Method, exchange.Method)
	}
	if !p13SameURL(exchange.URL, request.URL.String()) {
		r.t.Fatalf("request %d url = %s, PHP sent %s", r.index, request.URL, exchange.URL)
	}
	p13AssertHeaders(r.t, exchange.Headers, request.Header)

	body := ""
	if request.Body != nil {
		payload, err := io.ReadAll(request.Body)
		if err != nil {
			r.t.Fatalf("read request %d body: %v", r.index, err)
		}
		body = string(payload)
	}
	p13AssertBody(r.t, exchange.Body, body)

	headers := http.Header{}
	for name, value := range exchange.ResponseHeaders {
		headers.Set(name, value)
	}

	return &http.Response{
		StatusCode: exchange.Status,
		Header:     headers,
		Body:       io.NopCloser(strings.NewReader(exchange.ResponseBody)),
		Request:    request,
	}, nil
}

func (r *p13Replay) assertDone() {
	r.t.Helper()

	if r.index != len(r.exchanges) {
		r.t.Fatalf("port sent %d requests, PHP sent %d", r.index, len(r.exchanges))
	}
}

func p13ReadFixture(t *testing.T, name string, target any) {
	t.Helper()

	contents, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	if err := json.Unmarshal(contents, target); err != nil {
		t.Fatalf("decode fixture %s: %v", name, err)
	}
}

func p13FixtureNow(t *testing.T, value string) time.Time {
	t.Helper()

	now, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("parse fixture time %q: %v", value, err)
	}

	return now
}

func p13Client(t *testing.T, exchanges []p13Exchange, now time.Time) (*Client, *p13Replay) {
	t.Helper()

	replay := &p13Replay{t: t, exchanges: exchanges}

	client := NewClient()
	client.HTTP = &http.Client{Transport: replay}
	client.Delay = func(int, bool) time.Duration { return 0 }
	client.Now = func() time.Time { return now }

	return client, replay
}

func p13SameURL(want, got string) bool {
	wantURL, wantErr := url.Parse(want)
	gotURL, gotErr := url.Parse(got)
	if wantErr != nil || gotErr != nil {
		return want == got
	}

	if wantURL.Scheme != gotURL.Scheme || wantURL.Host != gotURL.Host {
		return false
	}
	if strings.TrimSuffix(wantURL.Path, "/") != strings.TrimSuffix(gotURL.Path, "/") {
		return false
	}

	return reflect.DeepEqual(wantURL.Query(), gotURL.Query())
}

func p13AssertHeaders(t *testing.T, want map[string]string, got http.Header) {
	t.Helper()

	gotHeaders := map[string]string{}
	for name, values := range got {
		lower := strings.ToLower(name)
		if p13DroppedHeader(lower) {
			continue
		}
		gotHeaders[lower] = strings.Join(values, ", ")
	}

	if !reflect.DeepEqual(want, gotHeaders) {
		t.Fatalf("request headers = %v, PHP sent %v", gotHeaders, want)
	}
}

// p13DroppedHeader drops the headers the transport adds and PHP's Guzzle also
// changes between versions.
func p13DroppedHeader(name string) bool {
	switch name {
	case "user-agent", "host", "content-length", "accept-encoding", "connection":
		return true
	default:
		return false
	}
}

func p13AssertBody(t *testing.T, want, got string) {
	t.Helper()

	if want == got {
		return
	}

	if json.Valid([]byte(want)) && json.Valid([]byte(got)) {
		var wantValue, gotValue any
		if json.Unmarshal([]byte(want), &wantValue) == nil && json.Unmarshal([]byte(got), &gotValue) == nil {
			if reflect.DeepEqual(wantValue, gotValue) {
				return
			}
		}
	}

	wantForm, wantErr := url.ParseQuery(want)
	gotForm, gotErr := url.ParseQuery(got)
	if wantErr == nil && gotErr == nil && len(wantForm) > 0 && reflect.DeepEqual(wantForm, gotForm) {
		return
	}

	t.Fatalf("request body = %q, PHP sent %q", got, want)
}

func p13AssertJSON(t *testing.T, got any, want json.RawMessage) {
	t.Helper()

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("encode the result: %v", err)
	}

	var gotValue, wantValue any
	if err := json.Unmarshal(encoded, &gotValue); err != nil {
		t.Fatalf("decode the result: %v", err)
	}
	if err := json.Unmarshal(want, &wantValue); err != nil {
		t.Fatalf("decode the fixture value %s: %v", want, err)
	}

	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("result = %s, PHP gave %s", encoded, want)
	}
}

func p13AssertError(t *testing.T, want string, got error) {
	t.Helper()

	if want == "" {
		if got != nil {
			t.Fatalf("unexpected error: %v", got)
		}

		return
	}

	if got == nil {
		t.Fatalf("error = nil, PHP failed with %q", want)
	}
	if got.Error() != want {
		t.Fatalf("error = %q, PHP failed with %q", got.Error(), want)
	}
}

// p13WantString returns a fixture string, where PHP's null is "".
func p13WantString(t *testing.T, want json.RawMessage) string {
	t.Helper()

	if len(want) == 0 || string(want) == "null" {
		return ""
	}

	var value string
	if err := json.Unmarshal(want, &value); err != nil {
		t.Fatalf("decode the fixture string %s: %v", want, err)
	}

	return value
}

func p13Encrypted(value string) *crypt.Encrypted[string] {
	if value == "" {
		return nil
	}

	return &crypt.Encrypted[string]{Value: value}
}
