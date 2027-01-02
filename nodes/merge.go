package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Whose value stays when two inputs have a field of the same name.
const (
	MergeClashUsual  = "usual"
	MergeClashFirst  = "first"
	MergeClashLast   = "last"
	MergeClashSuffix = "suffix"
)

var errSuffixInputs = errors.New("keeping both values by the number of the input takes two inputs when items are matched by fields; use one Merge for each pair of inputs")

// mergeRules is how a Merge chooses its pairs, and what an item made of several
// holds.
type mergeRules struct {
	joinMode, from string
	matches        string
	loose          bool
	// clash is "" for the way it always was: the later item wins.
	clash             string
	nested, skipEmpty bool
	matchesFirst      bool
	markSource        bool
}

func mergeRulesOf(parameters map[string]any, old bool) mergeRules {
	rules := mergeRules{
		joinMode: textOf(parameters["joinMode"]), from: textOf(parameters["outputDataFrom"]),
		matches: textOf(parameters["multipleMatches"]), loose: parameters["fuzzyCompare"] == true,
		clash: textOf(parameters["clash"]), skipEmpty: parameters["skipEmpty"] == true,
	}
	for key, rule := range map[string]*bool{"mergeNested": &rules.nested, "matchesFirst": &rules.matchesFirst, "markSource": &rules.markSource} {
		// A step from before 0.2.0 does none of them unless it is asked to.
		if chosen, isSet := parameters[key].(bool); isSet {
			*rule = chosen
		} else {
			*rule = !old
		}
	}
	if old {
		// 0.1.0 imported the choice and never read it.
		rules.from = ""
	}
	if rules.clash == MergeClashUsual {
		rules.clash = ""
	}
	return rules
}

// validateMergeRules checks the choices that are written out.
func validateMergeRules(n workflow.Node) error {
	for key, choices := range map[string][]string{
		"multipleMatches": {"", MergeAllMatches, MergeFirstMatch, MergeLastMatch},
		"clash":           {"", MergeClashUsual, MergeClashFirst, MergeClashLast, MergeClashSuffix},
	} {
		if choice := textOf(n.Parameters[key]); !slices.Contains(choices, choice) {
			return fmt.Errorf("%s %q is not supported", key, choice)
		}
	}
	if count, set := numericParameter(n.Parameters, "numberInputs"); set && count > 2 &&
		textOf(n.Parameters["mode"]) == MergeByFields && textOf(n.Parameters["clash"]) == MergeClashSuffix {
		return errSuffixInputs
	}
	return nil
}

// executeMerge combines the streams it was given.
//
// It deliberately does not resolve expressions: its parameters are a mode, a
// count and a field list, and an expression there would name a mode that
// depends on the data, which is not something this node offers.
func executeMerge(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if textOf(ir.Parameters["mode"]) == MergeCombine {
		// n8n's `combine` names a family; `combineBy` says which one.
		ir.Parameters = maps.Clone(ir.Parameters)
		ir.Parameters["mode"] = defaultString(textOf(ir.Parameters["combineBy"]), MergeByFields)
	}
	authored := ir.Parameters
	ir, err := batchParameters(ir, input, request, mergeNode, "mode", "joinMode", "outputDataFrom", "chooseBranch", "includeUnpaired",
		"multipleMatches", "fuzzyCompare", "clash", "mergeNested", "skipEmpty", "matchesFirst", "markSource")
	if err != nil {
		return nil, err
	}
	streams := mergeStreams(ir, input)
	mode := textOf(ir.Parameters["mode"])
	rules := mergeRulesOf(ir.Parameters, workflow.KeepsOldResults(ir.Settings))

	switch mode {
	case "", MergeAppend:
		// Concatenation says nothing about where an item came from, so each
		// side keeps the provenance it arrived with rather than being
		// renumbered — flattening that would make a later lookup confidently
		// wrong instead of honestly unable.
		combined := []workflow.Item{}
		for _, stream := range streams {
			combined = append(combined, stream...)
		}
		return workflow.NodeOutput{combined}, nil

	case MergeChooseBranch:
		branch, err := countParameter(authored, ir.Parameters, "chooseBranch", "Branch to keep", 1, 1)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if branch < 1 || branch > len(streams) {
			return nil, fmt.Errorf("node %q: branch %d is outside this node's %d inputs", ir.Name, branch, len(streams))
		}
		return workflow.NodeOutput{streams[branch-1]}, nil

	case MergeByPosition:
		unpaired, isSwitch := ir.Parameters["includeUnpaired"].(bool)
		if !isSwitch && holdsExpression(authored["includeUnpaired"]) {
			return nil, fmt.Errorf("node %q: \"Include unpaired items\" must be true or false, not %s", ir.Name, shownValue(ir.Parameters["includeUnpaired"]))
		}
		combined, err := rules.byPosition(ctx, streams, unpaired)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		return workflow.NodeOutput{combined}, nil

	case MergeCombineAll:
		combined, err := rules.all(ctx, streams)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		return workflow.NodeOutput{combined}, nil

	case MergeByFields:
		fields := fieldNames(textOf(ir.Parameters["fieldsToMatch"]), streams...)
		if len(fields) == 0 {
			return nil, fmt.Errorf("node %q: combining by fields needs at least one field to match on", ir.Name)
		}
		second := fields
		if others := textOf(ir.Parameters["fieldsInInput2"]); strings.TrimSpace(others) != "" && len(streams) > 1 {
			if second = fieldNames(others, streams[1]); len(second) != len(fields) {
				return nil, fmt.Errorf("node %q: %q has %d names and %q has %d; each name needs its counterpart", ir.Name, "Fields in Input 2", len(second), "Fields to match", len(fields))
			}
		}
		if rules.clash == MergeClashSuffix && len(streams) > 2 {
			return nil, fmt.Errorf("node %q: %w", ir.Name, errSuffixInputs)
		}
		combined, err := rules.byFields(ctx, streams, fields, second)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		return workflow.NodeOutput{combined}, nil

	default:
		return nil, fmt.Errorf("node %q: merge mode %q is not supported", ir.Name, mode)
	}
}

// mergePart is an item that goes into a combined one, and the number of the input
// it came from, or 0 for one that is combined already.
type mergePart struct {
	item  workflow.Item
	input int
}

// byPosition pairs the nth item of every stream.
//
// The result is as long as the *shortest* stream: pairing position 3 of one
// stream with nothing would produce an item that claims a correspondence
// nobody established. unpaired asks for the rest of the longer ones too, each
// item on its own.
func (rules mergeRules) byPosition(ctx context.Context, streams [][]workflow.Item, unpaired bool) ([]workflow.Item, error) {
	shortest, longest := -1, 0
	for _, stream := range streams {
		if shortest < 0 || len(stream) < shortest {
			shortest = len(stream)
		}
		longest = max(longest, len(stream))
	}
	rows := max(shortest, 0)
	if unpaired {
		rows = longest
	}
	gatherer := runmemory.Gatherer{Context: ctx}
	combined := make([]workflow.Item, 0, rows)
	for index := 0; index < rows; index++ {
		row := make([]mergePart, 0, len(streams))
		for position, stream := range streams {
			if index < len(stream) {
				row = append(row, mergePart{stream[index], position + 1})
			}
		}
		if len(row) == 1 && len(streams) > 1 {
			// What it is made of is known here, unlike that of a pair.
			alone, bytes := rules.alone(row[0])
			if err := gatherer.Add(bytes); err != nil {
				return nil, err
			}
			combined = append(combined, alone)
			continue
		}
		merged, bytes := rules.join(row)
		if err := gatherer.Add(bytes); err != nil {
			return nil, err
		}
		combined = append(combined, merged)
	}
	return combined, nil
}

// all is the cross join: every item of each stream with every item of the next.
func (rules mergeRules) all(ctx context.Context, streams [][]workflow.Item) ([]workflow.Item, error) {
	gatherer := runmemory.Gatherer{Context: ctx}
	combined := []workflow.Item{}
	for index, stream := range streams {
		if index == 0 {
			combined = append(combined, stream...)
			continue
		}
		first := 0
		if index == 1 {
			first = 1
		}
		// Two short lists can make a very long one. Room for all of it is not
		// made before it is asked for.
		var crossed []workflow.Item
		for _, left := range combined {
			for _, right := range stream {
				merged, bytes := rules.join([]mergePart{{left, first}, {right, index + 1}})
				if err := gatherer.Add(bytes); err != nil {
					return nil, err
				}
				crossed = append(crossed, merged)
			}
		}
		combined = crossed
	}
	if combined == nil {
		combined = []workflow.Item{}
	}
	return combined, nil
}

// byFields joins streams on equal values of the named fields, which input 2 may
// have under other names.
//
// The join is left to right: input 1 against input 2, then that result against
// input 3. That is what n8n does and it is what makes a three-way join mean
// something rather than depending on which pair happened to be compared first.
func (rules mergeRules) byFields(ctx context.Context, streams [][]workflow.Item, fields, second []string) ([]workflow.Item, error) {
	if len(streams) == 0 {
		return []workflow.Item{}, nil
	}
	left := mergeSide{items: streams[0], fields: fields, input: 1}
	if len(streams) == 1 {
		return left.items, nil
	}
	right := mergeSide{items: streams[1], fields: second, input: 2}
	// With one input to choose from, its items pass as they came.
	oneSide := (rules.from == "input1" || rules.from == "input2") &&
		(rules.joinMode == "" || rules.joinMode == "keepMatches" || rules.joinMode == "keepNonMatches")
	if rules.joinMode == "enrichInput2" && !rules.matchesFirst || oneSide && rules.from == "input2" {
		// What input 1 does, seen from the other side: input 2's items are the
		// ones that stay, in their order.
		left, right = right, left
		if rules.joinMode == "enrichInput2" {
			rules.joinMode = "enrichInput1"
		}
	}
	for next := 2; ; next++ {
		if oneSide {
			left.items = rules.itemsByMatch(left, right)
		} else {
			joined, err := rules.joinOnFields(ctx, left, right)
			if err != nil {
				return nil, err
			}
			left.items = joined
		}
		if next >= len(streams) {
			return left.items, nil
		}
		left.input, right = 0, mergeSide{items: streams[next], fields: fields, input: next + 1}
		if rules.joinMode == "enrichInput2" {
			rules.joinMode = "enrichInput1"
		}
	}
}

// mergeSide is one of the two lists of a join, and the fields it is matched by.
type mergeSide struct {
	items  []workflow.Item
	fields []string
	input  int
}

func (rules mergeRules) joinOnFields(ctx context.Context, left, right mergeSide) ([]workflow.Item, error) {
	index := make(map[string][]int, len(right.items))
	for position, item := range right.items {
		if key, ok := rules.matchKey(item, right.fields); ok {
			index[key] = append(index[key], position)
		}
	}
	gatherer := runmemory.Gatherer{Context: ctx}

	// keepNonMatches answers with only the unmatched items from both sides:
	// matched pairs are dropped, unmatched left items keep their order,
	// then unmatched right items in their own order — matches first is
	// meaningless when there are no matches.
	if rules.joinMode == "keepNonMatches" {
		matchedRight := map[string]bool{}
		kept := []workflow.Item{}
		keep := func(item workflow.Item, input int) error {
			if rules.markSource && input > 0 {
				marked := maps.Clone(item.JSON)
				if marked == nil {
					marked = map[string]any{}
				}
				marked["_source"] = fmt.Sprintf("input%d", input)
				item.JSON = marked
				if err := gatherer.Add(runmemory.ItemOf(len(marked))); err != nil {
					return err
				}
			}
			kept = append(kept, item)
			return nil
		}
		for _, item := range left.items {
			if key, ok := rules.matchKey(item, left.fields); ok && len(index[key]) > 0 {
				matchedRight[key] = true
			} else if err := keep(item, left.input); err != nil {
				return nil, err
			}
		}
		for _, item := range right.items {
			if key, ok := rules.matchKey(item, right.fields); !ok || !matchedRight[key] {
				if err := keep(item, right.input); err != nil {
					return nil, err
				}
			}
		}
		return kept, nil
	}

	combined, later := []workflow.Item{}, []workflow.Item{}
	// unmatched keeps an item that has no match, in its place or after the pairs.
	unmatched := func(part mergePart) error {
		alone, bytes := rules.alone(part)
		if err := gatherer.Add(bytes); err != nil {
			return err
		}
		if rules.matchesFirst {
			later = append(later, alone)
		} else {
			combined = append(combined, alone)
		}
		return nil
	}
	paired := make([]bool, len(right.items))
	for _, item := range left.items {
		key, ok := rules.matchKey(item, left.fields)
		partners := index[key]
		if !ok || len(partners) == 0 {
			// keepEverything and enrichInput1 keep an unmatched left item;
			// keepMatches drops it, which is what a join means.
			if rules.joinMode == "keepEverything" || rules.joinMode == "enrichInput1" {
				if err := unmatched(mergePart{item, left.input}); err != nil {
					return nil, err
				}
			}
			continue
		}
		switch rules.matches {
		case MergeFirstMatch:
			partners = partners[:1]
		case MergeLastMatch:
			partners = partners[len(partners)-1:]
		}
		for _, position := range partners {
			paired[position] = true
			pair := []mergePart{{item, left.input}, {right.items[position], right.input}}
			if rules.joinMode == "enrichInput2" {
				// Input 1 is what enriches, so its values are the later ones.
				pair[0], pair[1] = pair[1], pair[0]
			}
			merged, bytes := rules.join(pair)
			if err := gatherer.Add(bytes); err != nil {
				return nil, err
			}
			combined = append(combined, merged)
		}
	}
	if rules.joinMode == "keepEverything" || rules.joinMode == "enrichInput2" {
		// Unmatched right-hand items come last, in their own order, so the
		// result is stable rather than depending on map iteration.
		for position, item := range right.items {
			if !paired[position] {
				if err := unmatched(mergePart{item, right.input}); err != nil {
					return nil, err
				}
			}
		}
	}
	return append(combined, later...), nil
}

// itemsByMatch is the items of one stream that have a match in the other one,
// or those that have none, as they came and in their order.
func (rules mergeRules) itemsByMatch(side, other mergeSide) []workflow.Item {
	found := make(map[string]bool, len(other.items))
	for _, item := range other.items {
		if key, ok := rules.matchKey(item, other.fields); ok {
			found[key] = true
		}
	}
	matching := rules.joinMode != "keepNonMatches"
	kept := []workflow.Item{}
	for _, item := range side.items {
		if key, ok := rules.matchKey(item, side.fields); (ok && found[key]) == matching {
			kept = append(kept, item)
		}
	}
	return kept
}

// matchKey renders the values of the join fields. An item missing one of them
// cannot match: a missing field is not a value that happens to be equal to
// another missing field.
func (rules mergeRules) matchKey(item workflow.Item, fields []string) (string, bool) {
	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		value := itemPath(item.JSON, field)
		if value == nil {
			return "", false
		}
		if rules.loose {
			// The number 1 and the text "1" are the same text.
			value = textValue(value, "")
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return "", false
		}
		parts = append(parts, string(encoded))
	}
	return strings.Join(parts, "\x00"), true
}

// alone is an item that is combined with no other: as it is, unless the fields
// carry the number of their input.
func (rules mergeRules) alone(part mergePart) (workflow.Item, int64) {
	if rules.clash != MergeClashSuffix || part.input == 0 {
		return part.item, 0
	}
	fields := make(map[string]any, len(part.item.JSON))
	addNumbered(fields, part)
	part.item.JSON = fields
	return part.item, runmemory.ItemOf(len(fields))
}

// addNumbered adds the fields of an item, each with the number of its input.
func addNumbered(fields map[string]any, part mergePart) {
	if part.input == 0 {
		maps.Copy(fields, part.item.JSON)
		return
	}
	suffix := fmt.Sprintf("_%d", part.input)
	for name, value := range part.item.JSON {
		fields[name+suffix] = value
	}
}

// fieldsOf is the fields of an item made of several, and the memory of the
// objects made inside of it.
func (rules mergeRules) fieldsOf(parts []mergePart) (fields map[string]any, bytes int64) {
	fields = map[string]any{}
	switch {
	case rules.clash == MergeClashSuffix:
		for _, part := range parts {
			addNumbered(fields, part)
		}
		return fields, 0
	case rules.clash != "":
		parts = slices.Clone(parts)
		slices.SortStableFunc(parts, func(left, right mergePart) int {
			if rules.clash == MergeClashFirst {
				left, right = right, left
			}
			return left.input - right.input
		})
	}
	for _, part := range parts {
		if !rules.nested && !rules.skipEmpty {
			maps.Copy(fields, part.item.JSON)
			continue
		}
		bytes += rules.add(fields, part.item.JSON)
	}
	return fields, bytes
}

// add puts the fields of an object into another one, over those it has. An object
// that both have is a new one, since the items it is from go on with theirs.
func (rules mergeRules) add(fields, more map[string]any) (bytes int64) {
	for name, value := range more {
		held, clash := fields[name]
		if clash && rules.skipEmpty && (value == nil || value == "") {
			continue
		}
		object, isObject := value.(map[string]any)
		if heldObject, both := held.(map[string]any); both && isObject && rules.nested {
			joined := maps.Clone(heldObject)
			if joined == nil {
				joined = map[string]any{}
			}
			bytes += rules.add(joined, object) + runmemory.MapOf(len(joined))
			value = joined
		}
		fields[name] = value
	}
	return bytes
}

// join folds several items into one.
//
// Later fields win unless the rules say otherwise, which is what "combine" means
// everywhere else in this product. Binary attachments are carried the same way,
// so an item that had a photo keeps it through a join. bytes is the memory the
// new item takes besides what it shares with them.
func (rules mergeRules) join(parts []mergePart) (merged workflow.Item, bytes int64) {
	merged.JSON, bytes = rules.fieldsOf(parts)
	for _, part := range parts {
		item := part.item
		if len(item.Binary) == 0 {
			continue
		}
		// The list of files is shared where one item has all of them, such as the
		// rows of one file or a list beside items without any.
		files, made := joinFiles(merged.Binary, item.Binary)
		if merged.Binary = files; made {
			bytes += runmemory.FilesOf(len(files))
		}
	}
	bytes += runmemory.ItemOf(len(merged.JSON))
	// The correspondence between a combined item and any one of its sources is
	// genuinely unknown, and saying so is better than pointing at the first.
	// What is known is each item it was made from, which is n8n's pairedItem
	// for a combined item: every source. Their hops are kept, so `$('X').item`
	// follows whichever of them leads to X and refuses when several lead to
	// different items of it. A source whose hop was not recorded leaves the
	// whole list off, because a walk that could not see one of them could not
	// tell that it led to X as well.
	from := make([]workflow.ItemRef, 0, len(parts))
	for _, part := range parts {
		item := part.item
		if item.Paired == nil || len(item.Paired.From) == 0 {
			return merged, bytes
		}
		from = append(from, item.Paired.From...)
	}
	if len(from) > 0 {
		merged.Paired = &workflow.PairedItem{Lost: true, From: from}
	}
	return merged, bytes + int64(max(len(from)-2, 0))*itemRefBytes
}

// itemRefBytes is one more of the places an item comes from. ItemOf has room for the
// two of a pair.
const itemRefBytes = 64

// joinFiles is two items' files, of which the later win, and whether that is a new
// list: nobody writes into one that an item has.
func joinFiles(earlier, later map[string]workflow.BinaryRef) (files map[string]workflow.BinaryRef, made bool) {
	missing := 0
	for key := range earlier {
		if _, found := later[key]; !found {
			missing++
		}
	}
	if missing == 0 {
		return later, false
	}
	files = maps.Clone(earlier)
	maps.Copy(files, later)
	return files, true
}
