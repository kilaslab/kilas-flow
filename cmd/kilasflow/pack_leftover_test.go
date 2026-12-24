package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/nodepack"
)

// A server that starts after a replace died halfway runs without that pack, so
// its log names the pack and what puts it back. A packs directory with nothing
// left in it, and none at all, log nothing.
func TestBootNamesAPackAnInterruptedReplaceLeftAside(t *testing.T) {
	dir := t.TempDir()
	logged := func(dir string) string {
		var out bytes.Buffer
		warnInterruptedPackReplaces(slog.New(slog.NewTextHandler(&out, nil)), dir)
		return out.String()
	}
	for _, quiet := range []string{"", dir, filepath.Join(dir, "absent")} {
		if got := logged(quiet); got != "" {
			t.Errorf("%q logged %q, want nothing", quiet, got)
		}
	}
	for _, name := range []string{".kilasflow-pack-previous-1/acme", ".kilasflow-pack-previous-2/beta", "beta"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	lines := strings.Split(strings.TrimSpace(logged(dir)), "\n")
	if len(lines) != 2 {
		t.Fatalf("logged %q, want one line a pack", lines)
	}
	if !strings.Contains(lines[0], "level=WARN") || !strings.Contains(lines[0], "pack=acme installed=false") || !strings.Contains(lines[0], "not installed") {
		t.Errorf("logged %q, want acme named as missing", lines[0])
	}
	if !strings.Contains(lines[1], "pack=beta installed=true") {
		t.Errorf("logged %q, want beta named as installed", lines[1])
	}
}

// A pack that loads and cannot work does not stop the server that has it: its
// log names the pack, the place and what is wrong, once a line. A directory of
// good packs, an empty one and none at all log nothing.
func TestBootNamesWhatInAPackCannotWork(t *testing.T) {
	dir := t.TempDir()
	logged := func(dir string) string {
		var out bytes.Buffer
		warnBrokenPackReferences(slog.New(slog.NewTextHandler(&out, nil)), dir)
		return out.String()
	}
	install := func(name, shape, credentialType string) {
		manifest := []byte(`{"type": "pack.` + name + `", "version": 1, "displayName": "T", "category": "Triggers", "credentialType": "` + credentialType + `",
			"trigger": {"events": ["message"], "catchAll": "other", "eventPath": "event", "shape": "` + shape + `",
				"webhook": {"name": "default", "staticPath": "` + name + `", "method": "POST"}}}`)
		pack := filepath.Join(dir, name)
		if err := os.MkdirAll(pack, 0o755); err != nil {
			t.Fatal(err)
		}
		for file, content := range map[string][]byte{nodepack.ManifestName: manifest, nodepack.ChecksumName: []byte(nodepack.Checksum(manifest))} {
			if err := os.WriteFile(filepath.Join(pack, file), content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	install("good", "bodyAsItem", "httpHeaderAuth")
	for _, quiet := range []string{"", dir, filepath.Join(dir, "absent")} {
		if got := logged(quiet); got != "" {
			t.Errorf("%q logged %q, want nothing", quiet, got)
		}
	}
	install("wrong", "bodyasitem", "nobodysApi")
	lines := strings.Split(strings.TrimSpace(logged(dir)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "level=WARN") || !strings.Contains(lines[0], "nobodysApi") ||
		!strings.Contains(lines[1], "bodyasitem") || !strings.Contains(lines[1], "pack=wrong field=$.trigger.shape") {
		t.Errorf("logged %q, want the credential type and the shape of the wrong pack", lines)
	}
}
