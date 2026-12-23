package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
)

// A file or an environment from an older version, where auth.enabled was a
// boolean, means what it meant.
func TestAuthEnabledReadsEverySpellingOfABoolean(t *testing.T) {
	for written, want := range map[string]config.AuthMode{
		"true": config.AuthOn, "false": config.AuthOff, "auto": config.AuthAuto,
		"True": config.AuthOn, "1": config.AuthOn, "0": config.AuthOff, "FALSE": config.AuthOff,
		"AUTO": config.AuthAuto, `""`: config.AuthAuto, "": config.AuthAuto,
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte("auth:\n  enabled: "+written+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(path)
		if err != nil {
			t.Errorf("auth.enabled: %s: %v", written, err)
			continue
		}
		if cfg.Auth.Enabled != want {
			t.Errorf("auth.enabled: %s is read as %q, want %q", written, cfg.Auth.Enabled, want)
		}
	}
	for written, want := range map[string]config.AuthMode{"true": config.AuthOn, "false": config.AuthOff, "": config.AuthAuto, "t": config.AuthOn} {
		t.Setenv("KILASFLOW_AUTH_ENABLED", written)
		cfg, err := config.Load("")
		if err != nil || cfg.Auth.Enabled != want {
			t.Errorf("KILASFLOW_AUTH_ENABLED=%q is read as %q (%v), want %q", written, cfg.Auth.Enabled, err, want)
		}
	}
	for _, written := range []string{"yes please", "off", "disabled"} {
		t.Setenv("KILASFLOW_AUTH_ENABLED", written)
		if cfg, err := config.Load(""); err == nil {
			t.Errorf("KILASFLOW_AUTH_ENABLED=%q was accepted as %q", written, cfg.Auth.Enabled)
		}
	}
}

func TestPublishedOnIsAnAddressAndAPort(t *testing.T) {
	for written, valid := range map[string]bool{
		"": true, "127.0.0.1:8080": true, "0.0.0.0:80": true, "[::1]:8080": true, ":8080": true,
		"8080": false, "127.0.0.1": false, "127.0.0.1:": false, "127.0.0.1:http": false,
	} {
		t.Setenv("KILASFLOW_SERVER_PUBLISHED_ON", written)
		if _, err := config.Load(""); (err == nil) != valid {
			t.Errorf("server.published_on %q: error = %v, want valid %v", written, err, valid)
		}
	}
}
