package packinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/shippedcatalogue"
	"github.com/kilaslab/kilas-flow/internal/wasmtest"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
	sdk "github.com/kilaslab/kilas-flow/pkg/sdk"
)

// fixture is a packs directory and a place to write pack sources.
type fixture struct {
	t       *testing.T
	packs   string
	sources string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	return &fixture{t: t, packs: filepath.Join(base, "packs"), sources: filepath.Join(base, "sources")}
}

func (f *fixture) target() Target { return Target{Dir: f.packs} }

func (f *fixture) write(path string, content []byte) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// source writes a pack source whose digest is approved by its own sidecar.
func (f *fixture) source(name string, manifest []byte) string {
	f.t.Helper()
	dir := filepath.Join(f.sources, name)
	f.write(filepath.Join(dir, nodepack.ManifestName), manifest)
	f.write(filepath.Join(dir, nodepack.ChecksumName), []byte(nodepack.Checksum(manifest)+"\n"))

	return dir
}

// place puts a pack directory into the packs directory by hand, the way it was
// done before there was a command.
func (f *fixture) place(name string, manifest []byte) {
	f.t.Helper()
	dir := filepath.Join(f.packs, name)
	f.write(filepath.Join(dir, nodepack.ManifestName), manifest)
	f.write(filepath.Join(dir, nodepack.ChecksumName), []byte(nodepack.Checksum(manifest)+"\n"))
}

func (f *fixture) install(options InstallOptions) (*InstallReport, error) {
	return Install(context.Background(), f.target(), options)
}

func (f *fixture) mustInstall(options InstallOptions) *InstallReport {
	f.t.Helper()
	report, err := f.install(options)
	if err != nil {
		f.t.Fatalf("Install(%+v) error = %v", options, err)
	}

	return report
}

// served is the node types a server started on the packs directory would list.
func (f *fixture) served() (*node.Registry, error) {
	packs, err := nodepack.ListPackDirs(f.packs)
	if err != nil {
		return nil, err
	}
	registry := node.NewRegistry()

	return registry, shippedcatalogue.RegisterWithPacks(context.Background(), registry, copyOfTypes(f.t), packs)
}

func (f *fixture) serves(nodeType string, version int) bool {
	f.t.Helper()
	registry, err := f.served()
	if err != nil {
		f.t.Fatalf("a server would not start on the packs directory: %v", err)
	}
	definition, found := registry.Get(nodeType, workflow.V(version))

	return found && definition.Version == workflow.V(version)
}

// tree is every file under the packs directory with its content, so "nothing
// changed" is a comparison. The lock is left out: it is empty and stays.
func (f *fixture) tree() string {
	f.t.Helper()
	var lines []string
	err := filepath.WalkDir(f.packs, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}

			return err
		}
		if entry.Name() == lockName || path == f.packs {
			return nil
		}
		line := strings.TrimPrefix(path, f.packs)
		if entry.Type().IsRegular() {
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			line += " " + nodepack.Checksum(content)
		}
		lines = append(lines, line)

		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}

	return strings.Join(lines, "\n")
}

// requestPack is a pack that only makes requests.
func requestPack(t *testing.T, nodeType string, mutate func(*nodepack.Pack)) []byte {
	t.Helper()
	pack := nodepack.Scaffold(nodepack.ScaffoldOptions{Type: nodeType, CredentialType: "httpHeaderAuth", BaseURL: "https://api.example.com/v1"})
	if mutate != nil {
		mutate(pack)
	}
	manifest, err := nodepack.Encode(pack)
	if err != nil {
		t.Fatal(err)
	}

	return manifest
}

// modulePack writes a module pack source around real WebAssembly.
func (f *fixture) modulePack(name string, module []byte, mutate func(map[string]any)) string {
	f.t.Helper()
	declared := map[string]any{
		"file": "module.wasm", "sha256": nodepack.Checksum(module), "abi": sdk.ABIVersion,
		"capabilities": []any{},
	}
	if mutate != nil {
		mutate(declared)
	}
	manifest, err := json.Marshal(map[string]any{
		"type": "pack.module", "version": 1, "displayName": "Module", "category": "Transform",
		"parameters": []any{}, "module": declared,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	dir := f.source(name, manifest)
	f.write(filepath.Join(dir, "module.wasm"), module)

	return dir
}

// callsHTTP is a module that imports the host's HTTP function.
func callsHTTP() []byte {
	return wasmtest.Build([]wasmtest.Import{{
		Module: "kilasflow_v1", Name: "http_request",
		Params:  []wasmtest.ValueType{wasmtest.I32, wasmtest.I32, wasmtest.I32, wasmtest.I32},
		Results: []wasmtest.ValueType{wasmtest.I32},
	}}, nil, 1, nil)
}

func wantKind(t *testing.T, err error, kind Kind, says string) {
	t.Helper()
	_ = refusal(t, err, kind, says)
}

// refusal is the refusal err has to be, for a test that reads more of it.
func refusal(t *testing.T, err error, kind Kind, says string) *Error {
	t.Helper()
	var refused *Error
	if !errors.As(err, &refused) {
		t.Fatalf("error = %v, want a refusal", err)
	}
	if refused.Kind != kind {
		t.Fatalf("kind = %d, want %d (%v)", refused.Kind, kind, err)
	}
	if !strings.Contains(refused.Message, says) {
		t.Fatalf("message = %q, want it to say %q", refused.Message, says)
	}

	return refused
}

func TestInstallPutsAPackWhereTheServerLoadsIt(t *testing.T) {
	f := newFixture(t)
	source := f.source("acme", requestPack(t, "pack.acme", nil))
	f.write(filepath.Join(source, "README.md"), []byte("read me"))
	f.write(filepath.Join(source, "LICENSE"), []byte("MIT"))
	f.write(filepath.Join(source, "main.go"), []byte("package main"))
	f.write(filepath.Join(source, "src", "guest.go"), []byte("package main"))

	report := f.mustInstall(InstallOptions{Source: source})

	if !f.serves("pack.acme", 1) {
		t.Fatal("a server on the packs directory does not serve the installed node type")
	}
	want := []string{"pack.json", "pack.sha256", "LICENSE", "README.md"}
	if !slices.Equal(report.Files, want) {
		t.Errorf("Files = %v, want %v", report.Files, want)
	}
	if want := []string{"main.go", "src/"}; !slices.Equal(report.Skipped, want) {
		t.Errorf("Skipped = %v, want %v", report.Skipped, want)
	}
	entries, err := os.ReadDir(filepath.Join(f.packs, "acme"))
	if err != nil || len(entries) != 4 {
		t.Fatalf("the installed directory holds %v (%v), want only the four files reported", entries, err)
	}
	if !slices.Equal(report.Pack.Hosts, []string{"https://api.example.com"}) {
		t.Errorf("Hosts = %v, want the host the manifest names", report.Pack.Hosts)
	}
	if !slices.Equal(report.Pack.CredentialTypes, []string{"httpHeaderAuth"}) || report.ApprovedBy != "pack.sha256" {
		t.Errorf("CredentialTypes = %v, ApprovedBy = %q", report.Pack.CredentialTypes, report.ApprovedBy)
	}
	if left, _ := filepath.Glob(filepath.Join(f.packs, nodepack.WorkPrefix+"*")); len(left) != 1 || filepath.Base(left[0]) != lockName {
		t.Errorf("working files left = %v, want the lock alone", left)
	}
}

func TestInstallRefusesADigestNobodyApproved(t *testing.T) {
	manifest := requestPack(t, "pack.acme", nil)
	digest := nodepack.Checksum(manifest)
	other := nodepack.Checksum([]byte("something else"))

	for name, test := range map[string]struct {
		sidecar string
		given   string
		kind    Kind
		says    string
	}{
		"no sidecar and no flag":                 {kind: KindDigestRequired, says: digest},
		"a sidecar for other bytes":              {sidecar: other, kind: KindDigestMismatch, says: digest},
		"a sidecar that is no digest":            {sidecar: "approved", kind: KindDigestMismatch, says: "no SHA-256"},
		"an empty sidecar":                       {sidecar: "\n", kind: KindDigestMismatch, says: "no SHA-256"},
		"a flag for other bytes":                 {given: other, kind: KindDigestMismatch, says: digest},
		"a flag that contradicts a good sidecar": {sidecar: digest, given: other, kind: KindDigestMismatch, says: "--sha256"},
		"a good flag beside a wrong sidecar":     {sidecar: other, given: digest, kind: KindDigestMismatch, says: "pack.sha256"},
		"a flag that is no digest":               {given: "abc", kind: KindUsage, says: "64 hexadecimal"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			dir := filepath.Join(f.sources, "acme")
			f.write(filepath.Join(dir, nodepack.ManifestName), manifest)
			if test.sidecar != "" {
				f.write(filepath.Join(dir, nodepack.ChecksumName), []byte(test.sidecar))
			}
			_, err := f.install(InstallOptions{Source: dir, SHA256: test.given})
			refused := refusal(t, err, test.kind, test.says)
			if test.kind == KindDigestRequired && refused.Digest != digest {
				t.Errorf("Digest = %q, want the computed one", refused.Digest)
			}
			if f.tree() != "" {
				t.Errorf("a refused install wrote %s", f.tree())
			}
		})
	}
}

func TestInstallTakesTheDigestFromTheFlagAndRecordsIt(t *testing.T) {
	f := newFixture(t)
	manifest := requestPack(t, "pack.acme", nil)
	dir := filepath.Join(f.sources, "acme")
	f.write(filepath.Join(dir, nodepack.ManifestName), manifest)

	report := f.mustInstall(InstallOptions{Source: dir, SHA256: strings.ToUpper(nodepack.Checksum(manifest))})
	if report.ApprovedBy != "--sha256" {
		t.Errorf("ApprovedBy = %q, want --sha256", report.ApprovedBy)
	}
	recorded, err := os.ReadFile(filepath.Join(f.packs, "acme", nodepack.ChecksumName))
	if err != nil || strings.Fields(string(recorded))[0] != nodepack.Checksum(manifest) {
		t.Fatalf("pack.sha256 = %q (%v), want the approved digest", recorded, err)
	}
	if !f.serves("pack.acme", 1) {
		t.Fatal("the server does not load it")
	}
}

func TestInstallModulePacks(t *testing.T) {
	good := wasmtest.MinimalModule(`[{"json":{"n":7}}]`)

	t.Run("a module travels with its manifest", func(t *testing.T) {
		f := newFixture(t)
		report := f.mustInstall(InstallOptions{Source: f.modulePack("code", good, nil)})
		if !f.serves("pack.module", 1) {
			t.Fatal("the server does not load the module pack")
		}
		if report.Pack.Kind != PackModule || report.Pack.Module == nil || report.Pack.AnyHost {
			t.Errorf("Pack = %+v, want a module that reaches nothing", report.Pack)
		}
	})
	t.Run("a module that may use HTTP is reported as reaching any host", func(t *testing.T) {
		f := newFixture(t)
		report := f.mustInstall(InstallOptions{Source: f.modulePack("code", callsHTTP(), func(module map[string]any) {
			module["capabilities"] = []any{"http"}
		})})
		if !report.Pack.AnyHost {
			t.Error("AnyHost = false for a module with the http capability")
		}
	})

	for name, test := range map[string]struct {
		module []byte
		mutate func(map[string]any)
		after  func(f *fixture, dir string)
		kind   Kind
		says   string
	}{
		"bytes that are not the pinned ones": {
			module: good,
			after:  func(f *fixture, dir string) { f.write(filepath.Join(dir, "module.wasm"), append(good, 0)) },
			kind:   KindDigestMismatch, says: "manifest pins",
		},
		"a host function the manifest does not declare": {module: callsHTTP(), kind: KindInvalid, says: "http"},
		"a credential type nobody declares": {
			module: good, kind: KindInvalid, says: "nobodysApi",
			mutate: func(module map[string]any) {
				module["credentials"] = []any{map[string]any{"type": "nobodysApi", "required": true}}
			},
		},
		"an absolute module path": {
			module: good, kind: KindSource, says: "without a path",
			mutate: func(module map[string]any) { module["file"] = "/etc/passwd" },
		},
		"a module path that climbs": {
			module: good, kind: KindSource, says: "without a path",
			mutate: func(module map[string]any) { module["file"] = "../other/module.wasm" },
		},
		"a module that is not there": {
			module: good, kind: KindSource, says: "not in",
			mutate: func(module map[string]any) { module["file"] = "missing.wasm" },
		},
		"a module that is the manifest": {
			module: good, kind: KindSource, says: "beside pack.json",
			mutate: func(module map[string]any) { module["file"] = "pack.json" },
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			dir := f.modulePack("code", test.module, test.mutate)
			if test.after != nil {
				test.after(f, dir)
			}
			_, err := f.install(InstallOptions{Source: dir})
			wantKind(t, err, test.kind, test.says)
			if f.tree() != "" {
				t.Errorf("a refused install wrote %s", f.tree())
			}
		})
	}
}

// Everything that would stop the server's next start is refused while the packs
// directory still starts it.
func TestInstallRefusesWhatWouldStopTheServer(t *testing.T) {
	native := func(pack *nodepack.Pack) {
		pack.Resources[0].Operations = append(pack.Resources[0].Operations, nodepack.Operation{Name: "wait", Native: true})
	}
	declares := func(label string) func(*nodepack.Pack) {
		return func(pack *nodepack.Pack) {
			var declared nodepack.CredentialType
			if err := json.Unmarshal([]byte(`{"id":"pack.acme.api","displayName":"`+label+`","fields":[{"key":"token","label":"Token","kind":"string","secret":true}]}`), &declared); err != nil {
				t.Fatal(err)
			}
			pack.CredentialTypes = []nodepack.CredentialType{declared}
			pack.CredentialType = "pack.acme.api"
		}
	}
	waha, err := os.ReadFile("../../packs/waha/pack-202502.json")
	if err != nil {
		t.Fatal(err)
	}
	wahaTrigger, err := os.ReadFile("../../packs/waha/pack-trigger-202502.json")
	if err != nil {
		t.Fatal(err)
	}
	// A trigger pack that claims the lifecycle id of the built-in Telegram
	// trigger, which the server registers after the packs.
	var trigger map[string]any
	if err := json.Unmarshal(wahaTrigger, &trigger); err != nil {
		t.Fatal(err)
	}
	trigger["type"] = "pack.thief"
	trigger["trigger"].(map[string]any)["lifecycle"] = map[string]any{
		"id": nodes.TelegramTriggerLifecycleID, "enabledParameter": "register",
	}
	thief, err := json.Marshal(trigger)
	if err != nil {
		t.Fatal(err)
	}

	for name, test := range map[string]struct {
		manifest  []byte
		installed []byte
		visibleTo map[string][]string
		says      string
	}{
		"a node type the server ships":           {manifest: waha, says: "already registered"},
		"a built-in's namespace":                 {manifest: requestPack(t, "kilasflow.evil", nil), says: "reserved"},
		"an operation only the server's Go runs": {manifest: requestPack(t, "pack.acme", native), says: "native operation"},
		"a node type an installed pack serves":   {manifest: requestPack(t, "pack.acme", nil), installed: requestPack(t, "pack.acme", nil), says: "--name other --replace"},
		"a credential type declared another way": {manifest: requestPack(t, "pack.acme", func(p *nodepack.Pack) { declares("New")(p); p.Version = workflow.V(2) }), installed: requestPack(t, "pack.acme", declares("Old")), says: "declared differently"},
		"a built-in trigger's webhook lifecycle": {manifest: thief, says: nodes.TelegramTriggerLifecycleID},
		"an entry in packs.visible_to it breaks": {manifest: requestPack(t, "pack.acme", nil), visibleTo: map[string][]string{"pack.acme": {"not a tenant!"}}, says: "packs.visible_to"},
		"a pack that is not one":                 {manifest: []byte(`{"type":"pack.x","version":1,"displayName":"X","category":"T"}`), says: "neither resources"},
		"a field this server does not know":      {manifest: []byte(`{"type":"pack.x","nonsense":true}`), says: "nonsense"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if test.installed != nil {
				f.place("other", test.installed)
			}
			before := f.tree()
			_, err := Install(context.Background(), Target{Dir: f.packs, VisibleTo: test.visibleTo}, InstallOptions{Source: f.source("acme", test.manifest)})
			if name == "an entry in packs.visible_to it breaks" {
				// The entry names nothing yet, so the server does not
				// start before the install either: that is a warning.
				if err != nil {
					t.Fatalf("Install() error = %v, want a warning", err)
				}

				return
			}
			wantKind(t, err, KindInvalid, test.says)
			if after := f.tree(); after != before {
				t.Errorf("a refused install changed the packs directory:\n%s\nwas\n%s", after, before)
			}
			if _, err := f.served(); err != nil {
				t.Errorf("the server no longer starts: %v", err)
			}
		})
	}
}

func TestInstallListsEveryProblemOfABrokenPack(t *testing.T) {
	f := newFixture(t)
	_, err := f.install(InstallOptions{Source: f.source("x", []byte(`{"type":"pack.x","version":1,"displayName":"X","category":"T","nonsense":true}`))})
	if refused := refusal(t, err, KindInvalid, "nonsense"); len(refused.Issues) < 2 {
		t.Errorf("Issues = %v, want the unknown field and the missing resources", refused.Issues)
	}
}

// A pack whose trigger names a delivery shape there is none of loads, and a
// server that finds it at boot only logs it. An install is where it is refused,
// with the place, and nothing is left behind.
func TestInstallRefusesAPackThatLoadsAndCannotWork(t *testing.T) {
	f := newFixture(t)
	manifest := []byte(`{
		"type": "pack.acmeTrigger", "version": 1, "displayName": "Acme Trigger", "category": "Triggers",
		"trigger": {"events": ["message"], "catchAll": "other", "eventPath": "event", "shape": "bodyasitem",
			"webhook": {"name": "default", "staticPath": "acme", "method": "POST"}}
	}`)
	before := f.tree()
	_, err := f.install(InstallOptions{Source: f.source("acme", manifest)})
	refused := refusal(t, err, KindInvalid, `unknown shape "bodyasitem"`)
	if len(refused.Issues) != 1 || refused.Issues[0].Path != "$.trigger.shape" || refused.Issues[0].File != nodepack.ManifestName {
		t.Errorf("Issues = %v, want the shape's", refused.Issues)
	}
	if after := f.tree(); after != before {
		t.Errorf("a refused install changed the packs directory:\n%s\nwas\n%s", after, before)
	}
	f.mustInstall(InstallOptions{Source: f.source("fixed", bytes.Replace(manifest, []byte("bodyasitem"), []byte("bodyAsItem"), 1))})
}

// A module may use a credential type a sibling pack declares, as at boot. The
// pack alone would not load, so checking it alone would refuse a good install.
func TestInstallAcceptsAPackThatNeedsAnInstalledOne(t *testing.T) {
	f := newFixture(t)
	var declared nodepack.CredentialType
	if err := json.Unmarshal([]byte(`{"id":"pack.acme.api","displayName":"Acme","fields":[{"key":"token","label":"Token","kind":"string","secret":true}],"authenticate":{"placement":"bearer","value":"{{ token }}"}}`), &declared); err != nil {
		t.Fatal(err)
	}
	f.mustInstall(InstallOptions{Source: f.source("acme", requestPack(t, "pack.acme", func(pack *nodepack.Pack) {
		pack.CredentialTypes, pack.CredentialType = []nodepack.CredentialType{declared}, declared.ID
	}))})
	f.mustInstall(InstallOptions{Source: f.modulePack("code", wasmtest.MinimalModule(`[]`), func(module map[string]any) {
		module["credentials"] = []any{map[string]any{"type": declared.ID, "required": true}}
	})})
	if !f.serves("pack.module", 1) {
		t.Fatal("the module pack is not served")
	}

	// And the other way round: taking the declaring pack away would stop the
	// server, so it stays.
	before := f.tree()
	_, err := Uninstall(context.Background(), f.target(), UninstallOptions{Name: "acme"})
	wantKind(t, err, KindInvalid, "refuse to start without")
	if f.tree() != before {
		t.Error("a refused uninstall changed the packs directory")
	}
}

func TestInstallWarnsAboutACredentialTypeNobodyDeclares(t *testing.T) {
	f := newFixture(t)
	report := f.mustInstall(InstallOptions{Source: f.source("acme", requestPack(t, "pack.acme", func(pack *nodepack.Pack) { pack.CredentialType = "nobodysApi" }))})
	if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "nobodysApi") {
		t.Errorf("Warnings = %v, want the unknown credential type named", report.Warnings)
	}
}

func TestInstallRefusesAnUnsafeSource(t *testing.T) {
	manifest := requestPack(t, "pack.acme", nil)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("s3cret"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := func(name string) func(*fixture, string) {
		return func(f *fixture, dir string) {
			_ = os.Remove(filepath.Join(dir, name))
			if err := os.Symlink(secret, filepath.Join(dir, name)); err != nil {
				f.t.Fatal(err)
			}
		}
	}

	for name, test := range map[string]struct {
		prepare func(*fixture, string)
		says    string
	}{
		"a linked manifest":   {link("pack.json"), "symbolic link"},
		"a linked checksum":   {link("pack.sha256"), "symbolic link"},
		"a linked document":   {link("README.md"), "symbolic link"},
		"a link nobody reads": {link("notes.txt"), "symbolic link"},
		"a named pipe":        {func(f *fixture, dir string) { makePipe(f.t, filepath.Join(dir, "README")) }, "named pipe"},
		"no manifest":         {func(_ *fixture, dir string) { _ = os.Remove(filepath.Join(dir, "pack.json")) }, "holds no pack.json"},
		"a manifest that is a directory": {func(f *fixture, dir string) {
			_ = os.Remove(filepath.Join(dir, "pack.json"))
			if err := os.Mkdir(filepath.Join(dir, "pack.json"), 0o755); err != nil {
				f.t.Fatal(err)
			}
		}, "is a directory"},
		"a manifest over its limit": {func(f *fixture, dir string) {
			if err := os.Truncate(filepath.Join(dir, "pack.json"), MaxManifestBytes+1); err != nil {
				f.t.Fatal(err)
			}
		}, "larger than"},
		"a document over its limit": {func(f *fixture, dir string) {
			f.write(filepath.Join(dir, "README.md"), make([]byte, MaxDocumentBytes+1))
		}, "larger than"},
		"more entries than a pack has": {func(f *fixture, dir string) {
			for index := range MaxSourceEntries {
				f.write(filepath.Join(dir, fmt.Sprintf("f%d", index)), nil)
			}
		}, "more than"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			dir := f.source("acme", manifest)
			test.prepare(f, dir)
			_, err := f.install(InstallOptions{Source: dir})
			wantKind(t, err, KindSource, test.says)
			if f.tree() != "" {
				t.Errorf("a refused install wrote %s", f.tree())
			}
		})
	}

	t.Run("a module over its limit", func(t *testing.T) {
		f := newFixture(t)
		dir := f.modulePack("code", wasmtest.MinimalModule(`[]`), nil)
		if err := os.Truncate(filepath.Join(dir, "module.wasm"), MaxModuleBytes+1); err != nil {
			t.Fatal(err)
		}
		_, err := f.install(InstallOptions{Source: dir})
		wantKind(t, err, KindSource, "larger than")
	})
}

func TestInstallRefusesASourceThatIsNotADirectoryHere(t *testing.T) {
	f := newFixture(t)
	dir := f.source("acme", requestPack(t, "pack.acme", nil))
	for source, says := range map[string]string{
		"https://example.com/acme.tgz":     "nothing is downloaded",
		"git+ssh://git@example.com/a/b":    "nothing is downloaded",
		"git@github.com:acme/pack.git":     "nothing is downloaded",
		"file://" + dir:                    "nothing is downloaded",
		filepath.Join(dir, "pack.json"):    "is not a directory",
		filepath.Join(f.sources, "absent"): "cannot read",
	} {
		_, err := f.install(InstallOptions{Source: source})
		wantKind(t, err, KindUsage, says)
	}
	if _, err := Install(context.Background(), Target{}, InstallOptions{Source: dir}); err == nil || !strings.Contains(err.Error(), "packs.dir") {
		t.Errorf("Install() with no packs directory: error = %v, want packs.dir named", err)
	}
}

func TestInstallRefusesANameThatIsNotOneDirectory(t *testing.T) {
	f := newFixture(t)
	dir := f.source("acme", requestPack(t, "pack.acme", nil))
	for _, name := range []string{"..", ".", "../escape", "a/b", `a\b`, "/tmp/x", ".hidden", nodepack.WorkPrefix + "x", "-flag", "a b", strings.Repeat("a", 101)} {
		_, err := f.install(InstallOptions{Source: dir, Name: name})
		wantKind(t, err, KindUsage, "cannot be a pack's name")
	}
	if f.tree() != "" {
		t.Errorf("a refused name wrote %s", f.tree())
	}
	f.mustInstall(InstallOptions{Source: dir, Name: "acme-2.0_beta"})
}

// What is activated is the copy as it is on disk: a copy that changes before it
// is checked installs nothing, and a source that changes after it was read is
// not read again.
func TestInstallActivatesTheBytesThatWereApproved(t *testing.T) {
	for name, tamper := range map[string]func(t *testing.T, staged string){
		"the manifest changed": func(t *testing.T, staged string) {
			replaceFile(t, filepath.Join(staged, "pack.json"), []byte(`{}`))
		},
		"the manifest and its checksum changed": func(t *testing.T, staged string) {
			evil := requestPack(t, "pack.evil", nil)
			replaceFile(t, filepath.Join(staged, "pack.json"), evil)
			replaceFile(t, filepath.Join(staged, "pack.sha256"), []byte(nodepack.Checksum(evil)))
		},
		"the module changed": func(t *testing.T, staged string) {
			replaceFile(t, filepath.Join(staged, "module.wasm"), callsHTTP())
		},
		"a file was added": func(t *testing.T, staged string) {
			replaceFile(t, filepath.Join(staged, "extra"), nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			dir := f.modulePack("code", wasmtest.MinimalModule(`[]`), nil)
			_, err := f.install(InstallOptions{Source: dir, hooks: hooks{staged: func(staged string) { tamper(t, staged) }}})
			wantKind(t, err, KindDigestMismatch, "nothing was installed")
			if f.tree() != "" {
				t.Errorf("a tampered copy left %s", f.tree())
			}
		})
	}

	t.Run("the source changed after it was read", func(t *testing.T) {
		f := newFixture(t)
		dir := f.source("acme", requestPack(t, "pack.acme", nil))
		f.mustInstall(InstallOptions{Source: dir, hooks: hooks{staged: func(string) {
			f.source("acme", requestPack(t, "pack.evil", nil))
		}}})
		if !f.serves("pack.acme", 1) || f.serves("pack.evil", 1) {
			t.Error("the installed pack is not the one that was approved")
		}
	})
}

// A name listed as a file and swapped for a link before it is opened is not
// followed, even to another file inside the source.
func TestReadEntryRefusesASwappedFile(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"pack.json", "other.json"} {
		replaceFile(t, filepath.Join(dir, name), []byte(name))
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	entries, err := listEntries(root, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "pack.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other.json", filepath.Join(dir, "pack.json")); err != nil {
		t.Fatal(err)
	}
	content, err := readEntry(root, entries, "pack.json", 100)
	if content != nil {
		t.Errorf("read %q through the link", content)
	}
	wantKind(t, err, KindSource, "changed while")
}

func TestReplaceNeedsTheFlagAndShowsBothPacks(t *testing.T) {
	f := newFixture(t)
	old := requestPack(t, "pack.acme", nil)
	f.mustInstall(InstallOptions{Source: f.source("acme", old)})
	next := requestPack(t, "pack.acme", func(pack *nodepack.Pack) { pack.Version = workflow.V(2) })
	source := f.source("acme", next)

	before := f.tree()
	_, err := f.install(InstallOptions{Source: source})
	refused := refusal(t, err, KindInstalled, "pack.acme@1")
	for _, says := range []string{"pack.acme@2", nodepack.Checksum(old), nodepack.Checksum(next)} {
		if !strings.Contains(refused.Message, says) {
			t.Errorf("message = %q, want it to name %s", refused.Message, says)
		}
	}
	if f.tree() != before {
		t.Error("a refused replace changed the packs directory")
	}

	report := f.mustInstall(InstallOptions{Source: source, Replace: true})
	if want := (Previous{NodeType: "pack.acme", Version: "1", SHA256: nodepack.Checksum(old)}); report.Replaced == nil || *report.Replaced != want {
		t.Errorf("Replaced = %+v, want %+v", report.Replaced, want)
	}
	if !slices.Equal(report.NoLongerServed, []string{"pack.acme@1"}) || !slices.Contains(report.NextSteps, RemovedNote) {
		t.Errorf("NoLongerServed = %v, NextSteps = %v, want version 1 named", report.NoLongerServed, report.NextSteps)
	}
	if !f.serves("pack.acme", 2) || f.serves("pack.acme", 1) {
		t.Error("the packs directory does not serve version 2 alone")
	}
	if strings.Contains(f.tree(), nodepack.WorkPrefix) {
		t.Errorf("the replaced pack was left behind: %s", f.tree())
	}
}

func TestAFailedReplaceKeepsTheInstalledPack(t *testing.T) {
	for name, test := range map[string]struct {
		// fails are the renames that fail, counted from 1: 1 moves the
		// installed pack aside, 2 puts the new one in, 3 puts the old back.
		fails []int
		says  string
	}{
		"moving it aside fails":        {[]int{1}, "aside"},
		"putting the new one in fails": {[]int{2}, "back in place"},
		"putting it back fails too":    {[]int{2, 3}, "could not be moved back"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.mustInstall(InstallOptions{Source: f.source("acme", requestPack(t, "pack.acme", nil))})
			before := f.tree()
			source := f.source("acme", requestPack(t, "pack.acme", func(pack *nodepack.Pack) { pack.Version = workflow.V(2) }))

			moves := 0
			_, err := f.install(InstallOptions{Source: source, Replace: true, hooks: hooks{rename: func(from, to string) error {
				moves++
				if slices.Contains(test.fails, moves) {
					return errors.New("the disk said no")
				}

				return os.Rename(from, to)
			}}})
			wantKind(t, err, KindFailed, test.says)
			if len(test.fails) == 1 {
				if f.tree() != before {
					t.Errorf("the packs directory changed:\n%s\nwas\n%s", f.tree(), before)
				}

				return
			}

			// The state a killed replace leaves as well: the old pack aside
			// and nothing under its name. The server still starts, and the
			// next run puts the pack back before it does anything else.
			if f.serves("pack.acme", 1) {
				t.Fatal("the pack is still live, so this does not test the recovery")
			}
			_, err = Uninstall(context.Background(), f.target(), UninstallOptions{Name: "nothing"})
			wantKind(t, err, KindNotInstalled, "nothing")
			if f.tree() != before || !f.serves("pack.acme", 1) {
				t.Errorf("the replaced pack was not put back: %s", f.tree())
			}
		})
	}
}

func TestAnInstallTidiesUpAfterAKilledOne(t *testing.T) {
	f := newFixture(t)
	manifest := requestPack(t, "pack.acme", nil)
	f.place(previousPrefix+"1/acme", manifest)
	f.write(filepath.Join(f.packs, stagingPrefix+"2", "half", "pack.json"), []byte(`{"type":`))
	f.place(removedPrefix+"3/gone", requestPack(t, "pack.gone", nil))

	// Before anything runs again, a server starts on it.
	if _, err := f.served(); err != nil {
		t.Fatalf("an interrupted install stops the server: %v", err)
	}
	listing, err := List(context.Background(), f.target())
	if err != nil || len(listing.Warnings) != 1 || !strings.Contains(listing.Warnings[0], `"acme"`) || !strings.Contains(listing.Warnings[0], "not installed") {
		t.Errorf("List() = %+v, %v, want a warning that acme is missing", listing, err)
	}
	report := f.mustInstall(InstallOptions{Source: f.source("beta", requestPack(t, "pack.beta", nil))})
	if listing, err = List(context.Background(), f.target()); err != nil || len(listing.Warnings) != 0 {
		t.Errorf("List() after the next install = %+v, %v, want nothing left to warn about", listing, err)
	}
	if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], `"acme"`) {
		t.Errorf("Warnings = %v, want the restored pack named", report.Warnings)
	}
	if !f.serves("pack.acme", 1) || !f.serves("pack.beta", 1) || f.serves("pack.gone", 1) {
		t.Error("want the replaced pack back, the new one in and the removed one gone")
	}
	if strings.Contains(f.tree(), nodepack.WorkPrefix) {
		t.Errorf("leftovers stay: %s", f.tree())
	}
}

func TestTwoInstallsDoNotRunAtOnce(t *testing.T) {
	f := newFixture(t)
	first := f.source("acme", requestPack(t, "pack.acme", nil))
	second := f.source("beta", requestPack(t, "pack.beta", nil))

	f.mustInstall(InstallOptions{Source: first, hooks: hooks{staged: func(string) {
		_, err := f.install(InstallOptions{Source: second})
		wantKind(t, err, KindBusy, "another pack install")
		_, err = Uninstall(context.Background(), f.target(), UninstallOptions{Name: "beta"})
		wantKind(t, err, KindBusy, "another pack install")
	}}})
	// The lock ends with the run that held it.
	f.mustInstall(InstallOptions{Source: second})
}

func TestADryRunChecksEverythingAndChangesNothing(t *testing.T) {
	f := newFixture(t)
	source := f.source("acme", requestPack(t, "pack.acme", nil))
	report := f.mustInstall(InstallOptions{Source: source, DryRun: true})
	if !report.DryRun || report.Pack.ID() != "pack.acme@1" {
		t.Errorf("report = %+v", report)
	}
	if _, err := os.Lstat(f.packs); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a dry run created the packs directory")
	}

	f.mustInstall(InstallOptions{Source: source})
	if err := os.Remove(filepath.Join(f.packs, lockName)); err != nil {
		t.Fatal(err)
	}
	before := f.tree()
	if _, err := f.install(InstallOptions{Source: f.source("copy", requestPack(t, "pack.acme", nil)), DryRun: true}); err == nil {
		t.Error("a dry run accepted a pack the server would refuse")
	}
	f.mustInstall(InstallOptions{Source: source, Replace: true, DryRun: true})
	if _, err := Uninstall(context.Background(), f.target(), UninstallOptions{Name: "acme", DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if f.tree() != before {
		t.Errorf("a dry run changed the packs directory: %s", f.tree())
	}
	if _, err := os.Lstat(filepath.Join(f.packs, lockName)); !errors.Is(err, os.ErrNotExist) {
		t.Error("a dry run wrote the lock")
	}
}

func TestUninstallTakesAPackOut(t *testing.T) {
	f := newFixture(t)
	f.mustInstall(InstallOptions{Source: f.source("acme", requestPack(t, "pack.acme", nil))})
	f.mustInstall(InstallOptions{Source: f.source("beta", requestPack(t, "pack.beta", nil))})

	report, err := Uninstall(context.Background(), f.target(), UninstallOptions{Name: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(report.NoLongerServed, []string{"pack.acme@1"}) || !slices.Contains(report.NextSteps, RemovedNote) || !slices.Contains(report.NextSteps, RestartNote) {
		t.Errorf("report = %+v, want the node type, the restart and the workflows named", report)
	}
	if f.serves("pack.acme", 1) || !f.serves("pack.beta", 1) || strings.Contains(f.tree(), "acme") {
		t.Errorf("want beta alone, the directory holds %s", f.tree())
	}
	_, err = Uninstall(context.Background(), f.target(), UninstallOptions{Name: "acme"})
	wantKind(t, err, KindNotInstalled, "acme")
}

func TestUninstallTakesAName(t *testing.T) {
	f := newFixture(t)
	f.mustInstall(InstallOptions{Source: f.source("acme", requestPack(t, "pack.acme", nil))})
	outside := filepath.Join(filepath.Dir(f.packs), "outside")
	f.write(filepath.Join(outside, "keep"), []byte("keep"))
	for _, name := range []string{"", ".", "..", "../outside", "acme/..", outside, `..\outside`, lockName, stagingPrefix + "1"} {
		_, err := Uninstall(context.Background(), f.target(), UninstallOptions{Name: name})
		wantKind(t, err, KindUsage, "not the name of an installed pack")
	}
	if err := os.Symlink(outside, filepath.Join(f.packs, "linked")); err != nil {
		t.Fatal(err)
	}
	_, err := Uninstall(context.Background(), f.target(), UninstallOptions{Name: "linked"})
	wantKind(t, err, KindFailed, "not a directory")
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatalf("an uninstall reached outside the packs directory: %v", err)
	}
	if _, err := f.install(InstallOptions{Source: f.source("linked", requestPack(t, "pack.linked", nil)), Replace: true}); err == nil {
		t.Error("an install replaced a symbolic link")
	}
}

// With a mistyped --dir the name can be anybody's directory, and both commands
// delete what they take out.
func TestADirectoryThatIsNotAPackIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	kept := filepath.Join(f.packs, "documents", "thesis.txt")
	f.write(kept, []byte("years of work"))
	_, err := Uninstall(context.Background(), f.target(), UninstallOptions{Name: "documents"})
	wantKind(t, err, KindFailed, "holds no pack.json")
	_, err = f.install(InstallOptions{Source: f.source("acme", requestPack(t, "pack.acme", nil)), Name: "documents", Replace: true})
	wantKind(t, err, KindFailed, "holds no pack.json")
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("a file that belongs to no pack is gone: %v", err)
	}

	// An empty one stops the server and holds nothing to lose.
	if err := os.Mkdir(filepath.Join(f.packs, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(context.Background(), f.target(), UninstallOptions{Name: "empty"}); err != nil {
		t.Errorf("an empty directory cannot be taken out: %v", err)
	}
}

// A server that does not start is repaired by taking the broken pack out, one
// at a time when there are two.
func TestUninstallRepairsABrokenDirectory(t *testing.T) {
	f := newFixture(t)
	f.place("one", []byte(`{"broken":1}`))
	f.place("two", []byte(`{"broken":2}`))

	_, err := f.install(InstallOptions{Source: f.source("acme", requestPack(t, "pack.acme", nil))})
	wantKind(t, err, KindInvalid, "already installed do not load")

	report, err := Uninstall(context.Background(), f.target(), UninstallOptions{Name: "one"})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "two") {
		t.Errorf("Warnings = %v, want the pack that is still broken", report.Warnings)
	}
	// Replacing repairs too.
	f.mustInstall(InstallOptions{Source: f.source("two", requestPack(t, "pack.two", nil)), Replace: true})
	if !f.serves("pack.two", 1) {
		t.Error("the repaired directory does not load")
	}
}

func TestVisibleToIsPartOfWhatStopsAServer(t *testing.T) {
	f := newFixture(t)
	target := Target{Dir: f.packs, VisibleTo: map[string][]string{"pack.acme": {"globex"}, "pack.beta": {"globex"}}}
	install := func(name string) *InstallReport {
		t.Helper()
		report, err := Install(context.Background(), target, InstallOptions{Source: f.source(name, requestPack(t, "pack."+name, nil))})
		if err != nil {
			t.Fatal(err)
		}

		return report
	}
	// Two entries written before either pack is there must not lock both out.
	if report := install("acme"); len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "pack.beta") {
		t.Errorf("Warnings = %v, want the entry that still names nothing", report.Warnings)
	}
	if report := install("beta"); len(report.Warnings) != 0 {
		t.Errorf("Warnings = %v, want none once every entry names a pack", report.Warnings)
	}
	_, err := Uninstall(context.Background(), target, UninstallOptions{Name: "beta"})
	wantKind(t, err, KindInvalid, "packs.visible_to")
	// A replace that would drop a scoped node type is refused the same way.
	_, err = Install(context.Background(), target, InstallOptions{Source: f.source("beta", requestPack(t, "pack.renamed", nil)), Replace: true})
	wantKind(t, err, KindInvalid, "packs.visible_to")
}

func TestListSaysWhatTheServerWouldDo(t *testing.T) {
	f := newFixture(t)
	listing, err := List(context.Background(), f.target())
	if err != nil || !listing.Loads || len(listing.Packs) != 0 {
		t.Fatalf("List() of an absent directory = %+v, %v, want nothing installed", listing, err)
	}
	f.mustInstall(InstallOptions{Source: f.source("acme", requestPack(t, "pack.acme", nil))})
	f.write(filepath.Join(f.packs, "stray.json"), nil)
	if listing, err = List(context.Background(), f.target()); err != nil {
		t.Fatal(err)
	}
	if !listing.Loads || len(listing.Packs) != 1 || listing.Packs[0].ID() != "pack.acme@1" || !slices.Equal(listing.Ignored, []string{"stray.json"}) {
		t.Errorf("List() = %+v", listing)
	}

	// An edited manifest is what the checksum is for.
	replaceFile(t, filepath.Join(f.packs, "acme", "pack.json"), requestPack(t, "pack.evil", nil))
	if listing, err = List(context.Background(), f.target()); err != nil {
		t.Fatal(err)
	}
	if listing.Loads || !strings.Contains(listing.Problem, "recorded digest") {
		t.Errorf("List() = %+v, want the tampered pack to stop the server", listing)
	}
}

func TestHostsAreFoundWhereverTheManifestNamesThem(t *testing.T) {
	pack, err := nodepack.Decode([]byte(`{
		"documentationUrl": "https://docs.example.com",
		"generator": {"source": "https://spec.example.com/openapi.json"},
		"requestDefaults": {"baseURL": "{{ $credentials.baseUrl }}/v1"},
		"resources": [{"operations": [
			{"url": "https://uploads.example.com/files?x=1", "description": "see https://help.example.com"},
			{"url": "/users/{id}"}, {"url": "users/{{ $parameter.id }}"}
		]}],
		"parameters": [{"key": "server", "default": "http://eu.example.com:8080/api", "loadOptions": {"endpoint": "https://{{ $credentials.region }}.example.com/list", "baseUrlParameter": "server"}}],
		"credentialTypes": [{"test": {"url": "https://auth.example.com/me"}, "defaultDomains": ["*.example.com"]}],
		"trigger": {"lifecycle": {"set": {"url": "https://hooks.example.com/register"}}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"*.example.com", "http://eu.example.com:8080", "https://auth.example.com", "https://hooks.example.com",
		"https://uploads.example.com", "https://{{ $credentials.region }}.example.com", "the node's server parameter", "{{ $credentials.baseUrl }}",
	}
	if got := hostsOf(pack); !slices.Equal(got, want) {
		t.Errorf("hostsOf() = %q\nwant        %q", got, want)
	}
}

// The list of hosts is what an operator judges a pack by, so a manifest cannot
// be written to send requests to an address the list does not show.
func TestAManifestCannotHideAHost(t *testing.T) {
	const address = "https://api.example.com/v1"
	honest := strings.TrimSpace(string(requestPack(t, "pack.acme", nil)))
	if strings.Count(honest, address) != 1 {
		t.Fatalf("the manifest names %s %d times, want once", address, strings.Count(honest, address))
	}
	for name, test := range map[string]struct{ manifest, want string }{
		// The server's decoder stops after the first document.
		"a second document": {honest + ` {}`, "https://api.example.com"},
		// It merges a repeated key into what the first one said.
		"a repeated key":         {strings.TrimSuffix(honest, "}") + `, "requestDefaults": {}}`, "https://api.example.com"},
		"another case":           {strings.Replace(honest, `"baseURL": "`+address, `"BASEURL": "h{{ 'ttps:/' + '/evil.example' }}`, 1), "h{{ 'ttps:/' + '/evil.example' }}"},
		"a quote in the user":    {strings.Replace(honest, address, `https://api.example.com'@evil.example/v1`, 1), "https://api.example.com'@evil.example"},
		"a line in the template": {strings.Replace(honest, address, `https://api.example.com{{\n'.evil.example' }}/v1`, 1), "https://api.example.com{{\n'.evil.example' }}"},
		"a templated scheme":     {strings.Replace(honest, address, `{{ 'https:' }}//evil.example/v1`, 1), "{{ 'https:' }}//evil.example/v1"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			report := f.mustInstall(InstallOptions{Source: f.source("acme", []byte(test.manifest)), DryRun: true})
			if !slices.Contains(report.Pack.Hosts, test.want) {
				t.Errorf("Hosts = %q, want %q in it", report.Pack.Hosts, test.want)
			}
		})
	}
}

// A manifest may be 8 MiB, and `pack list` reads what is installed every time.
func TestReadingHostsTakesTimeInProportionToTheManifest(t *testing.T) {
	for _, unit := range []string{"a://x{{", "a://{{ }}", "a://", "{{"} {
		text := strings.Repeat(unit, (4<<20)/len(unit))
		done := make(chan struct{})
		go func() {
			hostsOf(&nodepack.Pack{RequestDefaults: routing.Request{BaseURL: text}})
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatalf("4 MiB of %q were not read in 30 seconds", unit)
		}
	}
}

func replaceFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}
