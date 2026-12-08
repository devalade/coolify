package compose_test

import (
	"testing"

	"app/internal/compose"
	"app/tests/parser"
)

func TestEveryTemplateParses(t *testing.T) {
	root := repoRoot(t)
	cases, err := parser.ServiceCases(root)
	if err != nil {
		t.Fatal(err)
	}
	failures := 0
	for _, c := range cases {
		if c.Template == "" {
			continue
		}
		fixture, err := parser.Load(root, c)
		if err != nil {
			t.Fatal(err)
		}
		server := &compose.Server{IP: "10.0.0.1", Proxy: compose.ProxyTraefik}
		server.Settings.TraefikCertificateResol = "letsencrypt"
		service := compose.NewServiceParser("uuid-template", "service", string(fixture.Compose), server, "p", "production")
		service.ServiceType = &c.ServiceType
		if _, err := service.Parse(); err != nil {
			failures++
			t.Errorf("%s: %v", c.Name, err)

			continue
		}
		if _, err := service.Parse(); err != nil {
			failures++
			t.Errorf("%s second parse: %v", c.Name, err)
		}
	}
	if failures > 0 {
		t.Errorf("%d templates failed to parse", failures)
	}
}
