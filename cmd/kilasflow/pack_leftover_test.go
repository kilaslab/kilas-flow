package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
