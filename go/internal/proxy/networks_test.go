package proxy_test

import (
	"reflect"
	"testing"

	"app/internal/proxy"
)

func TestConnectProxyToNetworksSwarm(t *testing.T) {
	got := proxy.ConnectProxyToNetworks([]string{"coolify-overlay"}, true)
	want := []string{
		"docker network inspect 'coolify-overlay' >/dev/null 2>&1 || docker network create --driver overlay --attachable 'coolify-overlay' >/dev/null",
		"docker network connect --gw-priority -1 'coolify-overlay' coolify-proxy >/dev/null 2>&1 || docker network connect 'coolify-overlay' coolify-proxy >/dev/null 2>&1 || true",
		"echo 'Successfully connected coolify-proxy to 'coolify-overlay' network.'",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("swarm commands = %v, want %v", got, want)
	}
}

func TestConnectProxyToNetworksStandalone(t *testing.T) {
	got := proxy.ConnectProxyToNetworks([]string{"coolify"}, false)
	if len(got) != 8 {
		t.Fatalf("got %d commands, want the 8-line script: %v", len(got), got)
	}
	if got[0] != `for network in $(docker inspect $(docker ps -a --filter label=coolify.managed=true --format "{{.ID}}") --format='{{range $network, $_ := .NetworkSettings.Networks}}{{println $network}}{{end}}' 2>/dev/null | sort -u); do` {
		t.Errorf("first command = %q", got[0])
	}
	if got[7] != "done" {
		t.Errorf("last command = %q", got[7])
	}
}

func TestEnsureProxyNetworksExist(t *testing.T) {
	got := proxy.EnsureProxyNetworksExist([]string{"coolify"}, false)
	want := []string{
		"echo 'Ensuring network 'coolify' exists...'",
		proxy.DockerProxyNetworkEnsureCommand("coolify"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}

	got = proxy.EnsureProxyNetworksExist([]string{"coolify-overlay"}, true)
	want = []string{
		"echo 'Ensuring network 'coolify-overlay' exists...'",
		"docker network inspect 'coolify-overlay' >/dev/null 2>&1 || docker network create --driver overlay --attachable 'coolify-overlay'",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("swarm commands = %v, want %v", got, want)
	}
}

func TestShellQuote(t *testing.T) {
	if got := proxy.ShellQuote("it's"); got != `'it'\''s'` {
		t.Errorf("ShellQuote = %s", got)
	}
}
