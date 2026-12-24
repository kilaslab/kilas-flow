package nodes_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The editor's Indonesian words for the catalogue
// (web/src/lib/i18n/node-copy.ts) are keyed by the English text served here, so
// rewording a label would bring one English line back into the panel without
// anything failing. Every text of every type the file claims has to be in it,
// and a text no node says any more has to leave it.
func TestNodeCopyCoversTheTypesItNames(t *testing.T) {
	contents, err := os.ReadFile("../web/src/lib/i18n/node-copy/id.json")
	if err != nil {
		t.Fatal(err)
	}
	var words struct {
		Shared map[string]string `json:"shared"`
		Types  []string          `json:"types"`
		Nodes  map[string]string `json:"nodes"`
		// The search words of a type, which packs have too: this registry
		// does not load those.
		Words map[string][]string `json:"words"`
	}
	if err := json.Unmarshal(contents, &words); err != nil {
		t.Fatal(err)
	}

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	served, err := json.Marshal(registry.List())
	if err != nil {
		t.Fatal(err)
	}
	var definitions []map[string]any
	if err := json.Unmarshal(served, &definitions); err != nil {
		t.Fatal(err)
	}

	used := map[string]bool{}
	found := map[string]bool{}
	for _, definition := range definitions {
		name := definition["type"].(string)
		covered := slices.Contains(words.Types, name)
		found[name] = true
		for _, text := range copyOf(definition) {
			_, own := words.Nodes[text]
			_, shared := words.Shared[text]
			if covered && !own && !shared {
				t.Errorf("%s says %q, which has no Indonesian text", name, text)
			}
			if shared || (covered && own) {
				used[text] = true
			}
		}
		for _, setting := range asList(definition["sharedSettings"]) {
			for _, text := range readable(setting) {
				if _, shared := words.Shared[text]; !shared {
					t.Errorf("the setting %q every node has is not under shared", text)
				}
			}
		}
	}
	for _, name := range words.Types {
		if !found[name] {
			t.Errorf("the file names %s, which is not a registered type", name)
		}
	}
	for name, list := range words.Words {
		if !found[name] && !strings.HasPrefix(name, "pack.") {
			t.Errorf("there are search words for %s, which is not a registered type", name)
		}
		if len(list) == 0 {
			t.Errorf("%s has an empty list of search words", name)
		}
	}
	// Said by packs, which this registry does not load: the category of the
	// bundled ones, and the field the server adds to one with several resources.
	used["Messaging"], used["Resource"] = true, true
	for _, texts := range []map[string]string{words.Shared, words.Nodes} {
		for text, translated := range texts {
			if !used[text] {
				t.Errorf("no node says %q any more", text)
			}
			if strings.TrimSpace(translated) == "" {
				t.Errorf("%q has an empty Indonesian text", text)
			}
		}
	}
}

// The steps a person meets first explain themselves without the code of an
// expression: most readers never write one, and pick a field instead. The
// JavaScript of a Code step is the exception, since its reader writes code.
func TestTheFirstStepsExplainThemselvesInWords(t *testing.T) {
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, definition := range registry.List() {
		switch definition.Type {
		case "kilasflow.httpRequest", nodes.JSCodeNodeType, nodes.RemoveDuplicatesNodeType, nodes.ExecutionDataNodeType:
		default:
			continue
		}
		seen++
		served, err := json.Marshal(definition)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(served, &fields); err != nil {
			t.Fatal(err)
		}
		for _, text := range copyOf(fields) {
			if (strings.Contains(text, "{{") || strings.Contains(text, "$json")) && !strings.HasPrefix(text, "The body of an async function") {
				t.Errorf("%s explains itself with an expression: %q", definition.Type, text)
			}
		}
	}
	if seen < 4 {
		t.Errorf("only %d of the four steps are registered", seen)
	}
}

// copyOf is what localizeDefinitions translates of a definition.
func copyOf(definition map[string]any) []string {
	var texts []string
	for _, key := range []string{"displayName", "description", "category"} {
		if text, ok := definition[key].(string); ok && text != "" {
			texts = append(texts, text)
		}
	}
	for _, key := range []string{"inputs", "outputs", "parameters", "sharedSettings"} {
		texts = append(texts, readable(definition[key])...)
	}
	return texts
}

func readable(value any) []string {
	var texts []string
	switch typed := value.(type) {
	case []any:
		for _, entry := range typed {
			texts = append(texts, readable(entry)...)
		}
	case map[string]any:
		for key, entry := range typed {
			switch key {
			case "default", "value", "displayOptions":
				continue
			case "displayName", "description", "label", "placeholder", "hint", "multipleValueButtonText", "valuesLabel", "patternHint":
				if text, ok := entry.(string); ok && text != "" {
					texts = append(texts, text)
					continue
				}
			}
			texts = append(texts, readable(entry)...)
		}
	}
	return texts
}

func asList(value any) []any {
	list, _ := value.([]any)
	return list
}
