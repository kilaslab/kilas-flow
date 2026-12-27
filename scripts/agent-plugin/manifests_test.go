// Package agentplugin checks the plugin for AI agents in integrations/agent-plugin.
// Each program reads a manifest of its own, so what they say has to agree.
package agentplugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	root   = "../.."
	plugin = root + "/integrations/agent-plugin"
)

func read(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("%s: %v", path, err)
	}

	return document
}

func TestTheManifestsAgree(t *testing.T) {
	first := read(t, plugin+"/plugin.json")
	version := read(t, root+"/sdk/package.json")["version"]
	for _, path := range []string{"/plugin.json", "/.claude-plugin/plugin.json", "/.codex-plugin/plugin.json"} {
		manifest := read(t, plugin+path)
		for _, field := range []string{"name", "description", "homepage", "repository", "license"} {
			if manifest[field] != first[field] {
				t.Errorf("%s: %s = %v, but plugin.json says %v", path, field, manifest[field], first[field])
			}
		}
		if manifest["version"] != version {
			t.Errorf("%s: version = %v, want the release's, %v", path, manifest["version"], version)
		}
	}

	// Only Claude Code fills in the address and the key. Another program would
	// connect to the placeholder.
	for _, path := range []string{"/plugin.json", "/.codex-plugin/plugin.json"} {
		if _, connects := read(t, plugin+path)["mcpServers"]; connects {
			t.Errorf("%s names a server whose address it cannot fill in", path)
		}
	}
	for _, name := range []string{".mcp.json", "mcp.json"} {
		if _, err := os.Stat(filepath.Join(plugin, name)); err == nil {
			t.Errorf("%s would be read by programs that cannot fill in the address", name)
		}
	}
}

// The catalogues show the icon and the privacy page to people who look for a plugin.
func TestTheManifestsNameFilesAndPagesThatExist(t *testing.T) {
	codex, _ := read(t, plugin+"/.codex-plugin/plugin.json")["interface"].(map[string]any)
	for _, field := range []string{"composerIcon", "logo"} {
		icon, _ := codex[field].(string)
		if _, err := os.Stat(filepath.Join(plugin, icon)); icon == "" || err != nil {
			t.Errorf("Codex: %s = %q, which isn't a file of the plugin", field, icon)
		}
	}
	if _, err := os.Stat(plugin + "/.claude-plugin/icon.png"); err != nil {
		t.Errorf("Claude's directory looks for the icon there: %v", err)
	}

	const page = "https://kilaslab.github.io/kilas-flow/privacy/"
	if got := read(t, plugin+"/.claude-plugin/plugin.json")["privacyPolicyUrl"]; got != page {
		t.Errorf("Claude: privacyPolicyUrl = %v, want %s", got, page)
	}
	if got := codex["privacyPolicyURL"]; got != page {
		t.Errorf("Codex: privacyPolicyURL = %v, want %s", got, page)
	}
	if _, err := os.Stat(root + "/docs/src/content/docs/privacy.md"); err != nil {
		t.Errorf("the privacy page is gone: %v", err)
	}
}

func TestTheMarketplaceListsThePlugin(t *testing.T) {
	listed, _ := read(t, root+"/.claude-plugin/marketplace.json")["plugins"].([]any)
	if len(listed) != 1 {
		t.Fatalf("the marketplace lists %d plugins, want 1", len(listed))
	}
	entry, _ := listed[0].(map[string]any)
	source, _ := entry["source"].(string)
	if name := read(t, filepath.Join(root, source, "plugin.json"))["name"]; name != entry["name"] {
		t.Errorf("the marketplace calls it %v, the plugin %v", entry["name"], name)
	}
}

// A skill is found by its folder's name, and some programs show the model only
// that.
func TestTheSkillIsNamedAsItsFolder(t *testing.T) {
	skills, err := filepath.Glob(plugin + "/skills/*/SKILL.md")
	if err != nil || len(skills) == 0 {
		t.Fatalf("no skills: %v", err)
	}
	link := regexp.MustCompile("`(references/[^`]+)`")
	for _, path := range skills {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		folder := filepath.Base(filepath.Dir(path))
		if !strings.HasPrefix(string(raw), "---\nname: "+folder+"\ndescription: ") {
			t.Errorf("%s doesn't start with its folder's name and a description", path)
		}
		for _, reference := range link.FindAllStringSubmatch(string(raw), -1) {
			if _, err := os.Stat(filepath.Join(filepath.Dir(path), reference[1])); err != nil {
				t.Errorf("%s names %s, which isn't there", path, reference[1])
			}
		}
	}
}

// Hermes scans a skill before it installs it, and refuses one that names the
// files it keeps its own settings and keys in.
func TestTheSkillPassesTheScanOfHermes(t *testing.T) {
	err := filepath.WalkDir(plugin+"/skills", func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(raw), ".hermes/") {
			t.Errorf("%s names a file of Hermes: its scan would block the skill", path)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
