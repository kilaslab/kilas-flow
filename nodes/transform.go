package nodes

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The data-shaping family's server-owned bindings.
const (
	AggregateExecutorID        = "core.aggregate"
	SortExecutorID             = "core.sort"
	SplitOutExecutorID         = "core.splitOut"
	SummarizeExecutorID        = "core.summarize"
	RemoveDuplicatesExecutorID = "core.removeDuplicates"
)

// The data-shaping family's node types.
const (
	AggregateNodeType        = "kilasflow.aggregate"
	SortNodeType             = "kilasflow.sort"
	SplitOutNodeType         = "kilasflow.splitOut"
	SummarizeNodeType        = "kilasflow.summarize"
	RemoveDuplicatesNodeType = "kilasflow.removeDuplicates"
)

// --- Aggregate ---------------------------------------------------------------

// Which fields of an item Aggregate puts in its list of whole items.
const (
	aggregateEveryField     = "allFields"
	aggregateSelectedFields = "selectedFields"
	aggregateFieldsExcept   = "allFieldsExcept"
)

// aggregateNode collapses a stream into one item.
//
// It is Split Out's inverse, and the two were written together so the round
// trip is testable in one fixture.
func aggregateNode() node.Definition {
	individually := []node.VisibilityCondition{{Key: "aggregate", Equals: "aggregateIndividualFields"}}
	wholeItems := []node.VisibilityCondition{{Key: "aggregate", Equals: "aggregateAllItemData"}}
	return node.Definition{
		Type:        AggregateNodeType,
		Version:     workflow.V(1),
		DisplayName: "Aggregate",
		Description: "Collapses many items into one, gathering a field or whole items into a list.",
		Category:    "Transform",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:group"},
		IconColor:   "#0ea5e9",
		Subtitle:    "{{ $parameter.aggregate }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "aggregate", Label: "Aggregate", Kind: node.PropertyOptions, Default: "aggregateIndividualFields",
				Options: []node.PropertyOption{
					{Label: "Individual fields", Value: "aggregateIndividualFields"},
					{Label: "All item data (into a single list)", Value: "aggregateAllItemData"},
				},
			},
			{
				Key: "fieldsToAggregate", Label: "Fields to aggregate", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
				Description: "Comma-separated field names. Each becomes a list on the single output item.",
				VisibleWhen: individually,
			},
			{
				Key: "outputNames", Label: "Output field names", Kind: node.PropertyString,
				Description: "What to call each list: one name for each field, in the same order, with commas between them. " +
					"A list without a name here is called after its field. `a.b` puts the list in the field b of an object a.",
				VisibleWhen: individually,
			},
			{
				Key: "mergeLists", Label: "Merge lists", Kind: node.PropertyBoolean, Default: false,
				Description: "Where a field holds a list, put its elements in the output list, in place of the list itself.",
				VisibleWhen: individually,
			},
			{
				Key: "keepMissing", Label: "Keep missing values", Kind: node.PropertyBoolean, Default: false,
				Description: "Put a null in the list for an item whose field is missing or null, so that every list is as long as the items. Off, such an item adds nothing.",
				VisibleWhen: individually,
			},
			{
				Key: "dotNotation", Label: "Support dot notation", Kind: node.PropertyBoolean, Default: true,
				Description: "On, `a.b` is the field b of an object a, and `a[0]` the first entry of a list. Off, it is a field whose name contains a dot.",
				VisibleWhen: individually,
			},
			{
				Key: "destinationFieldName", Label: "Put output in field", Kind: node.PropertyString, Default: "data",
				VisibleWhen: wholeItems,
			},
			{
				Key: "itemFields", Label: "Fields of each item", Kind: node.PropertyOptions, Default: aggregateEveryField,
				Options: []node.PropertyOption{
					{Label: "All fields", Value: aggregateEveryField},
					{Label: "Selected fields", Value: aggregateSelectedFields},
					{Label: "All fields except", Value: aggregateFieldsExcept},
				},
				Description: "Which fields of an item go into the list. An item with none of them is left out.",
				VisibleWhen: wholeItems,
			},
			{
				Key: "itemFieldNames", Label: "Field names", Kind: node.PropertyString,
				Description: "Comma-separated names of the fields to take, or to leave out. Whole fields only: a name does not reach into an object.",
				VisibleWhen: []node.VisibilityCondition{
					{Key: "aggregate", Equals: "aggregateAllItemData"},
					{Key: "itemFields", Equals: aggregateSelectedFields}, {Key: "itemFields", Equals: aggregateFieldsExcept},
				},
			},
			{
				Key: "includeFiles", Label: "Include files", Kind: node.PropertyBoolean, Default: false,
				Description: "Put the files of all items on the output item. When several have the same name, the next ones are called data_1, data_2 and so on.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     AggregateExecutorID,
		Validate:       validateAggregateConfiguration,
		ValidateNew:    validateAggregateNames,
		// Aggregate folds its batch into one item: split into one-item calls
		// to tolerate failures item by item, it would fold each item alone.
		WholeBatch: true,
	}
}

func validateAggregateConfiguration(n workflow.Node) error {
	switch mode := textOf(n.Parameters["aggregate"]); mode {
	case "", "aggregateIndividualFields":
		if err := refuseMarker("Fields to aggregate", n.Parameters["fieldsToAggregate"]); err != nil {
			return err
		}
		if len(splitFieldList(textOf(n.Parameters["fieldsToAggregate"]))) == 0 {
			return fmt.Errorf("aggregating individual fields needs at least one field name")
		}
	case "aggregateAllItemData":
		switch fields := textOf(n.Parameters["itemFields"]); fields {
		case "", aggregateEveryField:
		case aggregateSelectedFields, aggregateFieldsExcept:
			if err := refuseExpression("Field names", n.Parameters["itemFieldNames"]); err != nil {
				return err
			}
			if len(splitFieldList(textOf(n.Parameters["itemFieldNames"]))) == 0 {
				return fmt.Errorf("choosing the fields of each item needs at least one field name")
			}
		default:
			return fmt.Errorf("fields of each item %q is not supported", fields)
		}
	default:
		return fmt.Errorf("aggregate %q is not supported", mode)
	}
	return nil
}

func executeAggregate(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ir, err := batchParameters(ir, input, request, aggregateNode, "aggregate", "outputNames", "mergeLists", "keepMissing", "dotNotation",
		"destinationFieldName", "itemFields", "includeFiles")
	if err != nil {
		return nil, err
	}
	items := input["main"]
	built := workflow.Item{JSON: map[string]any{}}
	if ir.Parameters["includeFiles"] == true {
		if built.Binary, err = filesOfAll(ctx, items); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}

	if textOf(ir.Parameters["aggregate"]) == "aggregateAllItemData" {
		destination := defaultString(textOf(ir.Parameters["destinationFieldName"]), "data")
		gathered, err := aggregateItems(ctx, ir.Parameters, items)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		built.JSON[destination], built.Paired = gathered, madeFrom(items)
		return workflow.NodeOutput{{built}}, nil
	}

	fields := fieldNames(textOf(ir.Parameters["fieldsToAggregate"]), items)
	dotted := ir.Parameters["dotNotation"] != false
	names, err := aggregateNames(fields, textOf(ir.Parameters["outputNames"]), dotted, items)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	keepMissing, mergeLists := ir.Parameters["keepMissing"] == true, ir.Parameters["mergeLists"] == true
	gatherer := runmemory.Gatherer{Context: ctx}
	for position, field := range fields {
		gathered := make([]any, 0, len(items))
		for _, item := range items {
			value := item.JSON[field]
			if dotted {
				value = itemPath(item.JSON, field)
			}
			// A field an item does not have contributes nothing rather than a
			// null, unless the author asks for lists that stay side by side.
			if value == nil && !keepMissing {
				continue
			}
			if list, isList := value.([]any); isList && mergeLists {
				if err := gatherer.Add(int64(len(list)) * anyBytes); err != nil {
					return nil, fmt.Errorf("node %q: %w", ir.Name, err)
				}
				gathered = append(gathered, list...)
				continue
			}
			gathered = append(gathered, value)
		}
		if err := writeField(built.JSON, names[position].name, gathered, dotted && names[position].given); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	built.Paired = madeFrom(items)
	return workflow.NodeOutput{{built}}, nil
}

// madeFrom is the lineage of an item made of all these, as a Merge records it: a
// later $('Form').item finds the one item of Form that they all descend from, and
// is refused where there are several. Nil leaves it to the runner, which has the
// answer for a single item.
func madeFrom(items []workflow.Item) *workflow.PairedItem {
	if len(items) < 2 {
		return nil
	}
	hops := make([]workflow.ItemRef, 0, len(items))
	for _, item := range items {
		if item.Paired == nil || len(item.Paired.From) == 0 {
			return nil
		}
		hops = append(hops, item.Paired.From...)
	}
	return &workflow.PairedItem{Lost: true, From: hops}
}

// anyBytes is what one element of a list takes besides its value.
const anyBytes = int64(unsafe.Sizeof(any(nil)))

// aggregateName is what a list is called, and whether the author said so. Only
// such a name may reach into an object: a column called "No. HP" stays one field.
type aggregateName struct {
	name  string
	given bool
}

// aggregateNames is the name of each field's list. Two lists of one name are
// refused when a name was given: the first would be gone without a word.
func aggregateNames(fields []string, given string, dotted bool, items []workflow.Item) ([]aggregateName, error) {
	own := strings.Split(given, ",")
	names := make([]aggregateName, len(fields))
	taken := make(map[string]bool, len(fields))
	for position, field := range fields {
		switch {
		case position < len(own) && strings.TrimSpace(own[position]) != "":
			names[position] = aggregateName{strings.TrimSpace(own[position]), true}
		case dotted:
			names[position].name = producedName(field, items)
		default:
			names[position].name = field
		}
		if name := names[position].name; taken[name] && strings.Trim(given, ", ") != "" {
			return nil, fmt.Errorf("two lists are called %q: give each one a name of its own in Output field names", name)
		}
		taken[names[position].name] = true
	}
	return names, nil
}

// aggregateItems is the list of the items' data, whole or some of its fields.
func aggregateItems(ctx context.Context, parameters map[string]any, items []workflow.Item) ([]any, error) {
	gathered := make([]any, 0, len(items))
	choice := textOf(parameters["itemFields"])
	if choice != aggregateSelectedFields && choice != aggregateFieldsExcept {
		for _, item := range items {
			gathered = append(gathered, item.JSON)
		}
		return gathered, nil
	}
	names := fieldNames(textOf(parameters["itemFieldNames"]), items)
	gatherer := runmemory.Gatherer{Context: ctx}
	for _, item := range items {
		kept := map[string]any{}
		if choice == aggregateSelectedFields {
			for _, name := range names {
				if value, found := item.JSON[name]; found {
					kept[name] = value
				}
			}
		} else {
			for name, value := range item.JSON {
				if !slices.Contains(names, name) {
					kept[name] = value
				}
			}
		}
		if len(kept) == 0 {
			continue
		}
		if err := gatherer.Add(runmemory.ItemOf(len(kept))); err != nil {
			return nil, err
		}
		gathered = append(gathered, kept)
	}
	return gathered, nil
}

// filesOfAll is the files of all the items in one list. A name that is taken
// gets a number after it, so that no file is lost to another.
func filesOfAll(ctx context.Context, items []workflow.Item) (map[string]workflow.BinaryRef, error) {
	count := 0
	for _, item := range items {
		count += len(item.Binary)
	}
	if count == 0 {
		return nil, nil
	}
	if err := runmemory.Gather(ctx, runmemory.FilesOf(count)); err != nil {
		return nil, err
	}
	files, next := make(map[string]workflow.BinaryRef, count), map[string]int{}
	for _, item := range items {
		for _, key := range slices.Sorted(maps.Keys(item.Binary)) {
			name := key
			for _, taken := files[name]; taken; _, taken = files[name] {
				next[key]++
				name = fmt.Sprintf("%s_%d", key, next[key])
			}
			files[name] = item.Binary[key]
		}
	}
	return files, nil
}

// --- Split Out ---------------------------------------------------------------

// What a split does with a field that holds one object, and with it how it reads
// a path and a null.
const ()

// splitOutNode turns a list on one item into many items.
func splitOutNode() node.Definition {
	return node.Definition{
		Type:        SplitOutNodeType,
		Version:     workflow.V(1),
		DisplayName: "Split Out",
		Description: "Turns a list field into one item per element.",
		Category:    "Transform",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:ungroup"},
		IconColor:   "#0ea5e9",
		Subtitle:    "{{ $parameter.fieldToSplitOut }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "fieldToSplitOut", Label: "Fields to split out", Kind: node.PropertyString, Required: true,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
				Description: "The list field to split, or several with commas between them, which are split side by side. Of an object, its values are split. Dot notation reaches into nested objects.",
			},
			{
				Key: "include", Label: "Include", Kind: node.PropertyOptions, Default: "noOtherFields",
				Options: []node.PropertyOption{
					{Label: "No other fields", Value: "noOtherFields"},
					{Label: "All other fields", Value: "allOtherFields"},
					{Label: "Selected other fields", Value: "selectedOtherFields"},
				},
				Description: "Which of the source item's other fields each split item carries.",
			},
			{
				Key: "fieldsToInclude", Label: "Fields to include", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
				VisibleWhen: []node.VisibilityCondition{{Key: "include", Equals: "selectedOtherFields"}},
			},
			{
				Key: "destinationFieldName", Label: "Destination field name", Kind: node.PropertyString,
				Description: "Where a non-object element lands on the output item: one name for each field to split. Empty uses the source field's own name.",
			},
			{
				Key: "includeFiles", Label: "Include files", Kind: node.PropertyBoolean, Default: false,
				Description: "Put the files of the source item on each item split from it.",
			},
		},
		SharedSettings: settingsSince020("An object in the field to split is one element, and not the list of its values. A field that is null gives no item, and the elements of order.lines land in lines."),
		ExecutorID:     SplitOutExecutorID,
		Validate:       validateSplitOutConfiguration,
		ValidateNew:    validateSplitOutNames,
	}
}

// validateSplitOutNames refuses an expression in place of a field's name. In "Fields
// to include" it left those fields out of every item.
func validateSplitOutNames(n workflow.Node) error {
	if err := refuseExpression("Fields to split out", n.Parameters["fieldToSplitOut"]); err != nil {
		return err
	}
	if err := takesNames("Fields to include", "fieldsToInclude", "include", "selectedOtherFields")(n); err != nil {
		return err
	}
	return refuseBraces("Destination field name", n.Parameters["destinationFieldName"])
}

func validateAggregateNames(n workflow.Node) error {
	if textOf(n.Parameters["aggregate"]) == "aggregateAllItemData" {
		return refuseBraces("Put output in field", n.Parameters["destinationFieldName"])
	}
	return refuseExpression("Fields to aggregate", n.Parameters["fieldsToAggregate"])
}

func validateSplitOutConfiguration(n workflow.Node) error {
	if err := refuseMarker("Fields to split out", n.Parameters["fieldToSplitOut"]); err != nil {
		return err
	}
	if len(splitFieldList(textOf(n.Parameters["fieldToSplitOut"]))) == 0 {
		return fmt.Errorf("a split needs at least one field name")
	}
	return nil
}

func executeSplitOut(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fields := fieldNames(textOf(ir.Parameters["fieldToSplitOut"]), input["main"])
	for position, field := range fields {
		// The way an expression names a field, which n8n takes here too.
		if inside, named := strings.CutPrefix(field, "$json"); named && (strings.HasPrefix(inside, ".") || strings.HasPrefix(inside, "[")) {
			fields[position] = strings.TrimPrefix(inside, ".")
		}
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("node %q: a split needs at least one field name", ir.Name)
	}
	ir, err := batchParameters(ir, input, request, splitOutNode, "includeFiles")
	if err != nil {
		return nil, err
	}
	intoValues, withFiles := !workflow.KeepsOldResults(ir.Settings), ir.Parameters["includeFiles"] == true
	own := make([]string, len(fields))
	for position, field := range fields {
		if own[position] = field; !intoValues {
			own[position] = producedName(field, input["main"])
		}
	}
	if err := takesNames("Fields to include", "fieldsToInclude", "include", "selectedOtherFields")(workflow.Node{Parameters: ir.Parameters}); err != nil {
		// Of a workflow from before this was refused. It has run without them since.
		warnOnRun(ir, request, err.Error()+". Until then these fields are left out.")
	}
	// Each item is split by itself, so an expression is about that item.
	authored, perItem := ir, holdsExpression(ir.Parameters["include"]) || holdsExpression(ir.Parameters["destinationFieldName"])
	destination := textOf(ir.Parameters["destinationFieldName"])
	names := splitOutNames(own, destination)

	// One long list is many items, each with a map of its own.
	gatherer := runmemory.Gatherer{Context: ctx}
	items := []workflow.Item{}
	for index, item := range input["main"] {
		if perItem {
			var err error
			if ir, err = parametersOn(expressionContext(item, input, request, index), authored, splitOutNode, "include", "destinationFieldName"); err != nil {
				return nil, err
			}
			destination = textOf(ir.Parameters["destinationFieldName"])
			names = splitOutNames(own, destination)
		}
		carried := splitOutCarried(ir.Parameters, item, fields, !intoValues)
		// Several fields are split side by side: the first item has the first
		// element of each, and a list that ends sooner is not in the rest.
		lists, rows := make([][]any, len(fields)), 0
		for position, field := range fields {
			if intoValues {
				lists[position] = splitOutValues(item.JSON, field)
			} else {
				lists[position] = splitOutElements(item.JSON, field)
			}
			rows = max(rows, len(lists[position]))
		}
		// Every split item descends from the item that carried the list,
		// which the runner cannot infer because the count changed.
		paired := workflow.MadeFrom(ir.ID, item, index)
		for row := range rows {
			built := workflow.Item{JSON: map[string]any{}}
			if withFiles {
				built.Binary = item.Binary
			}
			for key, value := range carried {
				built.JSON[key] = value
			}
			for position, elements := range lists {
				if row >= len(elements) {
					continue
				}
				// Only a single field's objects become the item itself: those
				// of two would write over each other.
				if object, ok := elements[row].(map[string]any); ok && destination == "" && len(fields) == 1 {
					for key, value := range object {
						built.JSON[key] = value
					}
					continue
				}
				built.JSON[names[position]] = elements[row]
			}
			built.Paired = paired
			if err := gatherer.Add(runmemory.ItemOf(len(built.JSON))); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
			items = append(items, built)
		}
	}
	return workflow.NodeOutput{items}, nil
}

// splitOutNames is the field each split field's elements land in: the ones the
// node names, in the order of the fields, or else the field's own.
func splitOutNames(own []string, destination string) []string {
	names := slices.Clone(own)
	if len(names) == 1 {
		names[0] = defaultString(destination, names[0])
		return names
	}
	for position, name := range splitFieldList(destination) {
		if position < len(names) {
			names[position] = name
		}
	}
	return names
}

// splitOutElements reads the list a field holds, as up to 0.1.0.
//
// A field that is not a list is one element, not an error: an API that returns
// a single object where it usually returns an array is ordinary, and failing
// there would break the workflow on the one-result case.
func splitOutElements(item map[string]any, field string) []any {
	value := itemPath(item, field)
	switch typed := value.(type) {
	case []any:
		return typed
	case nil:
		return nil
	default:
		return []any{typed}
	}
}

// splitOutValues is splitOutElements where an object is split too, into its
// values in the order of their names, for an item does not keep the one they were
// written in. A null is an element, and only a field that is not there is none.
func splitOutValues(item map[string]any, field string) []any {
	value, found := lookupPath(item, field)
	if !found {
		return nil
	}
	switch typed := value.(type) {
	case []any:
		return typed
	case map[string]any:
		keys := slices.SortedFunc(maps.Keys(typed), byNumberThenName)
		values := make([]any, len(keys))
		for index, key := range keys {
			values[index] = typed[key]
		}
		return values
	default:
		return []any{typed}
	}
}

// byNumberThenName puts the keys "2" and "10" in the order of the numbers they
// are, before the keys that are names.
func byNumberThenName(left, right string) int {
	one, oneErr := strconv.ParseUint(left, 10, 32)
	other, otherErr := strconv.ParseUint(right, 10, 32)
	switch {
	case oneErr == nil && otherErr == nil:
		return cmp.Or(cmp.Compare(one, other), strings.Compare(left, right))
	case oneErr == nil:
		return -1
	case otherErr == nil:
		return 1
	}
	return strings.Compare(left, right)
}

// withoutPath is an object without the field at a path, which is a copy from there
// up: the item that holds the original goes on with it.
func withoutPath(object map[string]any, path string) map[string]any {
	if _, found := object[path]; found {
		object = maps.Clone(object)
		delete(object, path)
		return object
	}
	first, rest, nested := strings.Cut(path, ".")
	inner, isObject := object[first].(map[string]any)
	if !nested || !isObject {
		return object
	}
	object = maps.Clone(object)
	object[first] = withoutPath(inner, rest)
	return object
}

func splitOutCarried(parameters map[string]any, item workflow.Item, splitting []string, old bool) map[string]any {
	switch textOf(parameters["include"]) {
	case "allOtherFields":
		if !old {
			carried := item.JSON
			for _, field := range splitting {
				carried = withoutPath(carried, field)
			}
			return carried
		}
		carried := make(map[string]any, len(item.JSON))
		dropped := map[string]bool{}
		for _, field := range splitting {
			// The list at a path is inside another field, which stays.
			dropped[field] = true
		}
		for key, value := range item.JSON {
			if !dropped[key] {
				carried[key] = value
			}
		}
		return carried
	case "selectedOtherFields":
		wanted := fieldNames(textOf(parameters["fieldsToInclude"]), []workflow.Item{item})
		carried := make(map[string]any, len(wanted))
		for _, name := range wanted {
			if value := itemPath(item.JSON, name); value != nil {
				carried[producedName(name, []workflow.Item{item})] = value
			}
		}
		return carried
	default:
		return map[string]any{}
	}
}

// --- Sort ---------------------------------------------------------------------

// defaultSortComparator is the comparator a Sort of type code runs when it
// names none, and what a new one starts with. It behaves as n8n's own default
// does, since n8n leaves a comparator still at its default out of an export:
// items in ascending order of their `myField`, compared with < and >, so a
// missing field ties with everything. The wording is KilasFlow's own.
const defaultSortComparator = "// a and b are two of the node's items. Return a number below 0 to put a\n" +
	"// first, above 0 to put b first, or 0 to keep them as they are.\n" +
	"const field = 'myField';\n" +
	"if (a.json[field] < b.json[field]) return -1;\n" +
	"if (a.json[field] > b.json[field]) return 1;\n" +
	"return 0;\n"

// How a sort by fields puts texts in order: by their characters, where every
// capital letter comes before every small one, or without regard to case.
const ()

// sortComparatorOf is the node's comparator: its own, or the default when it
// names none. An empty one stays empty, which is refused, as n8n refuses it.
func sortComparatorOf(parameters map[string]any) string {
	source, present := parameters["code"]
	if !present || source == nil {
		return defaultSortComparator
	}
	return textOf(source)
}

// sortNode is n8n's Sort: by fields, at random, or with a JavaScript
// comparator. Its parameters carry n8n's own names, so an imported node is a
// copy and exports back byte for byte.
func sortNode() node.Definition {
	return node.Definition{
		Type:        SortNodeType,
		Version:     workflow.V(1),
		DisplayName: "Sort",
		Description: "Reorders items by one or more fields, with a JavaScript comparator, or at random.",
		Category:    "Transform",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:arrow-down-up"},
		IconColor:   "#0ea5e9",
		Subtitle:    "{{ $parameter.type }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "type", Label: "Sort type", Kind: node.PropertyOptions, Default: "simple",
				Options: []node.PropertyOption{
					{Label: "Simple", Value: "simple"},
					{Label: "Random", Value: "random"},
					{Label: "Code", Value: "code"},
				},
				Description: "Simple sorts by fields; Code sorts with a JavaScript comparator, run on the server's own engine as a Code (JavaScript) node is.",
			},
			{
				Key: "sortFieldsUI", Label: "Fields to sort by", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
				Description: "Comma-separated field names, each optionally suffixed with `:desc`. A and a are the same: adam, Budi, citra. An item without a value comes last, or first in " +
					"descending order, and null is 0 among numbers. The step stops when no item has the field.",
				VisibleWhen: []node.VisibilityCondition{{Key: "type", Equals: "simple"}},
			},

			{
				Key: "code", Label: "Comparator", Kind: node.PropertyString,
				Default:     defaultSortComparator,
				TypeOptions: &node.TypeOptions{Rows: 10, Editor: node.EditorCode, EditorLanguage: node.EditorLanguageJavaScript},
				Description: "The body of a function of two items, a and b, that returns a number: below 0 puts a first, above 0 puts b first, " +
					"0 keeps their order. `items` is the whole list. It runs as a Code (JavaScript) node's code does, with the same limits. " +
					"Left out, items are sorted by `myField`.",
				VisibleWhen: []node.VisibilityCondition{{Key: "type", Equals: "code"}},
			},
		},
		SharedSettings: settingsSince020("A text with a capital letter comes before one without: Zoe, adam. No item needs to have the field. " + looseDates),
		ExecutorID:     SortExecutorID,
		Validate:       validateSortConfiguration,
		ValidateNew:    takesNames("Fields to sort by", "sortFieldsUI", "type", "", "simple"),
		// A sort orders its whole batch: split into one-item calls to
		// tolerate failures item by item, it would order nothing.
		WholeBatch: true,
	}
}

func validateSortConfiguration(n workflow.Node) error {
	switch mode := textOf(n.Parameters["type"]); mode {
	case "", "simple":
		if err := refuseMarker("Fields to sort by", n.Parameters["sortFieldsUI"]); err != nil {
			return err
		}
		if len(splitFieldList(textOf(n.Parameters["sortFieldsUI"]))) == 0 {
			return fmt.Errorf("a simple sort needs at least one field name")
		}
	case "random":
	case "code":
		return validateSortComparator(sortComparatorOf(n.Parameters))
	default:
		return fmt.Errorf("sort type %q is not supported", mode)
	}
	return nil
}

// validateSortComparator reads a comparator without running it, with the
// analysis the importer and a run use, so all three say the same thing. A
// comparator with no return of its own can only ever answer with nothing,
// which n8n refuses before it runs one too.
func validateSortComparator(source string) error {
	if strings.TrimSpace(source) == "" {
		return errors.New("the comparator is empty")
	}
	analysis, err := jsrun.Analyze(source, jsrun.ModeComparator)
	if err != nil {
		return err
	}
	if len(analysis.Returns) == 0 {
		return errors.New("the comparator never returns a value; return a number below 0 to put a first, above 0 to put b first, or 0 to keep their order")
	}
	return nil
}

// sortExecutor sorts by fields or at random in Go, and with a comparator on
// the deployment's JavaScript runtime: the same engine, in the same worker
// processes and under the same limits as a Code (JavaScript) node, and off
// when the operator turned JavaScript off.
type sortExecutor struct {
	javaScript *JSCodeExecutor
}

func (executor sortExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	ir, err := batchParameters(ir, input, request, sortNode, "type")
	if err != nil {
		return nil, err
	}
	if textOf(ir.Parameters["type"]) == "code" {
		return executor.sortWithComparator(ctx, ir, input, request)
	}
	return executeSort(ctx, ir, input, request)
}

// sortWithComparator asks the runtime for the order the comparator puts the
// items in, then moves the node's own items into that order, so their files
// and lineage go with them. The comparator is compiled once and called by
// the sort as often as it needs, all in one run. What it printed reaches the
// console as a Code node's output does.
func (executor sortExecutor) sortWithComparator(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	runtime := executor.javaScript
	if runtime.disabled != "" {
		return nil, fmt.Errorf("node %q: %s", ir.Name, runtime.disabled)
	}
	source := sortComparatorOf(ir.Parameters)
	if strings.TrimSpace(source) == "" {
		return nil, fmt.Errorf("node %q: the comparator is empty", ir.Name)
	}
	items := input["main"]
	result, err := runtime.runner.Run(ctx, jsrun.Task{
		Source: source, Mode: jsrun.ModeComparator, Items: items, Roots: jsRootsOf(ir, input, request),
		Tenant: request.Execution.TenantID, LooseDates: workflow.KeepsOldResults(ir.Settings),
	})
	emitConsole(request, ir, result)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	// The runtime checked that the order names every item exactly once.
	sorted := make([]workflow.Item, 0, len(result.Order))
	for _, index := range result.Order {
		sorted = append(sorted, passItem(items[index]))
	}
	return workflow.NodeOutput{sorted}, nil
}

func executeSort(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := passItems(input["main"])
	if textOf(ir.Parameters["type"]) == "random" {
		rand.Shuffle(len(items), func(left, right int) { items[left], items[right] = items[right], items[left] })
		return workflow.NodeOutput{items}, nil
	}

	keys := sortKeys(textOf(ir.Parameters["sortFieldsUI"]), items)
	if len(keys) == 0 {
		return nil, fmt.Errorf("node %q: a simple sort needs at least one field name", ir.Name)
	}
	if !workflow.KeepsOldResults(ir.Settings) {
		if err := sortIgnoringCase(ctx, items, keys); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		return workflow.NodeOutput{items}, nil
	}
	// SliceStable, so items the sort cannot tell apart keep the order they
	// arrived in — an unstable sort makes a workflow's output vary run to run
	// for no reason a reader can see.
	sort.SliceStable(items, func(left, right int) bool {
		for _, key := range keys {
			order := compareValues(itemPath(items[left].JSON, key.field), itemPath(items[right].JSON, key.field))
			if order == 0 {
				continue
			}
			if key.descending {
				return order > 0
			}
			return order < 0
		}
		return false
	})
	return workflow.NodeOutput{items}, nil
}

// sortIgnoringCase sorts items by fields, with A and a as the same letter and
// items without a value last. Each value is read once, before the sort compares it.
func sortIgnoringCase(ctx context.Context, items []workflow.Item, keys []sortKey) error {
	type row struct {
		item   workflow.Item
		values []sortValue
	}
	gatherer := runmemory.Gatherer{Context: ctx}
	if err := gatherer.Add(int64(len(items)) * (int64(unsafe.Sizeof(row{})) + int64(len(keys))*int64(unsafe.Sizeof(sortValue{})))); err != nil {
		return err
	}
	rows, values := make([]row, len(items)), make([]sortValue, len(items)*len(keys))
	for index, item := range items {
		rows[index] = row{item, values[index*len(keys) : (index+1)*len(keys)]}
	}
	for position, key := range keys {
		// What a field holds decides how a value in it is read.
		var has [sortMissing + 1]bool
		for index, item := range items {
			value, found := lookupPath(item.JSON, key.field)
			read := readSortValue(value, found)
			if text, isText := value.(string); read.class == sortText && (!isText || read.text != text) {
				if err := gatherer.Add(int64(len(read.text))); err != nil {
					return err
				}
			}
			has[read.class] = true
			rows[index].values[position] = read
		}
		if len(items) > 0 && !slices.Contains(has[:sortMissing], true) {
			return fmt.Errorf("no item has a field called %q to sort by", key.field)
		}
		for index := range rows {
			value := &rows[index].values[position]
			switch {
			case has[sortNumber]:
				value.amongNumbers()
			case has[sortDate] && has[sortText] && value.class == sortDate:
				value.class, value.text = sortText, strings.ToLower(textValue(itemPath(items[index].JSON, key.field), ""))
			}
		}
	}
	slices.SortStableFunc(rows, func(left, right row) int {
		for position, key := range keys {
			order := left.values[position].compare(right.values[position])
			if key.descending {
				order = -order
			}
			if order != 0 {
				return order
			}
		}
		return 0
	})
	for index := range rows {
		items[index] = rows[index].item
	}
	return nil
}

// sortValue is a value of a field as a sort that ignores case compares it.
type sortValue struct {
	class  sortClass
	number float64
	text   string
}

// sortClass is what a value is, in the order in which a field that holds several
// kinds has them.
type sortClass uint8

const (
	sortNumber sortClass = iota
	sortDate
	sortText
	sortNull
	sortMissing
)

func readSortValue(value any, found bool) sortValue {
	switch typed := value.(type) {
	case nil:
		if found {
			return sortValue{class: sortNull}
		}
		return sortValue{class: sortMissing}
	case bool:
		if typed {
			return sortValue{number: 1}
		}
		return sortValue{}
	case time.Time:
		return sortValue{class: sortDate, number: float64(typed.Unix()) + float64(typed.Nanosecond())/1e9}
	}
	if number, isNumber := numericValue(value); isNumber {
		return sortValue{number: number}
	}
	return sortValue{class: sortText, text: strings.ToLower(textValue(value, ""))}
}

// amongNumbers reads the value as it stands in a field that holds numbers: a text
// of a number is that number, and null and an empty text are 0.
func (value *sortValue) amongNumbers() {
	switch value.class {
	case sortNull:
		*value = sortValue{}
	case sortText:
		text := strings.TrimSpace(value.text)
		if text == "" {
			*value = sortValue{}
		} else if number, err := strconv.ParseFloat(text, 64); err == nil && !math.IsNaN(number) && !math.IsInf(number, 0) {
			*value = sortValue{number: number}
		}
	}
}

func (value sortValue) compare(other sortValue) int {
	if value.class != other.class {
		return cmp.Compare(value.class, other.class)
	}
	if value.class == sortText {
		return strings.Compare(value.text, other.text)
	}
	return cmp.Compare(value.number, other.number)
}

// compareValues orders two field values.
//
// Numbers compare as numbers and everything else as its text, which is what a
// user sorting a mixed column means — and comparing a number's text would put
// 10 before 9. Two dates an expression or a query wrote are still time.Time
// here and compare by their instant: their text drops trailing zeros of the
// second and keeps its own offset, so it does not sort in time order.
func compareValues(left, right any) int {
	if leftDate, isDate := left.(time.Time); isDate {
		if rightDate, isDate := right.(time.Time); isDate {
			return leftDate.Compare(rightDate)
		}
	}
	if leftWhole, isWhole := left.(int64); isWhole {
		if rightWhole, isWhole := right.(int64); isWhole {
			// Past 2^53, where neighbours are the same float64.
			return cmp.Compare(leftWhole, rightWhole)
		}
	}
	leftNumber, leftIsNumber := numericValue(left)
	rightNumber, rightIsNumber := numericValue(right)
	if leftIsNumber && rightIsNumber {
		switch {
		case leftNumber < rightNumber:
			return -1
		case leftNumber > rightNumber:
			return 1
		default:
			return 0
		}
	}
	return strings.Compare(textValue(left, ""), textValue(right, ""))
}

func numericValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case uint64:
		return float64(typed), true
	case json.Number:
		number, err := typed.Float64()
		return number, err == nil
	default:
		return 0, false
	}
}

// --- Summarize ----------------------------------------------------------------

// How a summary names and reads its fields, what it does with a group that has no
// value, and how it gives the groups.
const (
	SummarizeEmptyTogether = "together"
	SummarizeEmptyApart    = "apart"
	SummarizeEmptyText     = "text"

	SummarizeSeparateItems = "separateItems"
	SummarizeSingleItem    = "singleItem"
)

// summarizeAggregations are the operations one summary column may use.
var summarizeAggregations = []node.PropertyOption{
	{Label: "Append", Value: "append"},
	{Label: "Average", Value: "average"},
	{Label: "Concatenate", Value: "concatenate"},
	{Label: "Count", Value: "count"},
	{Label: "Count unique", Value: "countUnique"},
	{Label: "Max", Value: "max"},
	{Label: "Min", Value: "min"},
	{Label: "Sum", Value: "sum"},
}

func summarizeNode() node.Definition {
	return node.Definition{
		Type:        SummarizeNodeType,
		Version:     workflow.V(1),
		DisplayName: "Summarize",
		Description: "Groups items and reduces each group to one row, like a pivot table.",
		Category:    "Transform",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:sigma"},
		IconColor:   "#0ea5e9",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "fieldsToSummarize", Label: "Fields to summarize", Kind: node.PropertyFixedCollection, Required: true,
				Description: "Each one is a column of the summary. Sum, Average, Min and Max read a text that is plainly a number, such as 12500 in a CSV file, as that number. Sum and Average leave out any other text, and the run says so.",
				TypeOptions: &node.TypeOptions{MultipleValues: true},
				Groups: []node.PropertyGroup{{Key: "values", Label: "Field", Fields: []node.PropertyDefinition{
					{Key: "aggregation", Label: "Aggregation", Kind: node.PropertyOptions, Default: "count", Options: summarizeAggregations},
					{Key: "field", Label: "Field", Kind: node.PropertyString, Required: true, TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesOne}, Description: "The field's name, such as total or order.total."},
					{
						Key: "includeEmpty", Label: "Include empty values", Kind: node.PropertyBoolean, Default: false,
						Description: "Also take the items whose field is empty, null or missing.",
						VisibleWhen: []node.VisibilityCondition{
							{Key: "aggregation", Equals: "append"}, {Key: "aggregation", Equals: "concatenate"},
							{Key: "aggregation", Equals: "count"}, {Key: "aggregation", Equals: "countUnique"},
						},
					},
				}}},
			},
			{
				Key: "fieldsToSplitBy", Label: "Fields to split by", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
				Description: "Comma-separated field names to group on. Empty summarises everything into one row.",
			},
			{
				Key: "separator", Label: "Separator", Kind: node.PropertyString,
				Description: "What stands between the values a Concatenate joins. A comma unless set.",
			},
			{
				Key: "emptyGroups", Label: "Items without a value to group by", Kind: node.PropertyOptions, Default: SummarizeEmptyTogether,
				Options: []node.PropertyOption{
					{Label: "One group", Value: SummarizeEmptyTogether},
					{Label: "Null apart from missing", Value: SummarizeEmptyApart},
					{Label: "Group by text", Value: SummarizeEmptyText},
				},
				Description: "One group: null and a field that is missing are one group, whose value is null. Null apart from missing: they are two groups, and the second one has no such field. " +
					"Group by text: every value is written as a text, null as \"null\", a missing one as \"undefined\" and 5 as \"5\".",
			},
			{
				Key: "skipEmptyGroups", Label: "Skip empty groups", Kind: node.PropertyBoolean, Default: false,
				Description: "Leave out the items without a value in a field to split by. With Group by text only an empty text is left out.",
			},
			{
				Key: "stopOnMissing", Label: "Stop when a field is missing", Kind: node.PropertyBoolean, Default: false, Initial: true,
				Description: "Fail when no item has a field to summarize, such as one with a typing error. Off, a count of it is 0 and a list is empty.",
			},
			{
				Key: "output", Label: "Output", Kind: node.PropertyOptions, Default: SummarizeSeparateItems,
				Options: []node.PropertyOption{
					{Label: "An item for each group", Value: SummarizeSeparateItems},
					{Label: "All groups in one item", Value: SummarizeSingleItem},
				},
				Description: "All groups in one item: each group is a field called after its value, such as Jakarta, and one inside of it for the next field to split by.",
			},
		},
		SharedSettings: settingsSince020("The sum of order.total is called sum_total and not sum_order_total, and Count takes an empty text for a value. Sum and Average leave out numbers that are text, as in a CSV file, and Min and Max compare them as text."),
		ExecutorID:     SummarizeExecutorID,
		Validate:       validateSummarizeConfiguration,
		ValidateNew:    validateSummarizeNames,
		// A summary groups and counts across the batch: one item at a time,
		// every group would count one.
		WholeBatch: true,
	}
}

// summarizeColumn is one summary column.
type summarizeColumn struct {
	aggregation  string
	field        string
	includeEmpty bool
}

// summarizeOutputName is n8n's output key for one aggregation: count_ and
// sum_ are bare, unique counts and concatenations carry n8n's own prefixes.
func summarizeOutputName(aggregation, suffix string) string {
	switch aggregation {
	case "countUnique":
		return "unique_count_" + suffix
	case "concatenate":
		return "concatenated_" + suffix
	case "append":
		return "appended_" + suffix
	default:
		return aggregation + "_" + suffix
	}
}

func summarizeColumns(parameters map[string]any) ([]summarizeColumn, error) {
	list, ok := parameters["fieldsToSummarize"].([]any)
	if !ok {
		// n8n nests them under `values`; both forms are read so an import needs
		// no rewriting.
		if wrapper, wrapped := parameters["fieldsToSummarize"].(map[string]any); wrapped {
			list, ok = wrapper["values"].([]any)
		}
		if !ok {
			return nil, fmt.Errorf("fields to summarize must be a list")
		}
	}
	columns := make([]summarizeColumn, 0, len(list))
	for index, entry := range list {
		declared, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("summary column %d is not an object", index)
		}
		column := summarizeColumn{
			aggregation:  defaultString(textOf(declared["aggregation"]), "count"),
			field:        textOf(declared["field"]),
			includeEmpty: declared["includeEmpty"] == true,
		}
		if !knownAggregation(column.aggregation) {
			return nil, fmt.Errorf("aggregation %q is not supported", column.aggregation)
		}
		if err := refuseMarker("The field of a summary", declared["field"]); err != nil {
			return nil, err
		}
		if column.field == "" {
			return nil, fmt.Errorf("summary column %d names no field", index)
		}
		columns = append(columns, column)
	}
	if len(columns) == 0 {
		return nil, fmt.Errorf("a summary needs at least one column")
	}
	return columns, nil
}

func knownAggregation(name string) bool {
	for _, option := range summarizeAggregations {
		if option.Value == name {
			return true
		}
	}
	return false
}

func validateSummarizeConfiguration(n workflow.Node) error {
	for key, choices := range map[string][]string{
		"emptyGroups": {"", SummarizeEmptyTogether, SummarizeEmptyApart, SummarizeEmptyText},
		"output":      {"", SummarizeSeparateItems, SummarizeSingleItem},
	} {
		if choice := textOf(n.Parameters[key]); !slices.Contains(choices, choice) {
			return fmt.Errorf("%s %q is not supported", key, choice)
		}
	}
	_, err := summarizeColumns(n.Parameters)
	return err
}

// validateSummarizeNames refuses an expression in place of a field's name, which put
// every item into one group.
func validateSummarizeNames(n workflow.Node) error {
	columns, err := summarizeColumns(n.Parameters)
	if err != nil {
		return err
	}
	for _, column := range columns {
		if err := refuseExpression("The field of a summary", column.field); err != nil {
			return err
		}
	}
	return refuseExpression("Fields to split by", n.Parameters["fieldsToSplitBy"])
}

func executeSummarize(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ir, err := batchParameters(ir, input, request, summarizeNode, "fieldsToSummarize", "separator",
		"emptyGroups", "skipEmptyGroups", "stopOnMissing", "output")
	if err != nil {
		return nil, err
	}
	columns, err := summarizeColumns(ir.Parameters)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if err := refuseExpression("Fields to split by", ir.Parameters["fieldsToSplitBy"]); err != nil && !alike(input["main"]) {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	splitBy := fieldNames(textOf(ir.Parameters["fieldsToSplitBy"]), input["main"])
	old := workflow.KeepsOldResults(ir.Settings)
	nameOf := func(field string) string {
		if !old {
			return pathAsName.Replace(field)
		}
		return producedName(field, input["main"])
	}
	names := make([]string, len(splitBy))
	for position, field := range splitBy {
		names[position] = nameOf(field)
	}
	produced := make([]string, len(columns))
	for position, column := range columns {
		produced[position] = summarizeOutputName(column.aggregation, nameOf(column.field))
		if ir.Parameters["stopOnMissing"] == true && len(input["main"]) > 0 && !anyHas(column.field, [][]workflow.Item{input["main"]}) {
			return nil, fmt.Errorf("node %q: no item has a field called %q to summarize", ir.Name, column.field)
		}
	}

	// Groups are kept in first-seen order rather than sorted, so the output is
	// deterministic and reads the way the input did.
	order := make([]string, 0, 8)
	groups := map[string][]workflow.Item{}
	values := map[string][]any{}
	emptyGroups, oneItem := textOf(ir.Parameters["emptyGroups"]), textOf(ir.Parameters["output"]) == SummarizeSingleItem
	for _, item := range input["main"] {
		value, empty := summarizeGroup(item, splitBy, emptyGroups)
		if empty && ir.Parameters["skipEmptyGroups"] == true {
			continue
		}
		if oneItem {
			// Each is the name of a field, which is a text.
			for position := range value {
				value[position] = groupText(value[position])
			}
		}
		key := groupKey(value)
		if _, seen := groups[key]; !seen {
			order = append(order, key)
			values[key] = value
		}
		groups[key] = append(groups[key], item)
	}

	texts := summaryTexts{old: old}
	items := make([]workflow.Item, 0, len(order))
	single := map[string]any{}
	gatherer := runmemory.Gatherer{Context: ctx}
	for _, key := range order {
		built := map[string]any{}
		if oneItem {
			if built, err = groupWithin(&gatherer, single, values[key]); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		} else {
			for position, value := range values[key] {
				if value != (missingGroup{}) {
					built[names[position]] = cloneValue(value)
				}
			}
		}
		for position, column := range columns {
			built[produced[position]] = summarize(ir.Parameters, column, groups[key], !old, &texts)
		}
		if !oneItem {
			items = append(items, workflow.Item{JSON: built, Paired: madeFrom(groups[key])})
		}
	}
	if oneItem && len(order) > 0 {
		items = append(items, workflow.Item{JSON: single, Paired: madeFrom(input["main"])})
	}
	texts.warn(ir, request)
	return workflow.NodeOutput{items}, nil
}

// pathAsName writes a path, or a column with spaces, as one plain name.
var pathAsName = strings.NewReplacer(".", "_", " ", "_", "[", "", "]", "", `"`, "")

// missingGroup stands for the value of a field that the items of a group do not
// have, where that is another group than null.
type missingGroup struct{}

// summarizeGroup is the values an item is grouped by, and whether one of them is
// empty.
func summarizeGroup(item workflow.Item, splitBy []string, emptyGroups string) (values []any, empty bool) {
	values = make([]any, len(splitBy))
	for position, field := range splitBy {
		value, found := lookupPath(item.JSON, field)
		if !found && emptyGroups != "" && emptyGroups != SummarizeEmptyTogether {
			value = missingGroup{}
		}
		if emptyGroups == SummarizeEmptyText {
			value = groupText(value)
		}
		empty = empty || value == nil || value == "" || value == (missingGroup{})
		values[position] = value
	}
	return values, empty
}

// groupText is the value of a group as the text it is called by.
func groupText(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case missingGroup:
		return "undefined"
	}
	return textValue(value, "")
}

func groupKey(values []any) string {
	parts := make([]string, len(values))
	for position, value := range values {
		if value == (missingGroup{}) {
			continue
		}
		encoded, _ := json.Marshal(value)
		parts[position] = string(encoded)
	}
	return strings.Join(parts, "\x00")
}

// groupWithin is the object a group's columns go in: the one at the end of its
// values, each the name of a field inside the one before.
func groupWithin(gatherer *runmemory.Gatherer, within map[string]any, values []any) (map[string]any, error) {
	for _, value := range values {
		name := textOf(value)
		next, made := within[name].(map[string]any)
		if !made {
			next = map[string]any{}
			if err := gatherer.Add(runmemory.ItemOf(1)); err != nil {
				return nil, err
			}
			within[name] = next
		}
		within = next
	}
	return within, nil
}

// summarize is one column over the items of a group. emptyIsNone says that an
// empty text is no value, as null and a missing field are.
func summarize(parameters map[string]any, column summarizeColumn, items []workflow.Item, emptyIsNone bool, texts *summaryTexts) any {
	// hasValue is whether the item counts for the column, and its value.
	hasValue := func(item workflow.Item) (any, bool) {
		value := itemPath(item.JSON, column.field)
		return value, value != nil && !(emptyIsNone && value == "")
	}
	switch column.aggregation {
	case "count":
		count := 0
		for _, item := range items {
			if _, has := hasValue(item); has || column.includeEmpty {
				count++
			}
		}
		return float64(count)
	case "countUnique":
		seen := map[string]bool{}
		for _, item := range items {
			value, has := hasValue(item)
			if !has && !column.includeEmpty {
				continue
			}
			key := ""
			if _, found := lookupPath(item.JSON, column.field); found {
				encoded, _ := json.Marshal(value)
				key = string(encoded)
			}
			seen[key] = true
		}
		return float64(len(seen))
	case "sum", "average":
		total, counted := 0.0, 0
		for _, item := range items {
			value := itemPath(item.JSON, column.field)
			if number, ok := texts.number(value); ok {
				total += number
				counted++
			} else {
				texts.leaveOut(column, value)
			}
		}
		if column.aggregation == "sum" {
			return total
		}
		if counted == 0 {
			// No numbers to average is not zero: zero is an answer, and this
			// is the absence of one.
			return nil
		}
		return total / float64(counted)
	case "min", "max":
		var best any
		// Numbers and texts have no order among each other. Where there is a number,
		// the texts stay out of it, as in a sum.
		numbers := !texts.old && slices.ContainsFunc(items, func(item workflow.Item) bool {
			_, isNumber := texts.number(itemPath(item.JSON, column.field))
			return isNumber
		})
		for _, item := range items {
			value, has := hasValue(item)
			if !has || texts.skips(value) {
				continue
			}
			if _, isNumber := texts.number(value); numbers && !isNumber {
				texts.leaveOut(column, value)
				continue
			}
			if best == nil {
				best = value
				continue
			}
			order := texts.compare(value, best)
			if (column.aggregation == "min" && order < 0) || (column.aggregation == "max" && order > 0) {
				best = value
			}
		}
		if !numbers {
			texts.unclear(column, best)
		}
		return best
	case "concatenate":
		// n8n's default separator is a bare comma, and empty values are
		// skipped rather than joined as empty segments.
		separator := textOf(parameters["separator"])
		if separator == "" {
			separator = ","
		}
		parts := make([]string, 0, len(items))
		for _, item := range items {
			value, found := lookupPath(item.JSON, column.field)
			if text := textValue(value, ""); text != "" {
				parts = append(parts, text)
			} else if column.includeEmpty && !found {
				parts = append(parts, groupText(missingGroup{}))
			} else if column.includeEmpty {
				parts = append(parts, groupText(value))
			}
		}
		return strings.Join(parts, separator)
	default: // append
		gathered := make([]any, 0, len(items))
		for _, item := range items {
			if value := itemPath(item.JSON, column.field); column.includeEmpty || value != nil && textValue(value, "") != "" {
				gathered = append(gathered, cloneValue(value))
			}
		}
		return gathered
	}
}

// --- Remove Duplicates ---------------------------------------------------------

func removeDuplicatesNode() node.Definition {
	return node.Definition{
		Type:        RemoveDuplicatesNodeType,
		Version:     workflow.V(1),
		DisplayName: "Remove Duplicates",
		Description: "Drops items that repeat within this run, or that earlier runs of the workflow already let through.",
		Category:    "Transform",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:copy-minus"},
		IconColor:   "#0ea5e9",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "removeDuplicateInputItems",
				Options: []node.PropertyOption{
					{Label: "Remove items repeated within current input", Value: "removeDuplicateInputItems"},
					{Label: "Remove items processed in previous executions", Value: dedupeOperationSeen},
					{Label: "Clear deduplication history", Value: dedupeOperationClear},
				},
			},
			{
				Key: "compare", Label: "Compare", Kind: node.PropertyOptions, Default: "allFields",
				Options: []node.PropertyOption{
					{Label: "All fields", Value: "allFields"},
					{Label: "All fields except", Value: "allFieldsExcept"},
					{Label: "Selected fields", Value: "selectedFields"},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "removeDuplicateInputItems"}},
			},
			{
				Key: "fieldsToExclude", Label: "Fields to exclude", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
				Description: "Comma-separated field names left out of the comparison.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "removeDuplicateInputItems"}, {Key: "compare", Equals: "allFieldsExcept"}},
			},
			{
				Key: "fieldsToCompare", Label: "Fields to compare", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
				Description: "Comma-separated field names. Items without the field count as the same one, so two customers with no phone become one.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "removeDuplicateInputItems"}, {Key: "compare", Equals: "selectedFields"}},
			},
			{
				Key: "logic", Label: "Keep items where", Kind: node.PropertyOptions, Default: dedupeLogicKeys,
				Options: []node.PropertyOption{
					{Label: "Value is new", Value: dedupeLogicKeys},
					{Label: "Value is higher than any previous value", Value: dedupeLogicIncremental},
					{Label: "Value is a date later than any previous date", Value: dedupeLogicDate},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: dedupeOperationSeen}},
			},
			{
				Key: "dedupeValue", Label: "Value to dedupe on", Kind: node.PropertyString, Required: true,
				Description: "What makes two items the same, such as an order number: use an expression to take it from the item. An item whose value an earlier run let through is dropped.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: dedupeOperationSeen}, {Key: "logic", Equals: dedupeLogicKeys}},
			},
			{
				Key: "incrementalDedupeValue", Label: "Value to dedupe on", Kind: node.PropertyNumber, Required: true,
				Description: "The number to compare: use an expression to take it from the item. Only items with a number higher than any an earlier run let through are kept.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: dedupeOperationSeen}, {Key: "logic", Equals: dedupeLogicIncremental}},
			},
			{
				Key: "dateDedupeValue", Label: "Value to dedupe on", Kind: node.PropertyDateTime, Required: true,
				Description: "The date to compare: use an expression to take it from the item. Only items dated later than any an earlier run let through are kept.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: dedupeOperationSeen}, {Key: "logic", Equals: dedupeLogicDate}},
			},
			{
				Key: "scope", Label: "Scope", Kind: node.PropertyOptions, Default: dedupeScopeNode,
				Options: []node.PropertyOption{
					{Label: "Node", Value: dedupeScopeNode},
					{Label: "Workflow", Value: dedupeScopeWorkflow},
				},
				Description: "Node keeps this node's own history. Workflow shares one history with every Remove Duplicates node of the workflow that also uses Workflow.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: dedupeOperationSeen}, {Key: "operation", Equals: dedupeOperationClear}},
			},
			{
				Key: "historySize", Label: "History size", Kind: node.PropertyNumber, Default: float64(dedupeDefaultHistory),
				Description: "How many values to remember. The oldest are forgotten first, and an item whose value was forgotten is let through again.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: dedupeOperationSeen}, {Key: "logic", Equals: dedupeLogicKeys}},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     RemoveDuplicatesExecutorID,
		Validate:       validateRemoveDuplicatesConfiguration,
		ValidateNew:    validateRemoveDuplicatesNames,
		// An item that could not be checked is not a new one. The history does
		// not have it, so a later run checks it again.
		FailedItemOutput: workflow.FailedItemDropped,
		// A duplicate is an item compared with the others in its batch: one
		// item at a time, nothing is ever a duplicate.
		WholeBatch: true,
	}
}

func validateRemoveDuplicatesConfiguration(n workflow.Node) error {
	switch operation := textOf(n.Parameters["operation"]); operation {
	case "", "removeDuplicateInputItems":
	case dedupeOperationSeen, dedupeOperationClear:
		return validateDedupeHistoryConfiguration(n)
	default:
		return fmt.Errorf("operation %q is not supported", operation)
	}
	switch compare := textOf(n.Parameters["compare"]); compare {
	case "", "allFields", "allFieldsExcept", "selectedFields":
		return nil
	default:
		return fmt.Errorf("compare %q is not supported", compare)
	}
}

// validateRemoveDuplicatesNames refuses a comparison with no name to read, which took
// all of the items for the same one.
func validateRemoveDuplicatesNames(n workflow.Node) error {
	if operation := textOf(n.Parameters["operation"]); operation != "" && operation != "removeDuplicateInputItems" {
		return validateNewDedupeHistory(n)
	}
	switch textOf(n.Parameters["compare"]) {
	case "allFieldsExcept":
		return refuseExpression("Fields to exclude", n.Parameters["fieldsToExclude"])
	case "selectedFields":
		if err := refuseExpression("Fields to compare", n.Parameters["fieldsToCompare"]); err != nil {
			return err
		}
		if len(splitFieldList(textOf(n.Parameters["fieldsToCompare"]))) == 0 {
			return fmt.Errorf("comparing selected fields needs at least one field name")
		}
	}
	return nil
}

func executeRemoveDuplicates(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateRemoveDuplicatesConfiguration(workflow.Node{Parameters: ir.Parameters}); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	switch textOf(ir.Parameters["operation"]) {
	case dedupeOperationSeen:
		return executeDedupeAgainstHistory(ctx, ir, input, request)
	case dedupeOperationClear:
		return executeClearDedupeHistory(ctx, ir, input, request)
	}

	ir, err := batchParameters(ir, input, request, removeDuplicatesNode, "compare")
	if err != nil {
		return nil, err
	}
	// One item is never a duplicate, however it is compared, and of items that are all
	// the same one is kept. So a workflow that was active before these were refused
	// stops only where it would lose items.
	differ := !alike(input["main"])
	if differ {
		if err := validateRemoveDuplicatesNames(workflow.Node{Parameters: ir.Parameters}); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	compare := textOf(ir.Parameters["compare"])
	var names []string
	switch compare {
	case "allFieldsExcept":
		names = fieldNames(textOf(ir.Parameters["fieldsToExclude"]), input["main"])
	case "selectedFields":
		names = fieldNames(textOf(ir.Parameters["fieldsToCompare"]), input["main"])
		if differ && !slices.ContainsFunc(names, func(name string) bool {
			return anyHas(name, [][]workflow.Item{input["main"]})
		}) {
			return nil, fmt.Errorf("node %q: no item has a field called %s, so there is nothing to compare", ir.Name, strings.Join(names, " or "))
		}
	}
	seen := map[string]bool{}
	kept := []workflow.Item{}
	for _, item := range input["main"] {
		key, err := duplicateKey(compare, names, item)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		kept = append(kept, passItem(item))
	}
	return workflow.NodeOutput{kept}, nil
}

// duplicateKey renders the part of an item two rows must share to be the same: all
// of it, all but the named fields, or only those.
func duplicateKey(compare string, names []string, item workflow.Item) (string, error) {
	compared := map[string]any{}
	switch compare {
	case "allFieldsExcept":
		for key, value := range item.JSON {
			if !slices.Contains(names, key) {
				compared[key] = value
			}
		}
	case "selectedFields":
		for _, name := range names {
			compared[name] = itemPath(item.JSON, name)
		}
	default:
		compared = item.JSON
	}
	// Marshalling sorts object keys, so two items with the same fields in a
	// different order render the same — which is what "the same item" means.
	encoded, err := json.Marshal(compared)
	if err != nil {
		return "", fmt.Errorf("an item could not be compared: %w", err)
	}
	return string(encoded), nil
}

// producedName is what a field read from the items is called in the output: the
// name a path ends in, or the whole of it for a column that is called that, such
// as "No. HP".
func producedName(path string, items []workflow.Item) string {
	if strings.ContainsAny(path, ".[") {
		for _, item := range items {
			if _, found := item.JSON[path]; found {
				return path
			}
		}
	}
	if names := splitPath(path); strings.Contains(path, "[") && slices.ContainsFunc(items, func(item workflow.Item) bool {
		_, found := lookupNames(item.JSON, names)
		return found
	}) {
		// The list's own name, not the place in it.
		for at := len(names) - 1; at >= 0; at-- {
			if _, isPlace := placeOf(names[at]); !isPlace {
				return names[at]
			}
		}
	}
	return lastSegment(path)
}

// lastSegment is the name a dotted path ends in, which is what a produced field
// is called.
func lastSegment(path string) string {
	if index := strings.LastIndex(path, "."); index >= 0 {
		return path[index+1:]
	}
	return path
}

// defaultString is the value, or the fallback when it is empty.
func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
