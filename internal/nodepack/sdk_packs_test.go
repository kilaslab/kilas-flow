package nodepack_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/runcode"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/wasmpack"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	sdk "github.com/kilaslab/kilas-flow/pkg/sdk"
)

// sdkPack is one pack written against pkg/sdk: where its source is, and the
// manifest it is installed with.
type sdkPack struct {
	source   string
	manifest map[string]any
}

// installSDKPack builds a pack the way its author does, seals its manifest and
// puts both in dir, the server's packs directory.
func installSDKPack(t *testing.T, dir, name string, pack sdkPack) {
	t.Helper()
	packDir := filepath.Join(dir, name)
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	file := name + ".wasm"
	build := exec.Command("go", "build", "-o", filepath.Join(packDir, file), ".")
	build.Dir = pack.source
	build.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building %s failed: %v\n%s", pack.source, err, output)
	}
	module, err := os.ReadFile(filepath.Join(packDir, file))
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", file, err)
	}
	declared := pack.manifest["module"].(map[string]any)
	declared["file"], declared["sha256"], declared["abi"] = file, sha256Hex(module), sdk.ABIVersion
	encoded, err := json.Marshal(pack.manifest)
	if err != nil {
		t.Fatalf("Marshal(manifest) error = %v", err)
	}
	writePack(t, dir, name, encoded)
}

// payloads is the store a runtime threads through a run.
type payloads map[string][]byte

func (store payloads) Put(name, mediaType string, body io.Reader) (workflow.BinaryRef, error) {
	contents, err := io.ReadAll(body)
	if err != nil {
		return workflow.BinaryRef{}, err
	}
	id := "stored-" + name
	store[id] = contents
	return workflow.BinaryRef{ID: id, FileName: name, MediaType: mediaType, Size: int64(len(contents))}, nil
}

func (store payloads) Get(id string) (io.ReadCloser, workflow.BinaryRef, error) {
	contents, found := store[id]
	if !found {
		return nil, workflow.BinaryRef{}, errors.New("no such payload")
	}
	return io.NopCloser(bytes.NewReader(contents)), workflow.BinaryRef{ID: id, Size: int64(len(contents))}, nil
}

// headerCredential is the one credential the fetch example is attached to.
type headerCredential struct{}

func (headerCredential) ResolveCredential(context.Context, string) (engine.Credential, error) {
	return engine.Credential{
		ID: "cred_header", Name: "API", Type: "httpHeaderAuth",
		Fields: map[string]string{"name": "Authorization", "value": "Bearer s3cret"},
	}, nil
}

// A pack an author builds with pkg/sdk runs: built for wasip1, loaded by the
// real loader, run by the real executor, its items come out of the node. The
// document on standard output is the SDK's on one side and the executor's on
// the other, so nothing short of a module built from the SDK proves that the
// two agree.
//
// It is one test with one packs directory because translating a Go module is
// what costs time here: each of the three is built and translated once.
func TestPacksBuiltWithTheSDKRun(t *testing.T) {
	if testing.Short() {
		t.Skip("builds three wasip1 modules")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no Go toolchain reachable; the packs cannot be built here")
	}

	template, err := os.ReadFile(filepath.Join(fetchExampleDir, nodepack.ManifestName))
	if err != nil {
		t.Fatalf("ReadFile(pack.json) error = %v", err)
	}
	var fetchManifest map[string]any
	if err := json.Unmarshal(template, &fetchManifest); err != nil {
		t.Fatalf("Unmarshal(pack.json) error = %v", err)
	}
	const examples = "../../pkg/sdk/example"
	packs := map[string]sdkPack{
		"echo": {source: filepath.Join(examples, "echo"), manifest: map[string]any{
			"type": "example.echo", "version": 1, "displayName": "Echo", "category": "Transform",
			"module": map[string]any{"mode": "batch"},
		}},
		"fetch": {source: filepath.Join(examples, "fetch"), manifest: fetchManifest},
		"ports": {source: "testdata/ports", manifest: map[string]any{
			"type": "example.ports", "version": 1, "displayName": "Ports", "category": "Transform",
			"module": map[string]any{
				"outputs":      []any{map[string]any{"name": "main"}, map[string]any{"name": "rest"}},
				"capabilities": []any{"binary.read", "binary.write"},
			},
		}},
	}
	shipped, err := os.ReadDir(examples)
	if err != nil {
		t.Fatalf("ReadDir(%s) error = %v", examples, err)
	}
	for _, example := range shipped {
		if _, covered := packs[example.Name()]; !covered {
			t.Errorf("the SDK example %q is not run by this test", example.Name())
		}
	}

	api := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(writer, request.URL.Path+" "+request.Header.Get("Authorization"))
	}))
	defer api.Close()
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{strings.TrimPrefix(api.URL, "http://")}

	dir := t.TempDir()
	for name, pack := range packs {
		installSDKPack(t, dir, name, pack)
	}
	translations := runcode.NewModuleCache()
	defer func() { _ = translations.Close(context.Background()) }()
	modules, definitions, executors := wasmpack.NewRegistry(translations), node.NewRegistry(), engine.NewRegistry()
	if err := executors.Register(wasmpack.ExecutorID, wasmpack.NewExecutor(modules, definitions, wasmpack.HostDeps{
		Policy: policy, Modules: translations,
	})); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := nodepack.LoadDir(nodepack.DirDeps{Definitions: definitions, Executors: executors, Modules: modules}, dir); err != nil {
		t.Fatalf("LoadDir() error = %v", err)
	}

	// A batch pack is called once with every item, also when the node goes on
	// after an error; any other is called item by item then.
	for packType, whole := range map[string]bool{"example.echo": true, "example.fetch": false} {
		if definition, _ := definitions.Get(packType, workflow.V(1)); definition.WholeBatch != whole {
			t.Errorf("%s WholeBatch = %t, want %t", packType, definition.WholeBatch, whole)
		}
	}

	store := payloads{"bin_1": []byte("hello")}
	file := workflow.BinaryRef{ID: "bin_1", FileName: "a.txt", MediaType: "text/plain", Size: 5}
	upper := workflow.BinaryRef{ID: "stored-upper-a.txt", FileName: "upper-a.txt", MediaType: "text/plain", Size: 5}
	// plain is an item without a payload, which is most of what a node puts out.
	plain := func(fields map[string]any) workflow.Item { return workflow.Item{JSON: fields} }

	perItem := map[string]any{"mode": "expression", "value": "{{ $json.url }}"}

	for _, test := range []struct {
		name string
		node workflow.IRNode
		in   []workflow.Item
		want [][]workflow.Item
		fail string
	}{
		{
			name: "Main puts its items on the one port",
			node: workflow.IRNode{Type: "example.echo"},
			in:   []workflow.Item{plain(map[string]any{"name": "ada"}), plain(map[string]any{"name": "budi"})},
			want: [][]workflow.Item{{
				plain(map[string]any{"name": "ada", "greeting": "hello, ada"}),
				plain(map[string]any{"name": "budi", "greeting": "hello, budi"}),
			}},
		},
		{
			name: "Main with nothing to put out is an empty port",
			node: workflow.IRNode{Type: "example.echo"},
			want: [][]workflow.Item{{}},
		},
		{
			name: "an error the pack returns is the node's error",
			node: workflow.IRNode{Type: "example.echo"},
			in:   []workflow.Item{plain(map[string]any{})},
			fail: `node "Node": item is missing its name`,
		},
		{
			name: "MainCall puts its items on the one port",
			node: workflow.IRNode{
				Type:        "example.fetch",
				Parameters:  map[string]any{"url": perItem, "credential": "httpHeaderAuth"},
				Credentials: map[string]string{"httpHeaderAuth": "cred_header"},
			},
			in: []workflow.Item{plain(map[string]any{"url": api.URL + "/a"}), plain(map[string]any{"url": api.URL + "/b"})},
			want: [][]workflow.Item{{
				plain(map[string]any{"status": float64(200), "body": "/a Bearer s3cret", "truncated": false}),
				plain(map[string]any{"status": float64(200), "body": "/b Bearer s3cret", "truncated": false}),
			}},
		},
		{
			name: "MainPorts puts every item on its own port, payloads included",
			node: workflow.IRNode{Type: "example.ports"},
			in: []workflow.Item{
				plain(map[string]any{"port": "rest", "n": 1}),
				{JSON: map[string]any{"port": "main"}, Binary: map[string]workflow.BinaryRef{"data": file}},
				plain(map[string]any{"port": "rest", "n": 2}),
			},
			want: [][]workflow.Item{
				{{JSON: map[string]any{"port": "main"}, Binary: map[string]workflow.BinaryRef{"data": file, "upper": upper}}},
				{plain(map[string]any{"port": "rest", "n": float64(1)}), plain(map[string]any{"port": "rest", "n": float64(2)})},
			},
		},
		{
			name: "MainPorts with nothing to put out is empty ports",
			node: workflow.IRNode{Type: "example.ports"},
			in:   []workflow.Item{plain(map[string]any{"port": "neither"})},
			want: [][]workflow.Item{{}, {}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			definition, found := definitions.Get(test.node.Type, workflow.V(1))
			if !found {
				t.Fatalf("%s did not register", test.node.Type)
			}
			executor, found := executors.Lookup(definition.ExecutorID)
			if !found {
				t.Fatalf("the pack executor %q is not installed", definition.ExecutorID)
			}
			ir := test.node
			ir.Name, ir.TypeVersion = "Node", workflow.V(1)
			output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": test.in},
				engine.Request{Binaries: store, Credentials: headerCredential{}})
			if test.fail != "" {
				if err == nil || err.Error() != test.fail {
					t.Fatalf("Execute() error = %v, want %q", err, test.fail)
				}
				return
			}
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if !slices.EqualFunc(output, test.want, func(got, want []workflow.Item) bool {
				return len(got) == len(want) && (len(got) == 0 || reflect.DeepEqual(got, want))
			}) {
				t.Errorf("output = %+v, want %+v", output, test.want)
			}
		})
	}
	if got := string(store[upper.ID]); got != "HELLO" {
		t.Errorf("the pack stored %q, want the payload it read in capitals", got)
	}
}
