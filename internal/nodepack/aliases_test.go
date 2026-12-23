package nodepack

import (
	"encoding/json"
	"strings"
	"testing"
)

const aliasPack = `{
	"type": "pack.aliased", "version": 1, "displayName": "Aliased", "category": "Test", %ALIASES%
	"requestDefaults": {"baseURL": "https://example.test"},
	"parameters": [],
	"resources": [{"name": "thing", "label": "Thing", "operations": [
		{"name": "get", "label": "Get", "method": "GET", "url": "/thing"}]}],
	"generator": {"tool": "nodepackgen", "source": "scaffold"}
}`

func loadAliased(t *testing.T, aliases string) ([]string, error) {
	t.Helper()
	var pack Pack
	if err := json.Unmarshal([]byte(strings.Replace(aliasPack, "%ALIASES%", aliases, 1)), &pack); err != nil {
		t.Fatalf("unmarshal the pack: %v", err)
	}
	definition, _, err := Load(&pack)
	if err != nil || definition.Codex == nil {
		return nil, err
	}
	return definition.Codex.Aliases, nil
}

func TestAPacksAliasesReachTheCatalogue(t *testing.T) {
	aliases, err := loadAliased(t, `"aliases": ["whatsapp", " balas chat "],`)
	if err != nil || strings.Join(aliases, ",") != "whatsapp,balas chat" {
		t.Fatalf("aliases = %q, %v", aliases, err)
	}
	if aliases, err = loadAliased(t, ""); err != nil || aliases != nil {
		t.Fatalf("a pack without aliases = %q, %v, want none", aliases, err)
	}
}

func TestAPacksAliasesAreBounded(t *testing.T) {
	many := strings.TrimSuffix(strings.Repeat(`"a",`, maxAliases+1), ",")
	for name, aliases := range map[string]string{
		"blank":    `"aliases": ["ok", " "],`,
		"too long": `"aliases": ["` + strings.Repeat("ü", maxAliasLength+1) + `"],`,
		"too many": `"aliases": [` + many + `],`,
	} {
		if _, err := loadAliased(t, aliases); err == nil {
			t.Errorf("%s aliases were accepted", name)
		}
	}
	if _, err := loadAliased(t, `"aliases": ["`+strings.Repeat("ü", maxAliasLength)+`"],`); err != nil {
		t.Errorf("an alias of the longest length: %v", err)
	}
}
