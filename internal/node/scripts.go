package node

import (
	"fmt"

	propertypkg "github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Scripts follow the Code node.
//
// An operator who denies Code (JavaScript) wants no customer's JavaScript on the
// server, and Code is not the only node that runs it: a Sort takes a comparator,
// an agent's Code Tool a function, an imported Code node its old source. So the
// rule is about the script and not about the node: where the Code node of a
// language is hidden from a tenant, no built-in runs that tenant's script in it.
//
// Nothing new is declared for it. A parameter that holds a script already asks
// for a code editor in its language, and that is what is read here, so a new node
// with a script field is covered by having the field. The nodes package adds the
// last gate, in front of the JavaScript engine itself.
//
//   - A node that is nothing without its script (the Code Tool) is hidden with the
//     Code node, as a tool form is hidden with its base.
//   - Any other keeps working in every configuration that shows no script. One that
//     shows it is refused as node.not_available, at compile and therefore at
//     activation and at the worker's claim too.
//
// An {{ expression }} is not a script. Neither is a field of a pack or of a
// community node: those are the operator's to hand out, with packs.visible_to.

// ScriptNodeTypes names, for each language a tenant's script may run in, the
// node type whose availability decides over it. The nodes package holds the same
// strings; a test there pins the two together. Python is not here: no node but its
// own runs it.
var ScriptNodeTypes = map[EditorLanguage]string{
	EditorLanguageJavaScript: "kilasflow.jsCode",
	EditorLanguageGo:         "kilasflow.code",
}

// scriptLanguages words a language for a message.
var scriptLanguages = map[EditorLanguage]string{
	EditorLanguageJavaScript: "JavaScript",
	EditorLanguageGo:         "Go",
}

// scriptNodeType is the type that decides over the script a parameter holds, or
// "" for a parameter that holds none.
func scriptNodeType(declared PropertyDefinition) string {
	if declared.TypeOptions == nil || declared.TypeOptions.Editor != EditorCode {
		return ""
	}
	return ScriptNodeTypes[declared.TypeOptions.EditorLanguage]
}

// wholeScript is the type a built-in follows because it is nothing without its
// script: a fresh one must have it. It is "" for any other node.
func wholeScript(definition Definition) string {
	filled := propertypkg.WithDefaults(definition.Parameters, nil)
	for _, declared := range definition.Parameters {
		if scriptType := scriptNodeType(declared); scriptType != "" && declared.Required &&
			propertypkg.VisibleProperty(declared, filled, definition.Version.String()) {
			return scriptType
		}
	}
	return ""
}

// withheldScript names the parameter that keeps a tenant from running a node so
// configured, and says why, or answers "" twice.
func (resolved resolvedAvailability) withheldScript(definition Definition, parameters map[string]any, version string) (key, reason string) {
	filled := propertypkg.WithDefaults(definition.Parameters, parameters)
	for _, declared := range definition.Parameters {
		scriptType := scriptNodeType(declared)
		if scriptType == "" || !resolved.hides(scriptType) {
			continue
		}
		// A field left empty runs nothing; the node's own check says what it needs.
		if source := filled[declared.Key]; source == nil || source == "" {
			continue
		}
		if propertypkg.VisibleProperty(declared, filled, version) {
			return declared.Key, fmt.Sprintf("node type %q runs %s here (%s), and %s is not available to this workspace",
				definition.Type, scriptLanguages[declared.TypeOptions.EditorLanguage], declared.Label, scriptLanguages[declared.TypeOptions.EditorLanguage])
		}
	}
	return "", ""
}

// hidesScripts reports whether the rules withhold any script language.
func (resolved resolvedAvailability) hidesScripts() bool {
	for _, scriptType := range ScriptNodeTypes {
		if resolved.hides(scriptType) {
			return true
		}
	}
	return false
}

// withoutWithheldScripts takes the choices that lead to a withheld script out of
// a definition the catalogue is about to hand out, such as Sort's "Code". The
// field itself stays, so a workflow saved before still shows what it holds.
// definition's options must be the caller's own copy.
func (resolved resolvedAvailability) withoutWithheldScripts(definition Definition) Definition {
	for _, declared := range definition.Parameters {
		scriptType := scriptNodeType(declared)
		if scriptType == "" || !resolved.hides(scriptType) || len(declared.VisibleWhen) != 1 {
			continue
		}
		shownBy := declared.VisibleWhen[0]
		for index, choice := range definition.Parameters {
			if choice.Key != shownBy.Key {
				continue
			}
			kept := make([]PropertyOption, 0, len(choice.Options))
			for _, option := range choice.Options {
				if option.Value != shownBy.Equals {
					kept = append(kept, option)
				}
			}
			definition.Parameters[index].Options = kept
		}
	}
	return definition
}

// withheld is what the compiler asks about a node of this definition, or nil when
// the tenant may run every script; see workflow.NodeDefinition.Withheld.
func (view TenantView) withheld(nodeType string, version workflow.TypeVersion) func(map[string]any, workflow.TypeVersion) (string, string) {
	if view.registry == nil || !view.rules.hidesScripts() {
		return nil
	}
	definition, found := view.registry.Resolve(nodeType, version)
	if !found || definition.Source != SourceBuiltin {
		return nil
	}
	return func(parameters map[string]any, typeVersion workflow.TypeVersion) (string, string) {
		return view.rules.withheldScript(definition, parameters, typeVersion.String())
	}
}
