//go:build unix

package runcode_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runcode"
)

// standIn is a go command that is a shell script, whose $OUT is a directory of the test.
func standIn(t *testing.T, script string) (compiler *runcode.ToolchainCompiler, out string) {
	t.Helper()
	out = t.TempDir()
	binary := filepath.Join(out, "go")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nOUT='"+out+"'\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return &runcode.ToolchainCompiler{GoBinary: binary, Timeout: time.Minute}, out
}

// The go command starts the compiler as a process of its own, and a body can keep that
// busy, or have it take gigabytes, long after the run was cancelled.
func TestAnEndedBuildLeavesNoCompilerBehind(t *testing.T) {
	compiler, out := standIn(t, "sleep 60 &\necho $! > \"$OUT/started\"\nmv \"$OUT/started\" \"$OUT/child\"\nwait\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		_, err := compiler.Compile(ctx, "return items, nil")
		ended <- err
	}()
	var child int
	for deadline := time.Now().Add(20 * time.Second); child == 0; time.Sleep(5 * time.Millisecond) {
		if text, err := os.ReadFile(filepath.Join(out, "child")); err == nil {
			child, _ = strconv.Atoi(strings.TrimSpace(string(text)))
		}
		if time.Now().After(deadline) {
			t.Fatal("the build did not start")
		}
	}
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	cancel()
	if err := <-ended; err == nil {
		t.Error("a cancelled build has no error")
	}
	for deadline := time.Now().Add(5 * time.Second); alive(child); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d, which the build started, goes on after it", child)
		}
	}
}

// alive reports whether a process runs. One that is over and that nobody has asked about
// yet, as in a container without an init, still has its number.
func alive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	return err != nil || !strings.Contains(string(stat), ") Z ")
}

func TestABuildDoesNotGetTheServersSecrets(t *testing.T) {
	t.Setenv("KILASFLOW_ENCRYPTION_KEY", "the-key")
	t.Setenv("DATABASE_URL", "postgres://secret")
	compiler, out := standIn(t, "env > \"$OUT/env\"\nexit 1\n")
	if _, err := compiler.Compile(context.Background(), "return items, nil"); err == nil {
		t.Error("a build that failed has no error")
	}
	environ, err := os.ReadFile(filepath.Join(out, "env"))
	if err != nil {
		t.Fatal(err)
	}
	if text := string(environ); strings.Contains(text, "the-key") || strings.Contains(text, "secret") || !strings.Contains(text, "GOPROXY=off") || !strings.Contains(text, "PATH=") {
		t.Errorf("the build's environment is\n%s", text)
	}
}
