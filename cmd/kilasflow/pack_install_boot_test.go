package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/wasmtest"
	sdk "github.com/kilaslab/kilas-flow/pkg/sdk"
)

// packServer is the built binary with a working directory of its own: the
// command and the server it is run for read the same configuration there.
type packServer struct {
	t      *testing.T
	binary string
	dir    string
	port   int
}

func (s *packServer) command(ctx context.Context, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, s.binary, args...)
	command.Dir = s.dir
	command.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + s.dir, "TMPDIR=" + os.TempDir(),
		"KILASFLOW_SERVER_HOST=127.0.0.1", fmt.Sprintf("KILASFLOW_SERVER_PORT=%d", s.port),
		"KILASFLOW_DATABASE_DSN=" + filepath.Join(s.dir, "kilasflow.db"),
		"KILASFLOW_AUTH_ENABLED=false",
	}

	return command
}

// cli runs one CLI command and fails unless it exits as wanted.
func (s *packServer) cli(wantExit int, args ...string) string {
	s.t.Helper()
	command := s.command(s.t.Context(), args...)
	output, _ := command.CombinedOutput()
	if code := command.ProcessState.ExitCode(); code != wantExit {
		s.t.Fatalf("kilasflow %v: exit %d, want %d\n%s", args, code, wantExit, output)
	}

	return string(output)
}

// catalogue boots the server, reads the node types it lists, and stops it.
func (s *packServer) catalogue() map[string]string {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 90*time.Second)
	defer cancel()
	var log bytes.Buffer
	command := s.command(ctx, "serve")
	command.Stdout, command.Stderr = &log, &log
	if err := command.Start(); err != nil {
		s.t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = command.Wait()
		close(exited)
	}()
	defer func() {
		_ = command.Process.Signal(os.Interrupt)
		select {
		case <-exited:
		case <-time.After(20 * time.Second):
			_ = command.Process.Kill()
			<-exited
		}
	}()

	for {
		response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/v1/node-types", s.port))
		if err == nil {
			body, _ := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				var listed []struct {
					Type   string `json:"type"`
					Source string `json:"source"`
				}
				if err := json.Unmarshal(body, &listed); err != nil || len(listed) == 0 {
					s.t.Fatalf("read the catalogue: %v: %.200s", err, body)
				}
				sources := map[string]string{}
				for _, entry := range listed {
					sources[entry.Type] = entry.Source
				}

				return sources
			}
		}
		select {
		case <-exited:
			s.t.Fatalf("the server stopped while it was starting:\n%s", log.String())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// The whole path in the real binary: what `pack install` puts in packs.dir is
// what the next start serves, and what `pack uninstall` takes out is gone after
// the one that follows.
func TestAnInstalledPackIsServedAfterARestartAndGoneAfterAnUninstall(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts the binary")
	}
	dir := t.TempDir()
	server := &packServer{t: t, binary: filepath.Join(dir, "kilasflow"), dir: filepath.Join(dir, "work")}
	if err := os.Mkdir(server.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-o", server.binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build the binary: %v\n%s", err, output)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server.port = listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	write := func(name string, content []byte) {
		t.Helper()
		path := filepath.Join(server.dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("config.yaml", []byte("packs:\n  dir: ./packs\n"))

	request := nodepack.Scaffold(nodepack.ScaffoldOptions{Type: "pack.acme", CredentialType: "httpHeaderAuth"})
	if err := nodepack.WritePackDir(filepath.Join(server.dir, "src", "acme"), request); err != nil {
		t.Fatal(err)
	}
	module := wasmtest.MinimalModule(`[{"json":{"n":7}}]`)
	manifest, err := json.Marshal(map[string]any{
		"type": "pack.code", "version": 1, "displayName": "Code", "category": "Transform", "parameters": []any{},
		"module": map[string]any{"file": "code.wasm", "sha256": nodepack.Checksum(module), "abi": sdk.ABIVersion},
	})
	if err != nil {
		t.Fatal(err)
	}
	write("src/code/pack.json", manifest)
	write("src/code/code.wasm", module)

	server.cli(0, "pack", "install", "src/acme", "--yes")
	server.cli(2, "pack", "install", "src/code", "--yes")
	server.cli(0, "pack", "install", "src/code", "--sha256", nodepack.Checksum(manifest), "--yes")
	// A pack that would stop the start is refused, and the start proves it.
	server.cli(1, "pack", "install", "src/acme", "--name", "twin", "--yes")
	if listing := server.cli(0, "pack", "list", "--json"); !strings.Contains(listing, `"loads":true`) {
		t.Fatalf("pack list = %s", listing)
	}
	served := server.catalogue()
	if served["pack.acme"] != "pack" || served["pack.code"] != "pack" {
		t.Fatalf("the server lists pack.acme from %q and pack.code from %q, want both from a pack", served["pack.acme"], served["pack.code"])
	}

	server.cli(3, "pack", "uninstall", "acme")
	server.cli(0, "pack", "uninstall", "acme", "--yes")
	served = server.catalogue()
	if _, still := served["pack.acme"]; still || served["pack.code"] != "pack" {
		t.Fatalf("after the uninstall the server lists pack.acme = %v, pack.code from %q; want the second alone", still, served["pack.code"])
	}
}
