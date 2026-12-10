package netpolicy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestCheckAddresses(t *testing.T) {
	selfHosted := Policy{AllowPrivate: true}
	cloud := Policy{}

	cases := []struct {
		name    string
		policy  Policy
		address string
		want    error
	}{
		{"public v4", cloud, "93.184.216.34", nil},
		{"public v6", cloud, "2606:2800:220:1:248:1893:25c8:1946", nil},
		{"public v4 mapped", cloud, "::ffff:93.184.216.34", nil},
		{"loopback", selfHosted, "127.0.0.1", ErrPrivate},
		{"loopback v6", selfHosted, "::1", ErrPrivate},
		{"loopback mapped", selfHosted, "::ffff:127.0.0.1", ErrPrivate},
		{"metadata", selfHosted, "169.254.169.254", ErrLinkLocal},
		{"link-local v6", selfHosted, "fe80::1", ErrLinkLocal},
		{"private on self-hosted", selfHosted, "10.0.0.5", nil},
		{"private v6 on self-hosted", selfHosted, "fd00::5", nil},
		{"private on cloud", cloud, "10.0.0.5", ErrPrivate},
		{"unspecified v4", selfHosted, "0.0.0.0", ErrPrivate},
		{"this network", selfHosted, "0.1.2.3", ErrPrivate},
		{"unspecified v6", selfHosted, "::", ErrPrivate},
		{"CGNAT on self-hosted", selfHosted, "100.64.0.1", nil},
		{"CGNAT on cloud", cloud, "100.64.0.1", ErrPrivate},
		{"NAT64 metadata", selfHosted, "64:ff9b::a9fe:a9fe", ErrLinkLocal},
		{"NAT64 public", selfHosted, "64:ff9b::5db8:d822", ErrPrivate},
		{"6to4 loopback", selfHosted, "2002:7f00:1::", ErrPrivate},
		{"6to4 public", selfHosted, "2002:5db8:d822::", ErrPrivate},
		{"IETF protocol range", selfHosted, "192.0.0.8", ErrPrivate},
		{"benchmark range", selfHosted, "198.19.0.1", ErrPrivate},
		{"documentation", selfHosted, "203.0.113.9", ErrPrivate},
		{"multicast", selfHosted, "224.0.0.1", ErrPrivate},
		{"multicast v6", selfHosted, "ff02::1", ErrPrivate},
		{"reserved", selfHosted, "240.0.0.1", ErrPrivate},
		{"broadcast", selfHosted, "255.255.255.255", ErrPrivate},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.policy.Check(netip.MustParseAddr(c.address), c.address)
			if !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
				t.Fatalf("Check(%s) = %v, want %v", c.address, err, c.want)
			}
		})
	}
}

func TestAllowlistOpensLoopbackAndReservedAddresses(t *testing.T) {
	policy := Policy{AllowLocalhost: true, Allowlist: []string{"127.0.0.1", "git.corp.example", "100.100.0.0/16"}}

	if err := policy.Check(netip.MustParseAddr("127.0.0.1"), "127.0.0.1"); err != nil {
		t.Fatalf("an allowlisted loopback address: %v", err)
	}
	if err := policy.Check(netip.MustParseAddr("127.0.0.2"), "127.0.0.2"); !errors.Is(err, ErrPrivate) {
		t.Fatalf("another loopback address = %v, want refused", err)
	}
	if err := policy.Check(netip.MustParseAddr("127.0.0.2"), "git.corp.example"); err != nil {
		t.Fatalf("loopback behind an allowlisted name: %v", err)
	}
	if err := policy.Check(netip.MustParseAddr("100.100.1.1"), "x"); err != nil {
		t.Fatalf("an allowlisted CGNAT range: %v", err)
	}
	if err := (Policy{Allowlist: []string{"127.0.0.1"}}).Check(netip.MustParseAddr("127.0.0.1"), "127.0.0.1"); !errors.Is(err, ErrPrivate) {
		t.Fatalf("loopback without the switch = %v, want refused", err)
	}
	// An allowlisted NAT64 range still may not carry the metadata address.
	nat := Policy{Allowlist: []string{"64:ff9b::/96"}}
	if err := nat.Check(netip.MustParseAddr("64:ff9b::a9fe:a9fe"), "x"); !errors.Is(err, ErrLinkLocal) {
		t.Fatalf("allowlisted NAT64 with metadata = %v, want link-local", err)
	}
}

func TestResolveChecksEveryAnswer(t *testing.T) {
	lookup := func(answers ...string) Lookup {
		return func(context.Context, string) ([]netip.Addr, error) {
			var addresses []netip.Addr
			for _, answer := range answers {
				addresses = append(addresses, netip.MustParseAddr(answer))
			}

			return addresses, nil
		}
	}
	policy := Policy{AllowPrivate: true}
	ctx := context.Background()

	if addresses, err := policy.Resolve(ctx, "git.example.com", lookup("93.184.216.34")); err != nil || len(addresses) != 1 {
		t.Fatalf("public host = %v, %v", addresses, err)
	}
	if _, err := policy.Resolve(ctx, "git.example.com", lookup("93.184.216.34", "127.0.0.1")); !errors.Is(err, ErrPrivate) {
		t.Fatalf("one loopback answer = %v, want refused", err)
	}
	if _, err := policy.Resolve(ctx, "git.example.com", lookup()); !errors.Is(err, ErrUnresolved) {
		t.Fatalf("no answer = %v, want unresolved", err)
	}
	if _, err := policy.Resolve(ctx, "localhost", lookup("93.184.216.34")); !errors.Is(err, ErrPrivate) {
		t.Fatalf("localhost = %v, want refused", err)
	}
	if _, err := (Policy{}).Resolve(ctx, "db.internal", lookup("93.184.216.34")); !errors.Is(err, ErrPrivate) {
		t.Fatalf(".internal on cloud = %v, want refused", err)
	}
	if _, err := policy.Resolve(ctx, "[64:ff9b::a9fe:a9fe]", nil); !errors.Is(err, ErrLinkLocal) {
		t.Fatalf("bracketed NAT64 metadata = %v, want link-local", err)
	}
}

func TestDialContextRefusesAtRequestTime(t *testing.T) {
	hit := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer server.Close()

	rebound := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	_, port, _ := net.SplitHostPort(server.Listener.Addr().String())

	for _, address := range []string{
		net.JoinHostPort("rebinding.example.com", port),
		net.JoinHostPort("127.0.0.1", port),
		net.JoinHostPort("169.254.169.254", "80"),
	} {
		conn, err := DialContext(nil, rebound)(context.Background(), "tcp", address)
		if err == nil {
			conn.Close()
			t.Fatalf("dialed %s", address)
		}
		if !errors.Is(err, ErrPrivate) && !errors.Is(err, ErrLinkLocal) {
			t.Fatalf("dial %s: %v", address, err)
		}
	}
	if hit {
		t.Fatal("the server was reached")
	}
}
