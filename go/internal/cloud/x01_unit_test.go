package cloud

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type x01RoundTrip func(*http.Request) (*http.Response, error)

func (f x01RoundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestX01RateLimitResetHeaderIsReadAsSeconds(t *testing.T) {
	now := time.Unix(1_000, 0)
	client := NewClient()
	client.Now = func() time.Time { return now }
	client.Sleep = func(context.Context, time.Duration) error { return nil }
	client.HTTP = &http.Client{Transport: x01RoundTrip(func(request *http.Request) (*http.Response, error) {
		headers := http.Header{}
		headers.Set("RateLimit-Reset", "1030")

		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     headers,
			Body:       io.NopCloser(strings.NewReader("{}")),
			Request:    request,
		}, nil
	})}

	service := NewDigitalOcean("token")
	service.Client = client

	_, err := service.GetAccount(context.Background())

	var rate *RateLimitError
	if !errors.As(err, &rate) {
		t.Fatalf("error = %v, want a rate limit error", err)
	}
	if rate.RetryAfter == nil || *rate.RetryAfter != 30 {
		t.Fatalf("retry after = %v, want 30", rate.RetryAfter)
	}
}

func TestX01HetznerIPv6Address(t *testing.T) {
	cases := []struct {
		network *string
		want    string
	}{
		{network: nil, want: ""},
		{network: x01Pointer(""), want: ""},
		{network: x01Pointer("2A01:04F8:C016:BD23::/64"), want: "2a01:4f8:c016:bd23::1"},
		{network: x01Pointer("2a01:4f8:c016:bd23::5"), want: "2a01:4f8:c016:bd23::5"},
		{network: x01Pointer("not-an-address"), want: ""},
	}

	for _, testCase := range cases {
		got := HetznerIPv6Address(testCase.network)
		if testCase.want == "" {
			if got != nil {
				t.Errorf("HetznerIPv6Address(%v) = %q, want nil", testCase.network, *got)
			}

			continue
		}
		if got == nil || *got != testCase.want {
			t.Errorf("HetznerIPv6Address(%v) = %v, want %q", testCase.network, got, testCase.want)
		}
	}
}

func x01Pointer(value string) *string {
	return &value
}
