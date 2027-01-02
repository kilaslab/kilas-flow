package nodes

import (
	"context"
	"fmt"
	"maps"
	"math"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/conditions"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The flow-control family's server-owned bindings.
const (
	SwitchExecutorID = "core.switch"
	FilterExecutorID = "core.filter"
	LimitExecutorID  = "core.limit"
	NoOpExecutorID   = "core.noOp"
)

// The flow-control family's node types.
const (
	SwitchNodeType = "kilasflow.switch"
	FilterNodeType = "kilasflow.filter"
	LimitNodeType  = "kilasflow.limit"
	NoOpNodeType   = "kilasflow.noOp"
)

// MaxSwitchOutputs bounds how many branches one Switch may declare.
//
// A safety limit rather than a preference: the rules come from a document, and
// a document claiming ten thousand outputs would build ten thousand ports
// before anything looked at them.
const MaxSwitchOutputs = 64

// switchNode routes each item to the branch its rules choose.
//
// Its outputs come from its own rules, which is why it needs PortsFor: a fixed
// maximum would show dead ports on the canvas and refuse to import a workflow
// with one rule more than the maximum.
func switchNode() node.Definition {
	return node.Definition{
		Type:        SwitchNodeType,
		Version:     workflow.V(1),
		DisplayName: "Switch",
		Description: "Routes each item to the first rule it matches, or to a fallback.",
		Category:    "Flow",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:signpost"},
		IconColor:   "#8b5cf6",
		Subtitle:    "{{ $parameter.mode }}",
		Inputs:      mainInput(),
		// The static list is what the picker shows for a node nobody has
		// configured yet: one branch, before any rule exists.
		Outputs: []workflow.Port{{Name: "0", DisplayName: "Rule 1", Kind: workflow.ConnectionMain}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "rules", Label: "Routing rules", Kind: node.PropertyFixedCollection, Required: true,
				Description: "Each rule has an output of its own. An item leaves by the first rule it matches, or by every one with Send to all matching outputs on.",
				TypeOptions: &node.TypeOptions{MultipleValues: true},
				Initial:     map[string]any{"values": []any{map[string]any{"conditions": oneBlankCondition()}}},
				Groups: []node.PropertyGroup{{Key: "values", Label: "Rule", Fields: []node.PropertyDefinition{
					{
						Key: "conditions", Label: "Conditions", Kind: node.PropertyConditions,
						Default: oneBlankCondition(),
					},
					{
						Key: "outputKey", Label: "Output name", Kind: node.PropertyString,
						Description: "What the output is called on the canvas. Empty numbers it: Rule 1, Rule 2.",
					},
				}}},
			},
			{
				Key: "fallbackOutput", Label: "Fallback output", Kind: node.PropertyOptions, Default: "none",
				Options: []node.PropertyOption{
					{Label: "None — drop unmatched items", Value: "none"},
					{Label: "Extra output", Value: "extra"},
					{Label: "The output of a rule", Value: "rule"},
				},
				Description: "Where an item that matched no rule goes. Without one it is dropped.",
			},
			{
				Key: "fallbackRule", Label: "Rule number", Kind: node.PropertyNumber, Default: 1,
				Description: "Unmatched items leave by the output of this rule, counted from 1.",
				VisibleWhen: []node.VisibilityCondition{{Key: "fallbackOutput", Equals: "rule"}},
			},
			{
				Key: "allMatchingOutputs", Label: "Send to all matching outputs", Kind: node.PropertyBoolean, Default: false,
				Description: "Send an item to every rule it matches rather than only the first.",
			},
		},
		SharedSettings: settingsSince020(comparedBefore020),
		ExecutorID:     SwitchExecutorID,
		Validate:       validateSwitchConfiguration,
		// A Switch that is active with such a setting runs on as it did.
		ValidateNew: validateSwitchSettings,
		PortsFor:    switchPorts,
		// An item whose rules could not be checked has matched none of them.
		FailedItemOutputFor: switchFailedItemOutput,
	}
}

// oneBlankCondition is what a new IF, Filter or Switch rule starts with: a row
// to fill in, rather than an empty list with a button to press first.
func oneBlankCondition() map[string]any {
	return map[string]any{"combinator": "and", "conditions": []any{map[string]any{
		"leftValue": "", "operator": map[string]any{"type": "string", "operation": "equals"}, "rightValue": "",
	}}}
}

// switchRule is one branch.
type switchRule struct {
	filter conditions.Filter
	name   string
}

// switchRules reads the rules parameter.
func switchRules(parameters map[string]any, item workflow.Item) ([]switchRule, error) {
	list, ok := parameters["rules"].([]any)
	if !ok {
		// n8n nests them under `values`; both forms are accepted so an import
		// needs no rewriting.
		if wrapper, wrapped := parameters["rules"].(map[string]any); wrapped {
			list, ok = wrapper["values"].([]any)
		}
		if !ok {
			return nil, fmt.Errorf("switch rules must be a list")
		}
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("a switch needs at least one rule")
	}
	if len(list) > MaxSwitchOutputs {
		return nil, fmt.Errorf("a switch may declare at most %d rules", MaxSwitchOutputs)
	}

	rules := make([]switchRule, 0, len(list))
	for index, entry := range list {
		declared, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("switch rule %d is not an object", index+1)
		}
		filter, err := readFilter(declared["conditions"], item)
		if err != nil {
			return nil, fmt.Errorf("switch rule %d: %w", index+1, err)
		}
		name := textOf(declared["outputKey"])
		if name == "" {
			name = textOf(declared["renameOutput"])
		}
		rules = append(rules, switchRule{filter: filter, name: name})
	}
	return rules, nil
}

// switchPorts is the node's declared ports for one configuration.
func switchPorts(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	inputs := mainInput()
	rules, err := switchRules(parameters, workflow.Item{})
	if err != nil {
		// An unreadable rule set still has to produce *some* ports, or the
		// compiler reports "no such port" for every connection instead of the
		// one error that explains it.
		return inputs, []workflow.Port{{Name: "0", DisplayName: "Rule 1", Kind: workflow.ConnectionMain}}
	}

	outputs := make([]workflow.Port, 0, len(rules)+1)
	for index, rule := range rules {
		label := rule.name
		if label == "" {
			label = fmt.Sprintf("Rule %d", index+1)
		}
		// The port *name* is the index as a string. n8n identifies an output
		// positionally, and a renamed output has to keep landing on the same
		// wire — so the label is what moves and the identity is what does not.
		outputs = append(outputs, workflow.Port{
			Name: fmt.Sprintf("%d", index), DisplayName: label, Kind: workflow.ConnectionMain,
		})
	}
	if textOf(parameters["fallbackOutput"]) == "extra" {
		outputs = append(outputs, workflow.Port{
			Name: fmt.Sprintf("%d", len(rules)), DisplayName: "Fallback", Kind: workflow.ConnectionMain,
		})
	}
	return inputs, outputs
}

func validateSwitchConfiguration(n workflow.Node) error {
	rules, err := switchRules(n.Parameters, workflow.Item{})
	if err != nil {
		return err
	}
	_, err = switchFallback(n.Parameters, len(rules))
	return err
}

// validateSwitchSettings refuses a setting the Switch would not run as written.
// A fallback of 1 or "bogus", a "true" in quotes, n8n's own options object and
// n8n's expression mode all saved, and the run then dropped every item that
// matched no rule while it succeeded. The editor offers none of them; a
// document written by hand, by the API or by an agent can hold any.
func validateSwitchSettings(n workflow.Node) error {
	parameters := n.Parameters
	switch fallback := parameters["fallbackOutput"].(type) {
	case nil:
	case string:
		if fallback != "none" && fallback != "extra" && fallback != "rule" {
			return fmt.Errorf("fallbackOutput is %q; use none, extra or rule (with fallbackRule for the rule's number)", fallback)
		}
	default:
		return fmt.Errorf("fallbackOutput is %v; use none, extra or rule (with fallbackRule for the rule's number)", fallback)
	}
	switch all := parameters["allMatchingOutputs"].(type) {
	case nil, bool:
	default:
		return fmt.Errorf("allMatchingOutputs is %v; turn it on or off (true or false, not text)", all)
	}
	if options, isMap := parameters["options"].(map[string]any); isMap {
		for _, key := range []string{"fallbackOutput", "allMatchingOutputs", "ignoreCase", "renameFallbackOutput"} {
			if _, present := options[key]; present {
				return fmt.Errorf("options.%s is how n8n writes it, and this Switch does not read it there; set %s on the node itself, or import the workflow from n8n", key, key)
			}
		}
	}
	if mode, present := parameters["mode"]; present && mode != nil && textOf(mode) != "rules" {
		return fmt.Errorf("mode is %q; this Switch routes by its rules only (n8n's expression mode does not run here)", textOf(mode))
	}
	return nil
}

// switchFallback is the output that items go to which matched none of the
// rules, or -1 where they are dropped.
func switchFallback(parameters map[string]any, rules int) (int, error) {
	switch textOf(parameters["fallbackOutput"]) {
	case "extra":
		return rules, nil
	case "rule":
		number, readable := numericParameter(parameters, "fallbackRule")
		if parameters["fallbackRule"] == nil {
			number, readable = 1, true
		}
		if !readable || number != math.Trunc(number) || number < 1 || int(number) > rules {
			return -1, fmt.Errorf("the fallback output is that of rule %s, and the rules are 1 to %d", textValue(parameters["fallbackRule"], ""), rules)
		}
		return int(number) - 1, nil
	}
	return -1, nil
}

// switchFailedItemOutput is the output for an item that the rules could not be
// checked for: where one goes that matches none.
func switchFailedItemOutput(parameters map[string]any) string {
	rules, err := switchRules(parameters, workflow.Item{})
	if err != nil {
		return workflow.FailedItemDropped
	}
	if fallback, err := switchFallback(parameters, len(rules)); err == nil && fallback >= 0 {
		return fmt.Sprintf("%d", fallback)
	}
	return workflow.FailedItemDropped
}

// executeSwitch routes each item to the branches its rules choose.
func executeSwitch(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Every declared port gets a stream, empty where nothing matched. Returning
	// only the matched branch aborts the whole execution on the runner's output
	// arity check, and an empty stream is what tells the runner not to run the
	// branch below it.
	output := make(workflow.NodeOutput, len(ir.Definition.Outputs))
	for index := range output {
		output[index] = []workflow.Item{}
	}

	all := ir.Parameters["allMatchingOutputs"] == true
	for index, item := range input["main"] {
		scope := comparisonContext(item, input, request, index)
		resolved, err := expression.Resolve(ir.Parameters, scope)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		rules, err := switchRules(resolved, item)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}

		matched := false
		for ruleIndex, rule := range rules {
			passed, err := filterPasses(ctx, rule.filter, &scope, ir.Settings)
			if err != nil {
				return nil, fmt.Errorf("node %q: item %d: rule %d: %w", ir.Name, request.ItemOffset+index+1, ruleIndex+1, err)
			}
			if !passed {
				continue
			}
			matched = true
			if ruleIndex < len(output) {
				output[ruleIndex] = append(output[ruleIndex], routedItem(ir, item, index))
			}
			if !all {
				break
			}
		}
		// An unmatched item is dropped unless a fallback output exists, which
		// is what n8n does — silently, and this node says so in the parameter's
		// own description rather than inventing a branch.
		if matched {
			continue
		}
		fallback, err := switchFallback(resolved, len(rules))
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		if fallback >= 0 && fallback < len(output) {
			output[fallback] = append(output[fallback], routedItem(ir, item, index))
		}
	}
	return output, nil
}

// routedItem keeps an item's provenance across a branch.
//
// A routing node changes the item count per port, so the runner cannot infer
// where an item came from — each one keeps the origin it arrived with, which is
// what makes a reach-back from either branch land on the right item.
func routedItem(ir workflow.IRNode, item workflow.Item, index int) workflow.Item {
	routed := passItem(item)
	if routed.Paired == nil {
		routed.Paired = &workflow.PairedItem{SourceNodeID: ir.ID, SourcePort: "main", ItemIndex: index}
	}
	return routed
}

// filterNode keeps the items its conditions match.
func filterNode() node.Definition {
	return node.Definition{
		Type:             FilterNodeType,
		Version:          workflow.V(1),
		DisplayName:      "Filter",
		Description:      "Passes on only the items whose conditions match.",
		Category:         "Flow",
		Group:            []node.NodeGroup{node.GroupTransform},
		Icon:             &node.NodeIcon{Light: "builtin:filter"},
		IconColor:        "#8b5cf6",
		Inputs:           mainInput(),
		Outputs:          mainOutput(),
		FailedItemOutput: workflow.FailedItemDropped,
		Parameters: []node.PropertyDefinition{{
			Key: "conditions", Label: "Conditions", Kind: node.PropertyConditions, Required: true,
			Description: "Only items matching these conditions are passed on.",
			Initial:     oneBlankCondition(),
		}},
		SharedSettings: settingsSince020(comparedBefore020),
		ExecutorID:     FilterExecutorID,
		Validate:       validateFilterConfiguration,
	}
}

func validateFilterConfiguration(n workflow.Node) error {
	_, err := readFilter(n.Parameters["conditions"], workflow.Item{})
	return err
}

func executeFilter(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	kept := []workflow.Item{}
	for index, item := range input["main"] {
		scope := comparisonContext(item, input, request, index)
		resolved, err := expression.Resolve(ir.Parameters, scope)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		filter, err := readFilter(resolved["conditions"], item)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		passed, err := filterPasses(ctx, filter, &scope, ir.Settings)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		if passed {
			kept = append(kept, routedItem(ir, item, index))
		}
	}
	return workflow.NodeOutput{kept}, nil
}

// limitNode truncates a stream.
func limitNode() node.Definition {
	return node.Definition{
		Type:        LimitNodeType,
		Version:     workflow.V(1),
		DisplayName: "Limit",
		Description: "Passes on at most a fixed number of items.",
		Category:    "Flow",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:list-end"},
		IconColor:   "#8b5cf6",
		Subtitle:    "{{ $parameter.maxItems }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "maxItems", Label: "Max items", Kind: node.PropertyNumber, Default: 1,
				Description: "How many items to keep.",
			},
			{
				Key: "keep", Label: "Keep", Kind: node.PropertyOptions, Default: "firstItems",
				Options: []node.PropertyOption{
					{Label: "First items", Value: "firstItems"},
					{Label: "Last items", Value: "lastItems"},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     LimitExecutorID,
		Validate:       validateLimitConfiguration,
		ValidateNew:    wholeNumberFrom1("maxItems", "Max items"),
		// The first or last N are positions in the batch: one item at a time,
		// every item is the first, and none is ever dropped.
		WholeBatch: true,
	}
}

func validateLimitConfiguration(n workflow.Node) error {
	if max, ok := numericParameter(n.Parameters, "maxItems"); ok && max < 1 {
		return fmt.Errorf("maxItems must be at least 1")
	}
	switch keep := textOf(n.Parameters["keep"]); keep {
	case "", "firstItems", "lastItems":
		return nil
	default:
		return fmt.Errorf("keep %q is not supported", keep)
	}
}

func executeLimit(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := passItems(input["main"])
	if len(items) == 0 {
		return workflow.NodeOutput{items}, nil
	}
	authored := ir.Parameters
	// A failure is one for the batch: one for each item would hand on as many as came.
	ir, err := batchParameters(ir, input, request, limitNode, "maxItems", "keep")
	if err != nil {
		return nil, &engine.BatchFailure{Err: err}
	}
	maximum, err := countParameter(authored, ir.Parameters, "maxItems", "Max items", 0, 1)
	if err != nil {
		return nil, &engine.BatchFailure{Err: fmt.Errorf("node %q: %w", ir.Name, err)}
	}
	if len(items) > maximum {
		if textOf(ir.Parameters["keep"]) == "lastItems" {
			items = items[len(items)-maximum:]
		} else {
			items = items[:maximum]
		}
	}
	return workflow.NodeOutput{items}, nil
}

// noOpNode passes its input through unchanged.
//
// It looks pointless and is not: n8n workflows use it as a join point and as a
// labelled marker on the canvas, and without it a single No Op made an entire
// imported workflow unactivatable.
func noOpNode() node.Definition {
	return node.Definition{
		Type:           NoOpNodeType,
		Version:        workflow.V(1),
		DisplayName:    "No Operation",
		Description:    "Passes items through unchanged. Useful as a join point or a label.",
		Category:       "Flow",
		Group:          []node.NodeGroup{node.GroupTransform},
		Icon:           &node.NodeIcon{Light: "builtin:arrow-right"},
		IconColor:      "#64748b",
		Inputs:         mainInput(),
		Outputs:        mainOutput(),
		Parameters:     []node.PropertyDefinition{},
		SharedSettings: sharedSettings(),
		ExecutorID:     NoOpExecutorID,
	}
}

func executeNoOp(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return workflow.NodeOutput{passItems(input["main"])}, nil
}

// mergeInputName is the port name for one of Merge's inputs.
func mergeInputName(index int) string { return fmt.Sprintf("input%d", index+1) }

// mergePorts gives Merge as many inputs as it was told to take.
func mergePorts(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	count := 2
	if declared, ok := numericParameter(parameters, "numberInputs"); ok && declared >= 2 {
		count = int(declared)
	}
	if count > MaxMergeInputs {
		count = MaxMergeInputs
	}
	inputs := make([]workflow.Port, 0, count)
	for index := 0; index < count; index++ {
		inputs = append(inputs, workflow.Port{
			Name: mergeInputName(index), DisplayName: fmt.Sprintf("Input %d", index+1),
			Kind: workflow.ConnectionMain,
		})
	}
	return inputs, mainOutput()
}

// mergeRequiredInputs names the inputs a Merge cannot run without.
//
// Choosing a branch means both branches have to have arrived, so in
// `chooseBranch` mode the first two inputs are required, as in n8n. Every
// other mode runs on whichever inputs received items.
func mergeRequiredInputs(parameters map[string]any, _ workflow.TypeVersion) []string {
	if textOf(parameters["mode"]) != MergeChooseBranch {
		return nil
	}
	return []string{mergeInputName(0), mergeInputName(1)}
}

// MaxMergeInputs bounds how many streams one Merge may take, for the same
// reason a Switch's rules are bounded: the number comes from a document.
const MaxMergeInputs = 32

// mergeStreams is every input's items, in port order.
func mergeStreams(ir workflow.IRNode, input workflow.NodeInput) [][]workflow.Item {
	streams := make([][]workflow.Item, 0, len(ir.Definition.Inputs))
	for _, port := range ir.Definition.Inputs {
		if port.Kind != workflow.ConnectionMain {
			continue
		}
		streams = append(streams, passItems(input[port.Name]))
	}
	return streams
}

// Merge's modes, as n8n names them.
const (
	MergeAppend       = "append"
	MergeCombine      = "combine"
	MergeChooseBranch = "chooseBranch"
	MergeCombineAll   = "combineAll"
	MergeByFields     = "combineByFields"
	// The values of the Merge node's "Multiple matches".
	MergeAllMatches = "all"
	MergeFirstMatch = "first"
	MergeLastMatch  = "last"
	MergeByPosition = "combineByPosition"
)

func validateMergeMode(n workflow.Node) error {
	mode := textOf(n.Parameters["mode"])
	switch mode {
	case "", MergeAppend, MergeChooseBranch, MergeCombineAll, MergeByFields, MergeByPosition:
	case MergeCombine:
		// n8n's `combine` names a family, not a mode: which one is decided by
		// `combineBy`. Reading it here keeps the imported value working
		// unchanged rather than making the importer rewrite it.
		switch textOf(n.Parameters["combineBy"]) {
		case "", "combineByFields", "combineByPosition", "combineAll":
		default:
			return fmt.Errorf("combineBy %q is not supported", n.Parameters["combineBy"])
		}
	default:
		return fmt.Errorf("mode %q is not supported", mode)
	}
	if count, ok := numericParameter(n.Parameters, "numberInputs"); ok {
		if count < 2 {
			return fmt.Errorf("numberInputs must be at least 2")
		}
		if count > MaxMergeInputs {
			return fmt.Errorf("numberInputs must not exceed %d", MaxMergeInputs)
		}
	}
	if textOf(n.Parameters["mode"]) == MergeByFields {
		for _, field := range []struct{ label, key string }{{"Fields to match", "fieldsToMatch"}, {"Fields in Input 2", "fieldsInInput2"}} {
			if err := refuseMarker(field.label, n.Parameters[field.key]); err != nil {
				return err
			}
		}
	}
	if textOf(n.Parameters["mode"]) == MergeByFields && strings.TrimSpace(textOf(n.Parameters["fieldsToMatch"])) == "" {
		return fmt.Errorf("combining by fields needs at least one field to match on")
	}
	return nil
}

// validateNewMerge refuses what a Merge would read as its default.
func validateNewMerge(n workflow.Node) error {
	parameters := n.Parameters
	if textOf(parameters["mode"]) == MergeCombine {
		// As executeMerge reads it.
		parameters = maps.Clone(parameters)
		parameters["mode"] = defaultString(textOf(parameters["combineBy"]), MergeByFields)
		if err := validateMergeMode(workflow.Node{Parameters: parameters}); err != nil {
			return err
		}
	}
	inputs := 2
	if count, isNumber := numericParameter(parameters, "numberInputs"); isNumber {
		if err := checkWhole(parameters, "numberInputs", 2, MaxMergeInputs); err != nil {
			return err
		}
		inputs = int(count)
	} else if !unwritten(parameters["numberInputs"]) || holdsExpression(parameters["numberInputs"]) {
		// The ports are drawn from it, before any run.
		return fmt.Errorf("numberInputs must be a number from 2 to %d, and not text or an expression", MaxMergeInputs)
	}
	switch textOf(parameters["mode"]) {
	case MergeChooseBranch:
		return checkWhole(parameters, "chooseBranch", 1, inputs)
	case MergeByPosition:
		return checkSwitch(parameters, "includeUnpaired")
	case MergeByFields:
		if err := refuseExpression("Fields to match", parameters["fieldsToMatch"]); err != nil {
			return err
		}
		return refuseUnlisted(mergeNode(), parameters, "joinMode", "outputDataFrom")
	}
	return nil
}
