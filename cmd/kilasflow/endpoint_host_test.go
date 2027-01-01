package main

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func TestWhichWorkspaceNeedsNoHostRecord(t *testing.T) {
	for name, test := range map[string]struct {
		auth      config.Auth
		publicURL string
		want      string
	}{
		"no sign-in":                   {config.Auth{Enabled: config.AuthOff, BootstrapTenant: "acme"}, "", repository.DefaultTenantID},
		"sign-in, its address known":   {config.Auth{BootstrapTenant: "acme"}, "https://flows.example.test", "acme"},
		"sign-in, its address unknown": {config.Auth{BootstrapTenant: "acme"}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := hostExempt(config.Config{Auth: test.auth, Server: config.Server{PublicURL: test.publicURL}}); got != test.want {
				t.Errorf("hostExempt() = %q, want %q", got, test.want)
			}
		})
	}
}
