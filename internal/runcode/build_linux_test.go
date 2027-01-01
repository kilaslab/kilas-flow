//go:build linux

package runcode_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestABuildIsHeldToSomeMemory(t *testing.T) {
	compiler, out := standIn(t, "sleep 0.3\nsh -c 'ulimit -d' > \"$OUT/limit\"\nexit 1\n")
	_, _ = compiler.Compile(context.Background(), "return items, nil")
	text, err := os.ReadFile(filepath.Join(out, "limit"))
	if err != nil {
		t.Fatal(err)
	}
	if kilobytes, err := strconv.Atoi(strings.TrimSpace(string(text))); err != nil || kilobytes > 2<<20 {
		t.Errorf("a program that the build starts may take %q kB", text)
	}
}
