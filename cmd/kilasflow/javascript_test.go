package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/jsworker"
)

// A worker user the server cannot start workers as stops the boot, naming the
// keys, instead of failing every JavaScript run after it. The server's own
// user is one on every platform: it would take nothing away.
func TestAWorkerUserTheServerCannotUseStopsTheBoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root's own user is no worker user to configure")
	}
	cfg := config.Default().Code
	cfg.JavaScriptWorkerUID, cfg.JavaScriptWorkerGID = os.Geteuid(), os.Getegid()
	_, closeJavaScript, err := javaScriptRuntime(cfg, slog.New(slog.DiscardHandler))
	if err == nil {
		closeJavaScript()
		t.Fatal("javaScriptRuntime() = nil error, want the boot stopped")
	}
	if !strings.Contains(err.Error(), "code.javascript_worker_uid") {
		t.Fatalf("javaScriptRuntime() = %v, want it to name the key", err)
	}
}

// The node engine is checked at boot. A server with no Node.js it can use, or
// an old one, says so and names the keys, and never runs goja instead.
func TestANodeTheEngineCannotUseStopsTheBoot(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the node engine runs on Linux only")
	}
	old := filepath.Join(t.TempDir(), "node")
	answer := `{"version":"20.11.0","permission":"--experimental-permission","libraries":[]}`
	if err := os.WriteFile(old, []byte("#!/bin/sh\necho '"+answer+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	for _, test := range []struct{ name, path, want string }{
		{"none on PATH", "", "no node on PATH"},
		{"a path with nothing there", filepath.Join(empty, "node"), "cannot be run"},
		{"one too old", old, "Node.js 20.11.0, and the engine needs " + jsworker.MinimumNode},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.path == "" {
				t.Setenv("PATH", empty)
			}
			cfg := config.Default().Code
			cfg.JavaScriptEngine, cfg.JavaScriptNodePath = config.JavaScriptEngineNode, test.path
			_, closeJavaScript, err := javaScriptRuntime(cfg, slog.New(slog.DiscardHandler))
			if err == nil {
				closeJavaScript()
				t.Fatal("javaScriptRuntime() = nil error, want the boot stopped")
			}
			for _, want := range []string{test.want, "code.javascript_engine", "code.javascript_node_path"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("javaScriptRuntime() = %v, want it to say %q", err, want)
				}
			}
		})
	}
}
