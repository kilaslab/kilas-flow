//go:build linux

package jsworker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// nodeProbeRunner takes the place of node/runner.js in a worker started the
// same way. It is where code that got all the way out of its VM would be, with
// Node's require in hand, and it tries what the server must be safe from.
const nodeProbeRunner = `(function (sources, confinement, require) {
  const fs = require('fs'), net = require('net'), dgram = require('dgram'), child = require('child_process');
  const write = (message, blob) => {
    const header = Buffer.from(JSON.stringify(message)), data = Buffer.from(blob), prefix = Buffer.alloc(8);
    prefix.writeUInt32BE(header.length, 0); prefix.writeUInt32BE(data.length, 4);
    fs.writeSync(1, Buffer.concat([prefix, header, data]));
  };
  const take = (size) => { const out = Buffer.alloc(size); for (let at = 0; at < size;) at += fs.readSync(0, out, at, size - at, null); return out; };
  const read = () => { const prefix = take(8); const header = JSON.parse(take(prefix.readUInt32BE(0))); return { header, blob: take(prefix.readUInt32BE(4)).toString() }; };
  write({ type: 'ready', index: 0, confinement }, '');
  const { header, blob } = read();
  const target = JSON.parse(blob)[0].json;
  const found = { env: Object.keys(process.env).join(), uid: String(process.getuid()) };
  const attempt = (name, act) => { try { const got = act(); found[name] = got === undefined ? 'ok' : String(got); } catch (error) { found[name] = 'refused: ' + (error.code || error.message); } };
  attempt('read', () => { fs.readFileSync(target.file); });
  attempt('list', () => { fs.readdirSync(target.dir); });
  attempt('create', () => { fs.writeFileSync(target.dir + '/planted', 'x'); });
  attempt('remove', () => { fs.unlinkSync(target.file); });
  attempt('mode', () => { fs.chmodSync(target.file, 0o600); });
  attempt('times', () => { fs.utimesSync(target.file, 1, 1); });
  attempt('passwd', () => { fs.readFileSync('/etc/passwd'); });
  attempt('serverEnviron', () => { fs.readFileSync('/proc/' + target.server + '/environ'); });
  attempt('ownEnviron', () => { fs.readFileSync('/proc/self/environ'); });
  attempt('nodeItself', () => { const fd = fs.openSync(target.node, 'r'); fs.closeSync(fd); });
  attempt('signalServer', () => { process.kill(target.server, 0); });
  attempt('signalSleeper', () => { process.kill(target.sleeper, 0); });
  const run = (file, args) => { const ran = child.spawnSync(file, args, { env: {} }); if (ran.error) throw ran.error; if (ran.status !== 0) throw new Error('exit ' + (ran.signal || ran.status)); return ran.stdout.toString().trim(); };
  attempt('shell', () => run('/bin/sh', ['-c', 'echo out']));
  attempt('execSelf', () => run('/proc/self/exe', ['--version']));
  // Node may start itself again, and what it starts is as confined.
  attempt('childReads', () => run(target.node, ['--openssl-config=/nonexistent/openssl.cnf', '-e', 'try { require("fs").readFileSync(' + JSON.stringify(target.file) + '); console.log("ok"); } catch (error) { console.log("refused: " + error.code); }']));
  attempt('addon', () => { process.dlopen({ exports: {} }, target.file); });
  const pending = [];
  const later = (name, start) => pending.push(new Promise((resolve) => {
    const settle = (text) => { found[name] ??= text; resolve(); };
    setTimeout(() => settle('refused: no answer'), 500);
    try { start(settle); } catch (error) { settle('refused: ' + (error.code || error.message)); }
  }));
  const dial = (name, options) => later(name, (settle) => {
    const socket = net.connect(options, () => settle('ok'));
    socket.on('error', (error) => settle('refused: ' + error.code));
  });
  dial('dial', { host: '127.0.0.1', port: target.port });
  dial('dialAbstract', { path: '\0' + target.abstract });
  later('datagram', (settle) => {
    const socket = dgram.createSocket('udp4');
    socket.on('error', (error) => settle('refused: ' + error.code));
    socket.send('x', target.udp, '127.0.0.1', (error) => settle(error ? 'refused: ' + error.code : 'ok'));
  });
  Promise.all(pending).then(() => {
    const output = JSON.stringify([{ json: found, binary: {}, paired: null }]);
    write({ type: 'done', nonce: header.nonce, index: 0, executed: { userTime: 0 }, outputSizes: [Buffer.byteLength(output)] }, output);
    fs.readSync(0, Buffer.alloc(1), 0, 1, null);
  });
})`

// serveNodeProbe starts a worker as Serve does, with the probe for a runner.
// In node-probe-bare mode Node's permission model is off as well, so that what
// the kernel refuses is seen by itself.
func serveNodeProbe(mode string) int {
	nodeRunner = nodeProbeRunner
	if mode == "node-probe-bare" {
		probedBare = true
	}
	return Serve(os.Stdin, os.Stdout)
}

func newNodePool(t *testing.T, options Options) *testPool {
	t.Helper()
	options.Node = needsNode(t)
	return newTestPool(t, options)
}

// Code that left its VM, and holds everything Node has, still reaches no file,
// no network and no other process: the kernel refuses it, with Node's own
// permission model and without.
func TestTheNodeProcessKeepsInCodeThatLeftItsVM(t *testing.T) {
	node := needsNode(t)
	data := t.TempDir()
	secret := filepath.Join(data, "kilasflow.db")
	if err := os.WriteFile(secret, []byte("the server's data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(data, 0o777); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	datagrams, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer datagrams.Close()
	name := "kilasflow-node-probe-" + strconv.Itoa(os.Getpid())
	abstract, err := net.Listen("unix", "@"+name)
	if err != nil {
		t.Fatal(err)
	}
	defer abstract.Close()
	sleeper := exec.Command(os.Args[0])
	sleeper.Env = []string{markerVariable + "=1", testModeVariable + "=sleep"}
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sleeper.Process.Kill()
		_ = sleeper.Wait()
	})
	target := items("target")
	target[0].JSON = map[string]any{
		"file": secret, "dir": data, "node": node.Path, "server": os.Getpid(), "sleeper": sleeper.Process.Pid, "abstract": name,
		"port": listener.Addr().(*net.TCPAddr).Port, "udp": datagrams.LocalAddr().(*net.UDPAddr).Port,
	}

	for _, mode := range []string{"node-probe", "node-probe-bare"} {
		t.Run(mode, func(t *testing.T) {
			pool := newNodePool(t, Options{})
			pool.mode.Store(mode)
			result, err := pool.Run(context.Background(), jsrun.Task{Source: "return items", Items: target})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			got := result.Items[0].JSON
			t.Logf("probe: %v", got)
			for _, name := range []string{"read", "list", "create", "remove", "passwd", "serverEnviron", "ownEnviron", "signalServer", "signalSleeper",
				"shell", "execSelf", "childReads", "addon", "dial", "dialAbstract", "datagram"} {
				outcome, _ := got[name].(string)
				if name == "execSelf" && mode == "node-probe-bare" {
					// Node may run itself; childReads is what that is worth.
					continue
				}
				if !strings.HasPrefix(outcome, "refused: ") {
					t.Errorf("%s: %q, want it refused", name, outcome)
				}
			}
			// Landlock has no right for a file's mode or times, so these two
			// rest on Node's permission model.
			for _, name := range []string{"mode", "times"} {
				if outcome, _ := got[name].(string); mode == "node-probe" && !strings.HasPrefix(outcome, "refused: ") {
					t.Errorf("%s: %q, want it refused", name, outcome)
				}
			}
			if env := fmt.Sprint(got["env"]); strings.Contains(env, "KILASFLOW") || strings.Contains(env, "PATH") || strings.Contains(env, "GO") {
				t.Errorf("environment = %q, want nothing of the server's", env)
			}
			if contents, err := os.ReadFile(secret); err != nil || string(contents) != "the server's data" {
				t.Errorf("the server's file after the probe: %q, %v", contents, err)
			}
		})
	}
	_ = datagrams.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if size, _, err := datagrams.ReadFrom(make([]byte, 16)); err == nil {
		t.Errorf("%d bytes reached the server from the worker", size)
	}
}

// The usual ways out of a node:vm context lead to Node's own realm. From here
// they lead to nothing: no code runs from a string there, and none of Node's
// globals are left.
func TestTheWaysOutOfAVMFindNothing(t *testing.T) {
	pool := newNodePool(t, Options{})
	result, err := pool.Run(context.Background(), jsrun.Task{Items: items("a"), Roots: jsrun.Roots{Helpers: &serverHelpers{}}, Source: `const found = {}
const probe = 'return [typeof process, typeof require, typeof Buffer.prototype.utf8Write, typeof fetch, typeof module, typeof global, typeof setTimeout.unref].join()'
const climb = (name, thing) => {
  try {
    const F = thing.constructor.constructor
    found[name] = F === Function ? 'this VM' : 'another realm: ' + F('return typeof process + typeof require + typeof fetch')()
  } catch (error) { found[name] = 'refused' }
}
climb('this', this)
climb('helpers', this.helpers)
climb('input', $input.all())
climb('static', $getWorkflowStaticData('global'))
climb('buffer', Buffer.from('x').buffer)
climb('digest', require('crypto').createHash('sha256').update('x').digest())
climb('url', new URL('https://example.com').searchParams)
climb('host answer', await this.helpers.httpRequest({ url: 'https://example.com', returnFullResponse: true }))
climb('host promise', this.helpers.httpRequest({ url: 'https://example.com' }))
climb('formatter', new Intl.NumberFormat('en-US').formatToParts(1))
for (const [name, fail] of Object.entries({
  crypto: () => require('crypto').createHash('nope'),
  url: () => new URL('nope'),
  intl: () => new Intl.DateTimeFormat('en-US', { timeZone: 'Nowhere/Land' }),
  buffer: () => Buffer.alloc(2).readUInt32LE(0),
  node: () => $('Nobody').first(),
  allocation: () => new ArrayBuffer(-1),
  timer: () => setTimeout('code'),
})) { try { fail(); found[name + ' error'] = 'did not throw' } catch (error) { climb(name + ' error', error) } }
try { await eval("import('fs')") } catch (error) { climb('import', error) }
let depth = 0
const dive = () => { depth++; try { dive() } catch (error) { climb('overflow', error); throw error } finally { try { new URL('https://example.com/' + depth).href } catch (error) { climb('overflow in the host', error) } } }
try { dive() } catch {}
Error.prepareStackTrace = (error, frames) => frames
climb('frames', new Error('x').stack)
found.main = typeof globalThis.process + typeof globalThis.kilasflowEnter
return [{ json: found }]`})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for name, outcome := range result.Items[0].JSON {
		if text := fmt.Sprint(outcome); text != "this VM" && text != "refused" && !(name == "main" && text == "undefinedundefined") {
			t.Errorf("%s: %s", name, text)
		}
	}
	if len(result.Items[0].JSON) < 20 {
		t.Errorf("only %d ways tried: %v", len(result.Items[0].JSON), result.Items[0].JSON)
	}
	t.Logf("%v", result.Items[0].JSON)
}

// surfaceSource lists everything code can reach by its path, and what belongs
// to a realm that is not the VM's.
const surfaceSource = `const names = Object.getOwnPropertyNames, symbols = Object.getOwnPropertySymbols, own = Object.getOwnPropertyDescriptor, parent = Object.getPrototypeOf
const seen = new Map(), queue = [], paths = [], foreign = []
const isObject = (value) => value !== null && (typeof value === 'object' || typeof value === 'function')
const visit = (value, path) => { if (isObject(value) && !seen.has(value)) { seen.set(value, path); queue.push([value, path]) } }
seen.set(globalThis, '')
for (const name of names(globalThis).sort()) { const held = own(globalThis, name); paths.push(name); if ('value' in held && name !== '$secrets' && name !== '$node') visit(held.value, name) }
const samples = {
  arrayIterator: [][Symbol.iterator](), mapIterator: new Map().entries(), setIterator: new Set().values(), stringIterator: ''[Symbol.iterator](),
  matches: ''.matchAll(/a/g), generator: (function* () {})(), asyncFunction: async function () {}, error: new Error('x'), pattern: /a/, match: /a/.exec('a'),
  buffer: Buffer.from('x'), url: new URL('https://a.example/?b=1'), params: new URLSearchParams('a=1'), entries: new URLSearchParams('a=1').entries(),
  hash: require('crypto').createHash('sha256'), timer: setTimeout(() => {}, 1), number: new Intl.NumberFormat('en-US'), input: $input, items,
}
for (const name in samples) visit(samples[name], '~' + name)
const roots = new Set([Object.prototype, null])
while (queue.length > 0) {
  const [object, path] = queue.shift()
  let top = object
  while (parent(top) !== null) top = parent(top)
  if (top !== Object.prototype && parent(object) !== null) foreign.push(path)
  const above = parent(object)
  if (above) visit(above, path + '.__proto')
  for (const key of [...names(object), ...symbols(object)]) {
    const held = own(object, key), name = typeof key === 'symbol' ? '@@' + String(key).slice(7, -1) : key
    if (/^\d+$/.test(name)) continue
    if (typeof object === 'function' && ['length', 'name', 'prototype', 'arguments', 'caller', 'callee'].includes(name) && !['prototype'].includes(name)) continue
    paths.push(path + '.' + name)
    for (const value of [held.value, held.get, held.set]) if (isObject(value)) visit(value, path + '.' + name)
  }
}
return [{ json: { paths, foreign } }]`

// What a script can see is the same on both engines, but for what is listed
// here; and nothing it can walk to is an object of Node's own realm.
func TestAScriptSeesTheSameSurfaceOnBothEngines(t *testing.T) {
	needsNode(t)
	if onNode {
		t.Skip("it compares the two itself")
	}
	surface := func(pool *testPool) (paths, foreign []string) {
		result, err := pool.Run(context.Background(), jsrun.Task{Source: surfaceSource, Items: items("a")})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		encoded, _ := json.Marshal(result.Items[0].JSON)
		var walked struct{ Paths, Foreign []string }
		if err := json.Unmarshal(encoded, &walked); err != nil {
			t.Fatal(err)
		}
		return walked.Paths, walked.Foreign
	}
	goja, _ := surface(newTestPool(t, Options{}))
	node, foreign := surface(newNodePool(t, Options{}))
	if len(foreign) > 0 {
		t.Errorf("code can reach objects of Node's own realm: %v", foreign)
	}
	known := func(path string) bool {
		for _, prefix := range []string{
			// goja's own, and what of goja_nodejs shows.
			"GoError", "Buffer.@@api", "BigInt.prototype.length", "BigInt.prototype.name",
			// Newer than Node 22.
			"Symbol.dispose", "Symbol.asyncDispose",
			"Error.isError", "Uint8Array.prototype.setFromBase64", "Uint8Array.prototype.setFromHex", "Uint8Array.prototype.toBase64", "Uint8Array.prototype.toHex",
			// V8's, and either a constant of the language or needed for a stack.
			"Error.stackTraceLimit", "Error.prepareStackTrace", "Symbol.asyncIterator", "Array.prototype.@@Symbol.unscopables",
			// The scripts are the same; what a function is made with is not.
			"~",
		} {
			if strings.HasPrefix(path, prefix) {
				return true
			}
		}
		return strings.HasSuffix(path, ".prototype") || strings.HasSuffix(path, ".prototype.constructor")
	}
	for _, path := range goja {
		if !slices.Contains(node, path) && !known(path) {
			t.Errorf("only goja has %s", path)
		}
	}
	for _, path := range node {
		if !slices.Contains(goja, path) && !known(path) {
			t.Errorf("only node has %s", path)
		}
	}
	if len(goja) < 1000 {
		t.Errorf("the walk found only %d paths", len(goja))
	}
}

// A partner with a reason is an item of a loop's round before: .item reads it, and $node
// goes by position. What a loop remembers comes with its items.
func TestCodeReadsTheRoundBeforeOnBothEngines(t *testing.T) {
	roots := webhookRoots()
	roots.Pair = func(string, int) (int, string) { return 1, "of the round before" }
	node := roots.Node
	roots.Node = func(name string) (jsrun.NodeView, bool) {
		view, found := node(name)
		view.Context = map[string]any{"noItemsLeft": true}
		return view, found
	}
	source := "return [{ json: { read: [$('Webhook').item.json.from, $node['Webhook'].json.from, $node['Webhook'].context.noItemsLeft].join() } }]"
	for engine, pool := range map[string]*testPool{"goja": newTestPool(t, Options{}), "Node.js": newNodePool(t, Options{})} {
		result, err := pool.Run(t.Context(), jsrun.Task{Items: items("a"), Roots: roots, Source: source})
		if err != nil || result.Items[0].JSON["read"] != "hook-b,hook-a,true" {
			t.Errorf("%s: read %+v, %v", engine, result.Items, err)
		}
	}
}

// Memory runs out in V8's heap, in bytes outside it, and in one allocation
// too big for either. Each is the same named limit, and the next job runs.
func TestANodeWorkerIsHeldToItsMemory(t *testing.T) {
	pool := newNodePool(t, Options{HeapCeiling: 96 << 20, MaxConcurrent: 1})
	for name, source := range map[string]string{
		"objects":    "const hoard = []\nwhile (true) hoard.push({ a: Math.random(), b: [1, 2, 3] })",
		"bytes":      "const hoard = []\nwhile (true) hoard.push(new Uint8Array(4 << 20).fill(1))",
		"untouched":  "const hoard = []\nwhile (true) hoard.push(new Uint8Array(32 << 20))",
		"one string": "let text = 'x'.repeat(1 << 25)\nconst parts = []\nwhile (true) parts.push((text + Math.random()).split(''))",
	} {
		_, err := pool.Run(context.Background(), jsrun.Task{Source: source, Items: items("a")})
		if !errors.Is(err, jsrun.ErrMemoryLimit) || !strings.Contains(err.Error(), "96 MiB ceiling") {
			t.Errorf("%s: Run() error = %v, want the memory limit", name, err)
		}
		if result, err := pool.Run(context.Background(), jsrun.Task{Source: "return items", Items: items("a")}); err != nil || len(result.Items) != 1 {
			t.Errorf("after %s: Run() = %v, %v", name, result.Items, err)
		}
	}
}

// Many jobs on one worker do not add up: each VM is let go of.
func TestVMsAreLetGoOf(t *testing.T) {
	pool := newNodePool(t, Options{HeapCeiling: 96 << 20, MaxConcurrent: 1})
	for range 400 {
		_, err := pool.Run(context.Background(), jsrun.Task{Source: "globalThis.kept = new Array(100000).fill($json.name)\nPromise.reject(new Error('late'))\nreturn items", Items: items("a")})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	}
	// Kept, it would be 320 MB, and each 144 MB costs a worker.
	if starts := pool.started(); starts != 1 {
		t.Errorf("%d workers started, want one", starts)
	}
}

// What a job left behind takes nothing from the next: one that fits alone fits after
// any number of others. V8 by itself lets the garbage grow until a job finds no room.
func TestAJobHasTheMemoryOfThoseBefore(t *testing.T) {
	pool := newNodePool(t, Options{HeapCeiling: 32 << 20, MaxConcurrent: 1})
	for job := range 150 {
		_, err := pool.Run(context.Background(), jsrun.Task{Source: "globalThis.kept = Array.from({ length: 40000 }, (_, i) => ({ i, s: String(i) }))\nreturn items", Items: items("a")})
		if err != nil {
			t.Fatalf("job %d: Run() error = %v", job, err)
		}
	}
	if starts := pool.started(); starts != 1 {
		t.Errorf("%d workers started, want one", starts)
	}
	result, err := pool.Run(context.Background(), jsrun.Task{Source: "return [{ json: { gc: typeof gc + ('gc' in globalThis) } }]", Items: items("a")})
	if err != nil || len(result.Items) != 1 || result.Items[0].JSON["gc"] != "undefinedfalse" {
		t.Errorf("a job's globals: %v, %v, want no gc", result.Items, err)
	}
}

// goja is a boundary by itself, so a goja worker runs with the layers the
// kernel grants. node:vm is none, so a node worker that would miss one does
// not start, and the server says why at boot.
func TestANodeWorkerNeverStartsPartlyConfined(t *testing.T) {
	pool := newNodePool(t, Options{})
	if len(pool.profiles) != 1 || !slices.Contains(pool.profiles[0].gives.Active, layerNetwork) || !slices.Contains(pool.profiles[0].gives.Active, layerPID) {
		t.Fatalf("profiles = %+v, want only the strongest", pool.profiles)
	}
	pool.profiles[0].apply = func(cmd *exec.Cmd) { cmd.SysProcAttr.Cloneflags |= syscall.CLONE_THREAD }
	if err := pool.Start(); err == nil || !strings.Contains(err.Error(), "namespaces") || !strings.Contains(err.Error(), "code.javascript_engine") {
		t.Fatalf("Start() = %v, want the refusal explained", err)
	}
	if _, err := pool.Run(context.Background(), jsrun.Task{Source: "return items"}); !errors.Is(err, jsrun.ErrEngineFault) {
		t.Fatalf("Run() error = %v, want it refused", err)
	}
}

// What the operator reads when the node they gave will not do.
func TestFindingNodeSaysWhatIsWrong(t *testing.T) {
	script := func(text string) string {
		path := filepath.Join(t.TempDir(), "node")
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+text+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for name, c := range map[string]struct{ path, want string }{
		"missing":    {"/nowhere/node", "/nowhere/node cannot be run"},
		"not node":   {script("echo hello"), "did not answer as Node.js 22.8 or later does"},
		"failing":    {script("echo broken >&2; exit 1"), "broken"},
		"old":        {script(`echo '{"version":"20.19.1","libraries":[],"permission":"--experimental-permission"}'`), "is Node.js 20.19.1, and the engine needs 22.8 or later"},
		"a bit old":  {script(`echo '{"version":"22.7.0","libraries":[],"permission":"--experimental-permission"}'`), "is Node.js 22.7.0"},
		"not an ELF": {script(`echo '{"version":"22.9.0","libraries":[],"permission":"--permission"}'`), "reading "},
		"no sandbox": {script(`echo '{"version":"23.0.0","libraries":[]}'`), "no permission model"},
	} {
		if _, err := FindNode(context.Background(), c.path); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: FindNode() = %v, want %q", name, err, c.want)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := FindNode(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "no node on PATH") {
		t.Errorf("FindNode() with none on PATH = %v", err)
	}
}
