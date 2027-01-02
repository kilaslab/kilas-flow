package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The data-utility family's server-owned bindings.
const (
	RenameKeysExecutorID      = "core.renameKeys"
	CompareDatasetsExecutorID = "core.compareDatasets"
)

// The data-utility family's node types.
const (
	RenameKeysNodeType      = "kilasflow.renameKeys"
	CompareDatasetsNodeType = "kilasflow.compareDatasets"
)

// Compare Datasets' port names, in the order n8n numbers its outputs: the
// importer resolves an n8n output index through the catalogue's own order, so
// this list is what keeps a wire drawn to "Different" on "Different".
const (
	CompareInputA   = "input1"
	CompareInputB   = "input2"
	CompareOnlyInA  = "onlyInA"
	CompareSame     = "same"
	CompareDiffers  = "different"
	CompareOnlyInB  = "onlyInB"
	compareMaxPairs = 32
)

// Compare Datasets' "when there are differences" choices, as n8n names them.
const (
	CompareResolveBoth    = "includeBoth"
	CompareResolveInputA  = "preferInput1"
	CompareResolveInputB  = "preferInput2"
	compareResolveMixName = "mix"
)

// --- Rename Keys ---------------------------------------------------------------

// renameKeysNode renames fields of each item: a Set node's one trick, kept as
// a node of its own because an imported workflow names it and because "rename
// these three fields" should not need an assignment table.
//
// Its parameters carry n8n's own shape — a fixed collection `keys` whose `key`
// rows hold `currentKey` and `newKey` — so an import is a copy and an export
// writes the same rows back. `patterns` has the renames by regular expression.
func renameKeysNode() node.Definition {
	return node.Definition{
		Type:        RenameKeysNodeType,
		Version:     workflow.V(1),
		DisplayName: "Rename Keys",
		Description: "Renames fields on each item, by name or by a pattern. Dot notation reaches into nested objects.",
		Category:    "Transform",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:key-round"},
		IconColor:   "#0ea5e9",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "keys", Label: "Keys", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add rename"},
				Description: "The renames, applied in order. A field an item does not have is left alone; a new name that already exists is overwritten.",
				Groups: []node.PropertyGroup{{
					Key: "key", Label: "Rename",
					Fields: []node.PropertyDefinition{
						{
							Key: "currentKey", Label: "Current key name", Kind: node.PropertyString, Required: true,
							TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesOne},
							Description: "The field to rename. Dot notation (`a.b`) reaches a nested field.",
						},
						{
							Key: "newKey", Label: "New key name", Kind: node.PropertyString, Required: true,
							Description: "What to call it. Dot notation moves the value into a nested object. An expression is worked out on each item.",
						},
					},
				}},
			},
			{
				Key: "patterns", Label: "Patterns", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add pattern"},
				Description: "Renames every field whose name matches a regular expression. Patterns run in order, after the keys above.",
				Groups: []node.PropertyGroup{{
					Key: "pattern", Label: "Pattern",
					Fields: []node.PropertyDefinition{
						{
							Key: "pattern", Label: "Regular expression", Kind: node.PropertyString, Required: true,
							Description: "What to look for in a name, such as `^old_`, without slashes around it. Only the first match in a name is replaced.",
						},
						{
							Key: "replacement", Label: "Replace with", Kind: node.PropertyString,
							Description: "What to put in place of the match. `$1` is the first group of the pattern. Empty removes the match. A dot stays a dot in the name.",
						},
						{
							Key: "ignoreCase", Label: "Ignore case", Kind: node.PropertyBoolean, Default: false,
							Description: "Match upper and lower case alike.",
						},
						{
							Key: "depth", Label: "Depth", Kind: node.PropertyNumber, Default: -1,
							Description: "How many levels of nested objects to go into. 0 renames top-level fields only, -1 all levels. A list is not a level of its own.",
						},
					},
				}},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     RenameKeysExecutorID,
		Validate:       validateRenameKeysConfiguration,
		ValidateNew:    validateRenameKeysNames,
	}
}

// renameRow is one current-to-new pair. computed has the new name where it is an
// expression, which is worked out on each item.
type renameRow struct {
	current, renamed string
	computed         map[string]any
}

// readRenameRows reads the `keys` collection. An expression-valued collection
// has no rows to read until run time, so it reads as empty here and the
// executor refuses it there.
func readRenameRows(value any) ([]renameRow, error) {
	if value == nil || expression.IsExpression(value) {
		return nil, nil
	}
	collection, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("keys must be a fixed collection of rename rows")
	}
	raw, present := collection["key"]
	if !present {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("keys.key must be a list of rename rows")
	}
	rows := make([]renameRow, 0, len(list))
	for index, entry := range list {
		fields, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("keys.key must be a list of rename rows")
		}
		if err := refuseMarker("A key to rename", fields["currentKey"]); err != nil {
			return nil, err
		}
		row := renameRow{current: strings.TrimSpace(textOf(fields["currentKey"])), renamed: strings.TrimSpace(textOf(fields["newKey"]))}
		if expression.IsExpression(fields["newKey"]) {
			row.computed = map[string]any{"newKey": fields["newKey"]}
		}
		if row.current == "" || row.renamed == "" && row.computed == nil {
			return nil, fmt.Errorf("rename %d needs both a current and a new key name", index+1)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// renamePattern is one rename by regular expression.
type renamePattern struct {
	replacer *expression.Replacer
	// depth is how many levels below the top one it goes, and negative for all.
	depth int
}

// readRenamePatterns reads the `patterns` collection.
func readRenamePatterns(ctx context.Context, value any) ([]renamePattern, error) {
	if value == nil {
		return nil, nil
	}
	malformed := fmt.Errorf("patterns must be a fixed collection of patterns, written out and not computed by an expression")
	collection, ok := value.(map[string]any)
	if !ok || expression.IsExpression(value) {
		return nil, malformed
	}
	raw, present := collection["pattern"]
	if !present {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, malformed
	}
	patterns := make([]renamePattern, 0, len(list))
	for index, entry := range list {
		fields, ok := entry.(map[string]any)
		if !ok {
			return nil, malformed
		}
		for _, field := range fields {
			if expression.IsExpression(field) {
				return nil, fmt.Errorf("pattern %d must be written out, not computed by an expression", index+1)
			}
		}
		source := textOf(fields["pattern"])
		if source == "" {
			return nil, fmt.Errorf("pattern %d needs a regular expression", index+1)
		}
		depth := -1
		if given, set := fields["depth"]; set && given != nil && given != "" {
			if depth, ok = wholeNumber(given); !ok {
				return nil, fmt.Errorf("pattern %d: the depth must be a whole number, 0 for top-level fields only or -1 for all levels", index+1)
			}
		}
		ignoreCase, _ := fields["ignoreCase"].(bool)
		replacer, err := expression.NewReplacer(ctx, source, textOf(fields["replacement"]), ignoreCase)
		if err != nil {
			return nil, fmt.Errorf("pattern %d: %w", index+1, err)
		}
		patterns = append(patterns, renamePattern{replacer: replacer, depth: depth})
	}
	return patterns, nil
}

// apply renames the fields of value and of what is in it, down to depth levels below.
// The new names are worked out before any is given, so that no field is renamed twice.
func (rename renamePattern) apply(value any, depth int, gatherer *runmemory.Gatherer) error {
	switch typed := value.(type) {
	case []any:
		for _, entry := range typed {
			if err := rename.apply(entry, depth, gatherer); err != nil {
				return err
			}
		}
	case map[string]any:
		var changed [][2]string
		for name, inner := range typed {
			made, err := rename.replacer.Replace(name)
			if err != nil {
				return err
			}
			if made != name {
				if err := gatherer.Add(int64(len(made))); err != nil {
					return err
				}
				changed = append(changed, [2]string{name, made})
			}
			if depth != 0 {
				if err := rename.apply(inner, depth-1, gatherer); err != nil {
					return err
				}
			}
		}
		// Of two fields that get the same name, the last by its old name stays.
		sort.Slice(changed, func(a, b int) bool { return changed[a][0] < changed[b][0] })
		values := make([]any, len(changed))
		for index, names := range changed {
			values[index] = typed[names[0]]
			delete(typed, names[0])
		}
		for index, names := range changed {
			typed[names[1]] = values[index]
		}
	}
	return nil
}

func validateRenameKeysConfiguration(n workflow.Node) error {
	patterns, err := readRenamePatterns(context.Background(), n.Parameters["patterns"])
	if err != nil {
		return err
	}
	if expression.IsExpression(n.Parameters["keys"]) {
		return nil
	}
	rows, err := readRenameRows(n.Parameters["keys"])
	if err != nil {
		return err
	}
	if len(rows)+len(patterns) == 0 {
		return fmt.Errorf("a rename needs at least one key to rename, or a pattern")
	}
	return nil
}

// validateRenameKeysNames refuses what no field is called: such a row renamed nothing.
func validateRenameKeysNames(n workflow.Node) error {
	collection, _ := n.Parameters["keys"].(map[string]any)
	list, _ := collection["key"].([]any)
	for _, entry := range list {
		fields, _ := entry.(map[string]any)
		if err := refuseExpression("A key to rename", fields["currentKey"]); err != nil {
			return err
		}
		if err := refuseBraces("New key name", fields["newKey"]); err != nil {
			return err
		}
	}
	return nil
}

func executeRenameKeys(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if expression.IsExpression(ir.Parameters["keys"]) {
		return nil, fmt.Errorf("node %q: the rename list must be written out, not computed by an expression", ir.Name)
	}
	rows, err := readRenameRows(ir.Parameters["keys"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	patterns, err := readRenamePatterns(ctx, ir.Parameters["patterns"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if len(rows)+len(patterns) == 0 {
		return nil, fmt.Errorf("node %q: a rename needs at least one key to rename, or a pattern", ir.Name)
	}

	for index := range rows {
		rows[index].current = fieldName(rows[index].current, input["main"])
	}
	gatherer := runmemory.Gatherer{Context: ctx}
	renamed := make([]workflow.Item, 0, len(input["main"]))
	for index, item := range input["main"] {
		// cloneItem keeps the binary attachments and the provenance: a renamed
		// item is the same item, which is what lets a later reach-back find
		// the one it came from.
		built := cloneItem(item)
		if built.JSON == nil {
			built.JSON = map[string]any{}
		}
		for _, row := range rows {
			if row.computed != nil {
				resolved, err := expression.Resolve(row.computed, expressionContext(item, input, request, index))
				if err != nil {
					return nil, fmt.Errorf("node %q: %w", ir.Name, err)
				}
				if row.renamed = strings.TrimSpace(textValue(resolved["newKey"], "")); row.renamed == "" {
					return nil, fmt.Errorf("node %q: the new name of %q came to nothing for item %d", ir.Name, row.current, index+1)
				}
			}
			value, found := lookupPath(built.JSON, row.current)
			if !found || row.current == row.renamed {
				continue
			}
			unsetPath(built.JSON, row.current)
			if err := setPath(built.JSON, row.renamed, value); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		}
		for _, pattern := range patterns {
			if err := pattern.apply(built.JSON, pattern.depth, &gatherer); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		}
		renamed = append(renamed, built)
	}
	return workflow.NodeOutput{renamed}, nil
}

// lookupPath reads a dotted path and says whether it was there, which a nil
// result cannot: a field holding null exists and is renamed like any other.
//
// A field whose own name has the dot comes first, as in n8n: the column "No. HP"
// of a spreadsheet is that field, not " HP" inside an object "No".
func lookupPath(object map[string]any, path string) (any, bool) {
	if value, found := object[path]; found || !strings.ContainsAny(path, ".[") {
		return value, found
	}
	value, found := lookupNames(object, splitPath(path))
	if !found && strings.Contains(path, "[") {
		// A field that is itself called choices[0].
		return lookupNames(object, strings.Split(path, "."))
	}
	return value, found
}

func lookupNames(object map[string]any, names []string) (any, bool) {
	current, found := any(object), false
	for _, name := range names {
		if current, found = stepInto(current, name); !found {
			return nil, false
		}
	}
	return current, true
}

// setPath writes a value at a dotted path, creating the objects on the way. An
// intermediate that is not an object is replaced by one: the caller asked for
// a value at that path, and a path through a string has no other reading. A field
// that has the whole path as its name is the one that is written, as lookupPath
// reads it.
func setPath(object map[string]any, path string, value any) error {
	if _, found := object[path]; found {
		object[path] = value
		return nil
	}
	if strings.Count(path, ".") >= maxPathDepth {
		return tooDeep(path)
	}
	segments := strings.Split(path, ".")
	current := object
	for _, segment := range segments[:len(segments)-1] {
		next, ok := current[segment].(map[string]any)
		if !ok {
			next = map[string]any{}
			current[segment] = next
		}
		current = next
	}
	current[segments[len(segments)-1]] = value
	return nil
}

func tooDeep(path string) error {
	return fmt.Errorf("the field name %q names more than %d fields inside one another; use a shorter one", truncateUTF8(path, 40), maxPathDepth)
}

// maxPathDepth bounds the objects one dotted name makes, as the expression
// language bounds what is written in it: the name may come from data, and
// everything that reads the item goes into it object by object.
const maxPathDepth = 1000

// unsetPath removes the value at a dotted path and leaves the objects that held
// it, empty or not, where they are.
func unsetPath(object map[string]any, path string) {
	if _, found := object[path]; found {
		delete(object, path)
		return
	}
	names := splitPath(path)
	if _, found := lookupNames(object, names); !found {
		names = strings.Split(path, ".")
	}
	current, last := any(object), names[len(names)-1]
	for _, name := range names[:len(names)-1] {
		current, _ = stepInto(current, name)
	}
	switch typed := current.(type) {
	case map[string]any:
		delete(typed, last)
	case []any:
		// The others keep their places.
		if place, isPlace := placeOf(last); isPlace && place < len(typed) {
			typed[place] = nil
		}
	}
}

// --- Compare Datasets ----------------------------------------------------------

// compareDatasetsNode splits two streams by what they have in common: items
// only in A, items the two agree on, items they disagree on, and items only in
// B. It is Merge's keep-matches and keep-non-matches modes with the remainder
// sorted rather than thrown away.
func compareDatasetsNode() node.Definition {
	return node.Definition{
		Type:        CompareDatasetsNodeType,
		Version:     workflow.V(1),
		DisplayName: "Compare Datasets",
		Description: "Compares two item streams by matching fields and sorts every item into: in A only, same, different, or in B only.",
		Category:    "Transform",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:git-compare"},
		IconColor:   "#f59e0b",
		Inputs: []workflow.Port{
			{Name: CompareInputA, DisplayName: "Input A", Kind: workflow.ConnectionMain},
			{Name: CompareInputB, DisplayName: "Input B", Kind: workflow.ConnectionMain},
		},
		Outputs: []workflow.Port{
			{Name: CompareOnlyInA, DisplayName: "In A only", Kind: workflow.ConnectionMain},
			{Name: CompareSame, DisplayName: "Same", Kind: workflow.ConnectionMain},
			{Name: CompareDiffers, DisplayName: "Different", Kind: workflow.ConnectionMain},
			{Name: CompareOnlyInB, DisplayName: "In B only", Kind: workflow.ConnectionMain},
		},
		Parameters: []node.PropertyDefinition{
			{
				Key: "mergeByFields", Label: "Fields to match", Kind: node.PropertyFixedCollection, Required: true,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add fields to match"},
				Description: "Pairs of fields that must be equal for an A item and a B item to be the same record. Dot notation reaches nested fields.",
				Groups: []node.PropertyGroup{{
					Key: "values", Label: "Fields to match",
					Fields: []node.PropertyDefinition{
						{Key: "field1", Label: "Input A field", Kind: node.PropertyString, Required: true, TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesOne}},
						{Key: "field2", Label: "Input B field", Kind: node.PropertyString, Required: true, TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesOne}},
					},
				}},
			},
			{
				Key: "resolve", Label: "When there are differences", Kind: node.PropertyOptions, Default: CompareResolveBoth,
				Options: []node.PropertyOption{
					{Label: "Include both versions", Value: CompareResolveBoth},
					{Label: "Use Input A version", Value: CompareResolveInputA},
					{Label: "Use Input B version", Value: CompareResolveInputB},
				},
				Description: "What the Different output carries for a matched pair that disagrees: a report of both versions, or the whole item from one input.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "skipFields", Label: "Fields to skip comparing", Kind: node.PropertyString,
						TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
						Description: "Comma-separated field names left out of the comparison, so a changing timestamp does not make every pair different.",
					},
					{
						Key: "disableDotNotation", Label: "Disable dot notation", Kind: node.PropertyBoolean, Default: false,
						Description: "On, a field named `a.b` is a field whose name contains a dot rather than a path into `a`.",
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     CompareDatasetsExecutorID,
		Validate:       validateCompareDatasetsConfiguration,
		ValidateNew:    validateCompareDatasetsNames,
		// What could not be compared is not in A only.
		FailedItemOutput: workflow.FailedItemDropped,
		// Each side is compared with the whole of the other: handed one item
		// at a time, nothing would ever have a partner.
		WholeBatch: true,
	}
}

// comparePair is one pair of fields an A item and a B item must agree on.
type comparePair struct{ a, b string }

func readComparePairs(value any) ([]comparePair, error) {
	rows, err := fixedCollectionRows(value, "mergeByFields", "match")
	if err != nil {
		return nil, err
	}
	pairs := make([]comparePair, 0, len(rows))
	for index, row := range rows {
		for _, side := range []string{"field1", "field2"} {
			if err := refuseMarker("A field to match", row[side]); err != nil {
				return nil, err
			}
		}
		pair := comparePair{a: strings.TrimSpace(textOf(row["field1"])), b: strings.TrimSpace(textOf(row["field2"]))}
		if pair.a == "" || pair.b == "" {
			return nil, fmt.Errorf("fields to match %d needs a field name on both inputs", index+1)
		}
		pairs = append(pairs, pair)
	}
	return pairs, nil
}

// compareOptions reads the options collection. A missing or malformed one is
// the defaults.
func compareOptions(parameters map[string]any, streams ...[]workflow.Item) (skip []string, dotNotation bool) {
	options, _ := parameters["options"].(map[string]any)
	if text, ok := options["skipFields"].(string); ok {
		skip = fieldNames(text, streams...)
	}
	disabled, _ := options["disableDotNotation"].(bool)
	return skip, !disabled
}

func validateCompareDatasetsConfiguration(n workflow.Node) error {
	if expression.IsExpression(n.Parameters["mergeByFields"]) {
		return nil
	}
	pairs, err := readComparePairs(n.Parameters["mergeByFields"])
	if err != nil {
		return err
	}
	if len(pairs) == 0 {
		return fmt.Errorf("comparing datasets needs at least one pair of fields to match")
	}
	if len(pairs) > compareMaxPairs {
		return fmt.Errorf("comparing datasets matches on at most %d field pairs", compareMaxPairs)
	}
	switch resolve := textOf(n.Parameters["resolve"]); resolve {
	case "", CompareResolveBoth, CompareResolveInputA, CompareResolveInputB:
	case compareResolveMixName:
		return fmt.Errorf("using a mix of versions for the differing fields is not supported: choose Input A's version, Input B's version, or both")
	default:
		return fmt.Errorf("resolve %q is not supported", resolve)
	}
	return nil
}

func validateCompareDatasetsNames(n workflow.Node) error {
	if expression.IsExpression(n.Parameters["mergeByFields"]) {
		return nil
	}
	pairs, err := readComparePairs(n.Parameters["mergeByFields"])
	if err != nil {
		return err
	}
	for _, pair := range pairs {
		for _, name := range []string{pair.a, pair.b} {
			if err := refuseExpression("A field to match", name); err != nil {
				return err
			}
		}
	}
	options, _ := n.Parameters["options"].(map[string]any)
	return refuseExpression("Fields to skip comparing", options["skipFields"])
}

// compareKey renders the values of the fields an item is matched on, or false
// when one is missing: a missing field is not a value that happens to equal
// another missing field.
func compareKey(item workflow.Item, fields []string, dotNotation bool) (string, bool) {
	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		value, found := compareField(item.JSON, field, dotNotation)
		if !found || value == nil {
			return "", false
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return "", false
		}
		parts = append(parts, string(encoded))
	}
	return strings.Join(parts, "\x00"), true
}

func compareField(object map[string]any, field string, dotNotation bool) (any, bool) {
	if !dotNotation {
		value, found := object[field]
		return value, found
	}
	return lookupPath(object, field)
}

func removeCompareField(object map[string]any, field string, dotNotation bool) {
	if !dotNotation {
		delete(object, field)
		return
	}
	unsetPath(object, field)
}

// executeCompareDatasets sorts the two inputs into the four outputs.
//
// Pairing is one to one and in order: an A item takes the first B item that
// shares its key and has not been taken yet, so two A items with the same key
// pair with two B items rather than both claiming the first. What is left of A
// is "in A only"; what is left of B is "in B only". Ordering is A's order for
// the first three outputs and B's for the last, so the result never depends on
// map iteration.
func executeCompareDatasets(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ir, err := batchParameters(ir, input, request, compareDatasetsNode, "resolve")
	if err != nil {
		return nil, err
	}
	if err := validateCompareDatasetsConfiguration(workflow.Node{Parameters: ir.Parameters}); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	pairs, err := readComparePairs(ir.Parameters["mergeByFields"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	skip, dotNotation := compareOptions(ir.Parameters, input[CompareInputA], input[CompareInputB])
	resolve := defaultString(textOf(ir.Parameters["resolve"]), CompareResolveBoth)

	fieldsA := make([]string, len(pairs))
	fieldsB := make([]string, len(pairs))
	for index, pair := range pairs {
		pairs[index] = comparePair{fieldName(pair.a, input[CompareInputA]), fieldName(pair.b, input[CompareInputB])}
		fieldsA[index], fieldsB[index] = pairs[index].a, pairs[index].b
	}

	itemsA, itemsB := input[CompareInputA], input[CompareInputB]
	// B's candidates by key, each key's items in B's own order.
	candidates := map[string][]int{}
	for index, item := range itemsB {
		if key, ok := compareKey(item, fieldsB, dotNotation); ok {
			candidates[key] = append(candidates[key], index)
		}
	}
	taken := make([]bool, len(itemsB))

	gatherer := runmemory.Gatherer{Context: ctx}
	onlyA, same, different, onlyB := []workflow.Item{}, []workflow.Item{}, []workflow.Item{}, []workflow.Item{}
	for indexA, itemA := range itemsA {
		key, keyed := compareKey(itemA, fieldsA, dotNotation)
		partner := -1
		if keyed {
			if queue := candidates[key]; len(queue) > 0 {
				partner, candidates[key] = queue[0], queue[1:]
			}
		}
		if partner < 0 {
			onlyA = append(onlyA, passItem(itemA))
			continue
		}
		taken[partner] = true
		itemB := itemsB[partner]

		sameFields, differing := compareRecords(itemA, itemB, fieldsA, fieldsB, skip, dotNotation)
		if len(differing) == 0 {
			same = append(same, passItem(itemA))
			continue
		}
		// An item of its own for each pair, with a small object for each field that
		// differs: more than the two rows it is made from.
		built := differenceItem(ir, indexA, itemA, itemB, pairs, sameFields, differing, resolve, dotNotation)
		if err := gatherer.Add(runmemory.ItemOf(0) - runmemory.MapOf(0) + copiedBytes(built.JSON)); err != nil {
			return nil, err
		}
		different = append(different, built)
	}
	for index, item := range itemsB {
		if !taken[index] {
			onlyB = append(onlyB, passItem(item))
		}
	}
	// The order is the definition's: In A only, Same, Different, In B only.
	return workflow.NodeOutput{onlyA, same, different, onlyB}, nil
}

// compareRecords compares what two matched items hold besides the fields they
// were matched on, one top-level field at a time. A field only one side has is
// a difference, with null standing for the side that lacks it.
func compareRecords(itemA, itemB workflow.Item, fieldsA, fieldsB, skip []string, dotNotation bool) (same map[string]any, different map[string]map[string]any) {
	restA, restB := cloneMap(itemA.JSON), cloneMap(itemB.JSON)
	for _, field := range fieldsA {
		removeCompareField(restA, field, dotNotation)
	}
	for _, field := range fieldsB {
		removeCompareField(restB, field, dotNotation)
	}
	for _, field := range skip {
		removeCompareField(restA, field, dotNotation)
		removeCompareField(restB, field, dotNotation)
	}

	names := map[string]bool{}
	for name := range restA {
		names[name] = true
	}
	for name := range restB {
		names[name] = true
	}
	ordered := make([]string, 0, len(names))
	for name := range names {
		ordered = append(ordered, name)
	}
	sort.Strings(ordered)

	same, different = map[string]any{}, map[string]map[string]any{}
	for _, name := range ordered {
		valueA, inA := restA[name]
		valueB, inB := restB[name]
		if inA && inB && jsonEqual(valueA, valueB) {
			same[name] = valueA
			continue
		}
		different[name] = map[string]any{"inputA": valueA, "inputB": valueB}
	}
	return same, different
}

// jsonEqual compares two values the way they would be compared once written:
// object keys in any order, and 1 equal to 1.0.
func jsonEqual(a, b any) bool {
	encodedA, errA := json.Marshal(a)
	encodedB, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(encodedA) == string(encodedB)
}

// copiedBytes is what cloneValue's copy of a value takes: its objects and lists,
// while the texts and numbers in them are shared with the source.
func copiedBytes(value any) int64 {
	switch typed := value.(type) {
	case map[string]any:
		size := runmemory.MapOf(len(typed))
		for _, field := range typed {
			size += copiedBytes(field)
		}
		return size
	case []any:
		size := int64(0)
		for _, element := range typed {
			size += 16 + copiedBytes(element) // 16 bytes hold any value or point to it
		}
		return size
	default:
		return 0
	}
}

// differenceItem builds one item of the Different output.
func differenceItem(ir workflow.IRNode, indexA int, itemA, itemB workflow.Item, pairs []comparePair, same map[string]any, differing map[string]map[string]any, resolve string, dotNotation bool) workflow.Item {
	var built workflow.Item
	switch resolve {
	case CompareResolveInputA:
		built = cloneItem(itemA)
	case CompareResolveInputB:
		built = cloneItem(itemB)
		built.Paired = nil
	default:
		keys := make(map[string]any, len(pairs))
		for _, pair := range pairs {
			if value, found := compareField(itemA.JSON, pair.a, dotNotation); found {
				keys[pair.a] = cloneValue(value)
			}
		}
		differences := make(map[string]any, len(differing))
		for name, versions := range differing {
			differences[name] = map[string]any{
				"inputA": cloneValue(versions["inputA"]), "inputB": cloneValue(versions["inputB"]),
			}
		}
		built = workflow.Item{JSON: map[string]any{
			"keys": keys, "same": cloneMap(same), "different": differences,
		}}
		if itemA.Binary != nil {
			built.Binary = cloneItem(itemA).Binary
		}
	}
	// A different pair descends from its A item, which the runner cannot infer
	// because the output has fewer items than the input.
	if built.Paired == nil {
		built.Paired = &workflow.PairedItem{SourceNodeID: ir.ID, SourcePort: CompareInputA, ItemIndex: indexA}
		if itemA.Paired != nil && !itemA.Paired.Lost {
			inherited := *itemA.Paired
			built.Paired = &inherited
		} else if itemA.Paired != nil {
			// The origin was lost upstream; the hop to the A item is not.
			built.Paired.From = itemA.Paired.From
		}
	}
	return built
}
