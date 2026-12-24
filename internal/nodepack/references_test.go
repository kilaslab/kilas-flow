package nodepack_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
)

// referencingManifest is a trigger pack in which every name points at
// something: the shape, the pack's own credential type, and what the
// lifecycle's templates read. The replacements, in pairs, break one of them.
func referencingManifest(t *testing.T, replacements ...string) []byte {
	t.Helper()
	const manifest = `{
		"type": "pack.acme", "version": 1, "displayName": "Acme Trigger", "category": "Triggers",
		"credentialType": "pack.acme.api",
		"credentialTypes": [{
			"id": "pack.acme.api", "displayName": "Acme API", "defaultDomainsFrom": "baseUrl",
			"fields": [
				{"key": "baseUrl", "label": "Base URL", "kind": "string", "required": true},
				{"key": "apiKey", "label": "API key", "kind": "string", "secret": true}
			],
			"authenticate": {"placement": "header", "name": "X-Api-Key", "value": "{{ apiKey }}"}
		}],
		"trigger": {
			"events": ["message"], "catchAll": "other", "eventPath": "event", "shape": "bodyAsItem",
			"webhook": {"name": "default", "staticPath": "acme", "method": "POST"},
			"hmac": {"header": "X-Signature", "algorithm": "sha256", "secretCredential": {"type": "pack.acme.api", "field": "apiKey"}},
			"lifecycle": {
				"id": "acme.webhook",
				"check": {"method": "GET", "url": "{{ .baseUrl }}/hooks/{{ .Captured.id }}", "credentialType": "pack.acme.api"},
				"set": {
					"method": "POST", "url": "{{ .baseUrl }}/hooks/{{ .Parameter.session }}", "credentialType": "pack.acme.api",
					"headers": {"X-Route": "{{ .Route }}"},
					"body": "{\"url\": \"{{ .PublicURL }}\", \"only\": {{ .ParameterJSON.triggerFilter }}}", "capture": {"id": "data.id"}
				}
			}
		},
		"parameters": [{"key": "session", "label": "Session", "kind": "string"}]
	}`
	changed := manifest
	for index := 0; index+1 < len(replacements); index += 2 {
		if !strings.Contains(changed, replacements[index]) {
			t.Fatalf("the manifest does not hold %q", replacements[index])
		}
		changed = strings.Replace(changed, replacements[index], replacements[index+1], 1)
	}
	return []byte(changed)
}

// packsHolding is a packs directory with one pack in it for each manifest.
func packsHolding(t *testing.T, manifests map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, manifest := range manifests {
		pack := filepath.Join(dir, name)
		if err := os.MkdirAll(pack, 0o755); err != nil {
			t.Fatal(err)
		}
		for file, content := range map[string][]byte{
			nodepack.ManifestName: manifest, nodepack.ChecksumName: []byte(nodepack.Checksum(manifest)),
		} {
			if err := os.WriteFile(filepath.Join(pack, file), content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

// loadInto loads packs the way a server does, with types as what it knows.
func loadInto(t *testing.T, types *credentials.Registry, dirs []nodepack.PackDir) error {
	t.Helper()
	deps := installDirDeps(localPolicy()).deps()
	deps.Credentials = types
	return nodepack.LoadPacks(deps, dirs)
}

// A name that points at nothing used to load like any other: a misspelt shape
// gave every item the envelope, and a template sent its own placeholder to the
// customer's service. The validator refuses each with its place, and the
// server's own check of an installed pack finds the same.
func TestANameThatPointsAtNothingIsRefused(t *testing.T) {
	t.Parallel()

	if issues := nodepack.ValidateBytes(referencingManifest(t), "pack.json"); len(issues) != 0 {
		t.Fatalf("the whole pack was refused: %v", issues)
	}
	for name, row := range map[string]struct {
		change     []string
		path, says string
	}{
		"an unknown shape": {
			[]string{`"shape": "bodyAsItem"`, `"shape": "bodyasitem"`},
			"$.trigger.shape", `unknown shape "bodyasitem": want one of envelope, n8nCore, bodyAsItem, formSubmission`,
		},
		"a URL reading a field the credential lacks": {
			[]string{`"POST", "url": "{{ .baseUrl }}`, `"POST", "url": "{{ .baseURL }}`},
			"$.trigger.lifecycle.set.url", `the template reads {{ .baseURL }}, and credential type "pack.acme.api" has no field "baseURL": want one of baseUrl, apiKey`,
		},
		"a header reading one": {
			[]string{`{{ .Route }}`, `{{ .token }}`},
			"$.trigger.lifecycle.set.headers.X-Route", `has no field "token"`,
		},
		"a body reading one": {
			[]string{`{{ .PublicURL }}`, `{{ .publicUrl }}`},
			"$.trigger.lifecycle.set.body", `has no field "publicUrl"`,
		},
		"a request without a credential": {
			[]string{`{{ .Captured.id }}", "credentialType": "pack.acme.api"`, `{{ .Captured.id }}"`},
			"$.trigger.lifecycle.check.url", "the request names no credentialType",
		},
		"a request with another credential": {
			[]string{`{{ .Captured.id }}", "credentialType": "pack.acme.api"`, `{{ .Captured.id }}", "credentialType": "httpHeaderAuth"`},
			"$.trigger.lifecycle.check.credentialType", `the pack's credentialType is "pack.acme.api"`,
		},
		"a parameter the pack lacks": {
			[]string{`{{ .Parameter.session }}`, `{{ .Parameter.sesion }}`},
			"$.trigger.lifecycle.set.url", `declares no parameter "sesion"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			manifest := referencingManifest(t, row.change...)
			issues := nodepack.ValidateBytes(manifest, "pack.json")
			if !nodepack.Invalid(issues) || len(issues) != 1 || issues[0].Path != row.path || !strings.Contains(issues[0].Message, row.says) {
				t.Errorf("ValidateBytes() = %v, want one issue at %s saying %s", issues, row.path, row.says)
			}

			types := credentials.NewRegistry()
			dirs, err := nodepack.ListPackDirs(packsHolding(t, map[string][]byte{"acme": manifest}))
			if err != nil {
				t.Fatal(err)
			}
			if err := loadInto(t, types, dirs); err != nil {
				t.Fatalf("the server no longer starts with a pack it used to load: %v", err)
			}
			installed, err := nodepack.DirIssues(types, dirs)
			if err != nil || len(installed) != 1 || installed[0].File != "acme" || installed[0].Path != row.path || installed[0].Message != issues[0].Message {
				t.Errorf("DirIssues() = %v, %v, want what the validator says", installed, err)
			}
		})
	}
}

// The same for the signing secret of a trigger that uses a built-in credential.
func TestASigningSecretIsAFieldOfItsCredential(t *testing.T) {
	t.Parallel()

	for field, want := range map[string]int{"value": 0, "signingSecret": 1} {
		issues := nodepack.ValidateBytes([]byte(`{
			"type": "pack.signed", "version": 1, "displayName": "Signed", "category": "Triggers", "credentialType": "httpHeaderAuth",
			"trigger": {"events": ["message"], "catchAll": "other", "eventPath": "event",
				"webhook": {"name": "default", "staticPath": "signed", "method": "POST"},
				"hmac": {"header": "X-Signature", "algorithm": "sha256", "secretCredential": {"type": "httpHeaderAuth", "field": "`+field+`"}}}
		}`), "pack.json")
		if len(issues) != want || (want == 1 && issues[0].Path != "$.trigger.hmac.secretCredential.field") {
			t.Errorf("field %q: %v, want %d issues", field, issues, want)
		}
	}
}

// A credential type this pack does not declare may be a sibling's, which one
// pack alone cannot tell: a warning, and the pack stays valid. A built-in is
// known, and beside the sibling so is its type.
func TestACredentialTypeOfAnotherPackIsAWarning(t *testing.T) {
	t.Parallel()

	action := func(credentialType string) []byte {
		manifest, err := json.Marshal(map[string]any{
			"type": "pack.crm", "version": 1, "displayName": "CRM", "category": "CRM", "credentialType": credentialType,
			"resources": []any{map[string]any{"name": "contact", "operations": []any{
				map[string]any{"name": "get", "method": "GET", "url": "/contacts"}}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return manifest
	}
	if issues := nodepack.ValidateBytes(action("httpHeaderAuth"), "pack.json"); len(issues) != 0 {
		t.Errorf("a built-in type: %v, want no issue", issues)
	}
	issues := nodepack.ValidateBytes(action("pack.sibling.api"), "pack.json")
	if len(issues) != 1 || !issues[0].Warning || nodepack.Invalid(issues) || issues[0].Path != "$.credentialType" ||
		!strings.Contains(issues[0].Message, "unless another installed pack declares it") {
		t.Errorf("a sibling's type: %v, want one warning", issues)
	}

	sibling := []byte(strings.ReplaceAll(string(referencingManifest(t)), "pack.acme", "pack.sibling"))
	for name, row := range map[string]struct {
		packs map[string][]byte
		want  int
	}{
		"beside the pack that declares it": {map[string][]byte{"acme": action("pack.sibling.api"), "trigger": sibling}, 0},
		"alone":                            {map[string][]byte{"acme": action("pack.sibling.api")}, 1},
	} {
		types := credentials.NewRegistry()
		dirs, err := nodepack.ListPackDirs(packsHolding(t, row.packs))
		if err != nil {
			t.Fatal(err)
		}
		if err := loadInto(t, types, dirs); err != nil {
			t.Fatalf("%s: LoadPacks() error = %v", name, err)
		}
		found, err := nodepack.DirIssues(types, dirs)
		if err != nil || len(found) != row.want {
			t.Errorf("%s: DirIssues() = %v, %v, want %d", name, found, err, row.want)
		}
		if row.want == 1 && len(found) == 1 && !strings.Contains(found[0].Message, "declared by nothing on this server") {
			t.Errorf("%s: %q does not say that nothing here declares it", name, found[0].Message)
		}
	}
}
