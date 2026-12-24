package config_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
)

func TestAppSignInNeedsAnAddressItCanBeTrustedAt(t *testing.T) {
	if config.Default().MCP.OAuth {
		t.Fatal("an upgrade would open the sign-in for apps by itself")
	}
	for address, says := range map[string]string{
		"":                              "server.public_url",
		"http://flows.example.com":      "https",
		"https://flows.example.com/kf":  "without a path",
		"https://flows.example.com?a":   "without a path",
		"https://flows.example.com?":    "?",
		"https://flows.example.com#":    "#",
		"https://flows.example.com/#":   "#",
		"https://*.example.com":         "host name",
		"https://flows.example.com:":    "host name",
		"https://flows.example.com:0":   "host name",
		"https://flows..example.com":    "host name",
		"https://flows.exämple.com":     "host name",
		"https://flows%20.example.com":  "server.public_url",
		"https://0.0.0.0":               "host name",
		"https://xn--flws-5qa.example":  "",
		"https://Flows.Example.com:443": "",
		"https://203.0.113.9:8443":      "",
		"https://[2001:db8::1]":         "",
		"https://flows.example.com":     "",
		"https://flows.example.com/":    "",
		"http://localhost:8080":         "",
		"http://127.0.0.1:8080":         "",
		"http://[::1]:8080":             "",
	} {
		cfg := config.Default()
		cfg.MCP.OAuth, cfg.Server.PublicURL = true, address
		err := cfg.Validate()
		if (err == nil) != (says == "") || err != nil && !(strings.Contains(err.Error(), says) && (strings.Contains(err.Error(), "mcp.oauth") || strings.Contains(err.Error(), "must be an absolute"))) {
			t.Errorf("with public_url %q: %v, want something about %q", address, err, says)
		}
	}
	cfg := config.Default()
	cfg.MCP.OAuth, cfg.MCP.Enabled, cfg.Server.PublicURL = true, false, "https://flows.example.com"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "mcp.enabled") {
		t.Errorf("without /mcp: %v", err)
	}
	t.Setenv("KILASFLOW_MCP_OAUTH", "true")
	t.Setenv("KILASFLOW_SERVER_PUBLIC_URL", "https://flows.example.com")
	loaded, err := config.Load("")
	if err != nil || !loaded.MCP.OAuth {
		t.Errorf("KILASFLOW_MCP_OAUTH=true gives %v, %v", loaded.MCP, err)
	}
}
