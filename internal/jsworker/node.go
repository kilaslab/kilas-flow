package jsworker

import (
	"bytes"
	"context"
	"debug/elf"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// The Node.js engine: a second way to run a job, on V8, chosen by
// code.javascript_engine. The server prepares and checks a job as it does for
// goja, and a worker speaks the same protocol. What differs is what the worker
// becomes: the kilasflow binary confines itself (node_linux.go) and then
// executes the operator's node, which runs node/runner.js.
//
// goja is itself a boundary: a script has no way to a file or a socket that
// the runtime did not give it. V8 inside Node is not one, because node:vm does
// not keep code from Node's own realm. So the process has to be, and a worker
// for this engine starts only with every kernel layer in place. Nothing here
// falls back to a weaker one.

//go:embed node/runner.js
var nodeRunner string

//go:embed node/context.js
var nodeContext string

// MinimumNode is the oldest Node.js the engine runs on: the first whose
// node:vm makes a VM with a global object of its own, not a proxy for another.
const MinimumNode = "22.8"

// NodeRuntime is the operator's Node.js, as FindNode found it.
type NodeRuntime struct {
	// Path is the executable, with no symbolic link left in it, and Version
	// what it says it is.
	Path    string `json:"path"`
	Version string `json:"version"`
	// Interpreter is the dynamic loader the kernel starts it with, or empty
	// for a static executable, and Libraries the shared objects it loads.
	Interpreter string   `json:"interpreter,omitempty"`
	Libraries   []string `json:"libraries,omitempty"`
	// Permission is the flag that turns on Node's permission model, and
	// Sigusr1 whether it can be told not to open an inspector on SIGUSR1.
	Permission string `json:"permission,omitempty"`
	Sigusr1    bool   `json:"sigusr1,omitempty"`
}

// nodeProbe asks a node about itself.
const nodeProbe = `process.report.excludeNetwork = true;
const flags = process.allowedNodeEnvironmentFlags;
console.log(JSON.stringify({
  version: process.versions.node,
  libraries: process.report.getReport().sharedObjects.filter((name) => name.startsWith('/')),
  permission: ['--permission', '--experimental-permission'].find((flag) => flags.has(flag)),
  sigusr1: flags.has('--disable-sigusr1'),
}))`

// FindNode finds the Node.js to run and checks that the engine can run on it.
// An empty path is the node on PATH. The error is what the operator reads at
// boot.
func FindNode(ctx context.Context, path string) (*NodeRuntime, error) {
	if !nodeSupported {
		return nil, errors.New("the Node.js engine runs on Linux only, where a worker can be confined")
	}
	found := path
	if found == "" {
		found = "node"
	}
	found, err := exec.LookPath(found)
	if err != nil && path == "" {
		return nil, errors.New("there is no node on PATH; install Node.js or name its executable")
	}
	if err != nil {
		return nil, fmt.Errorf("%s cannot be run: %w", path, err)
	}
	if found, err = filepath.Abs(found); err == nil {
		found, err = filepath.EvalSymlinks(found)
	}
	if err != nil {
		return nil, fmt.Errorf("finding node: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, found, "--no-warnings", "-e", nodeProbe)
	cmd.Env, cmd.Dir = []string{}, "/"
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	answer, err := cmd.Output()
	node := &NodeRuntime{}
	if err != nil || json.Unmarshal(answer, node) != nil {
		return nil, fmt.Errorf("%s did not answer as Node.js %s or later does (%v): %s", found, MinimumNode, err, firstLine(stderr.String()))
	}
	if !versionAtLeast(node.Version, MinimumNode) {
		return nil, fmt.Errorf("%s is Node.js %s, and the engine needs %s or later", found, node.Version, MinimumNode)
	}
	if node.Permission == "" {
		return nil, fmt.Errorf("%s, Node.js %s, has no permission model", found, node.Version)
	}
	node.Path = found
	if node.Interpreter, err = interpreterOf(found); err != nil {
		return nil, fmt.Errorf("reading %s: %w", found, err)
	}
	return node, nil
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

// versionAtLeast compares the major and minor of two dotted versions.
func versionAtLeast(version, least string) bool {
	part := func(text string, index int) int {
		fields := strings.Split(text, ".")
		if index >= len(fields) {
			return 0
		}
		number, err := strconv.Atoi(fields[index])
		if err != nil {
			return -1
		}
		return number
	}
	if part(version, 0) != part(least, 0) {
		return part(version, 0) > part(least, 0)
	}
	return part(version, 1) >= part(least, 1)
}

// interpreterOf reads the dynamic loader an executable names, which the kernel
// executes in its place.
func interpreterOf(path string) (string, error) {
	file, err := elf.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	for _, program := range file.Progs {
		if program.Type != elf.PT_INTERP {
			continue
		}
		name := make([]byte, program.Filesz)
		if _, err := program.ReadAt(name, 0); err != nil {
			return "", err
		}
		return string(bytes.TrimRight(name, "\x00")), nil
	}
	return "", nil
}

// nodeSources is everything node/runner.js runs, as the one JSON text its
// launcher hands it.
var nodeSources = sync.OnceValues(func() ([]byte, error) {
	shared, err := jsrun.SourcesForNode()
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		jsrun.NodeSources
		Runner  string `json:"runner"`
		Context string `json:"context"`
	}{shared, nodeRunner, nodeContext})
})

// sourcesDescriptor is the descriptor a worker's node reads nodeSources from:
// the first after its standard streams.
const sourcesDescriptor = 3

// nodeBootstrap is the script node starts with. It reads the rest from the
// descriptor, so the worker needs no file of the server's.
//
// WebAssembly goes first, since the heap limit does not count its memory. A VM
// loses its own with the rest of what goja has not. V8 had a flag for it, which
// Node.js 24 no longer takes.
const nodeBootstrap = `'use strict';delete globalThis.WebAssembly;{const fs = require('fs'), parts = [];
for (;;) { const part = Buffer.allocUnsafe(1 << 20), read = fs.readSync(3, part, 0, part.length, null); if (read === 0) break; parts.push(part.subarray(0, read)); }
fs.closeSync(3);
const sources = JSON.parse(Buffer.concat(parts).toString('utf8')), confinement = JSON.parse(process.argv[1]);
new (require('vm').Script)(sources.runner, { filename: 'kilasflow:runner' }).runInThisContext()(sources, confinement, require);}`

// probedBare, set only by a test's worker, leaves Node's permission model off,
// to see what the kernel refuses by itself.
var probedBare bool

// arguments are the flags node runs with. Those that take something away:
//
//   - the permission model, with nothing granted, refuses files, child
//     processes, worker threads and native addons inside Node itself;
//   - code from strings is off in Node's own realm, where the usual way out of
//     a VM, x.constructor.constructor("…")(), leads. A VM allows it for itself;
//
// The heap limit is V8's half of the memory limit; memoryLimits is the other.
func (node *NodeRuntime) arguments(heapCeiling uint64, stackKB uint64, confined string) []string {
	permission := node.Permission
	if probedBare {
		permission = "--no-deprecation"
	}
	flags := []string{
		"node", permission, "--no-addons", "--no-warnings", "--disallow-code-generation-from-strings",
		"--disable-wasm-trap-handler",
		fmt.Sprintf("--max-old-space-size=%d", max(heapCeiling>>20, 16)),
		fmt.Sprintf("--stack-size=%d", stackKB),
		"--stack-trace-limit=50",
		// OpenSSL would stop at a configuration file it may not open, and goes
		// on without one that is not there.
		"--openssl-config=/nonexistent/openssl.cnf",
		// One script, and one helper for its collector and compiler, as a goja
		// worker has.
		"--v8-pool-size=1",
	}
	if node.Sigusr1 {
		flags = append(flags, "--disable-sigusr1")
	}
	return append(flags, "-e", nodeBootstrap, "--", confined)
}

// nodeEnvironment is a node worker's whole environment: the locale V8 formats
// in when the code names none, and the time zone settings goja's worker has.
func nodeEnvironment() []string {
	env := []string{"LC_ALL=en_US.UTF-8"}
	if zone, ok := os.LookupEnv("TZ"); ok {
		env = append(env, "TZ="+zone)
	}
	return env
}

// residentLimit is the private memory at which the pool stops a node worker:
// V8 counts its own heap against the ceiling, but not the bytes of a Buffer or
// a typed array, which live outside it. The allowance is for Node itself.
func residentLimit(heapCeiling uint64) uint64 { return heapCeiling + 192<<20 }

// dataLimit is what the kernel lets a node worker commit, for the allocation
// no watchdog is quick enough to see. It takes the place of goja's limit on
// address space, which V8 reserves far more of than it ever uses.
func dataLimit(heapCeiling uint64) uint64 { return 2*heapCeiling + 1<<30 }
