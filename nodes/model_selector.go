package nodes

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// ModelSelectorNodeType chooses one of several chat models for each item.
	ModelSelectorNodeType = "kilasflow.modelSelector"
	// ModelSelectorExecutorID runs it.
	ModelSelectorExecutorID = "core.modelSelector"
	// MaxSelectorModels is how many models one selector takes, as in n8n.
	MaxSelectorModels = 10

	modelKind         = "model"
	modelSelectorKind = "modelSelector"
	numberInputsKey   = "numberInputs"
	selectorRulesKey  = "rules"
	selectorRuleGroup = "rule"
	modelIndexKey     = "modelIndex"
)

// modelSelectorNode sits between chat models and the node that asks one. Its
// parameter names are n8n's, so an imported workflow means the same here.
func modelSelectorNode() node.Definition {
	choices := make([]node.PropertyOption, 0, MaxSelectorModels)
	for index := 1; index <= MaxSelectorModels; index++ {
		choices = append(choices, node.PropertyOption{Label: fmt.Sprintf("Model %d", index), Value: strconv.Itoa(index)})
	}
	fewest, most := float64(2), float64(MaxSelectorModels)
	inputs, outputs := modelSelectorPorts(nil, workflow.V(1))
	return node.Definition{
		Type:        ModelSelectorNodeType,
		Version:     workflow.V(1),
		DisplayName: "Model Selector",
		Description: "Chooses which chat model answers each item, by rules you set.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:git-fork"},
		IconColor:   "#a855f7",
		Inputs:      inputs,
		Outputs:     outputs,
		Parameters: []node.PropertyDefinition{
			{
				Key: "notice", Label: "Connect this to an AI agent", Kind: node.PropertyNotice,
				Description: "Wire its Model output into the Chat Model input of an agent or a chain. " +
					"The rules read the item that node is working on, so $json is that item.",
			},
			{
				Key: numberInputsKey, Label: "Number of models", Kind: node.PropertyNumber, Default: float64(2), Required: true,
				TypeOptions: &node.TypeOptions{MinValue: &fewest, MaxValue: &most},
				Description: "How many models to choose from. Each has an input of its own.",
			},
			{
				Key: selectorRulesKey, Label: "Rules", Kind: node.PropertyFixedCollection, Required: true,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add rule"},
				Description: "Read from the top: the first rule that matches decides the model. A rule with no conditions always matches, " +
					"so put one last for everything else. An item that matches no rule fails.",
				Groups: []node.PropertyGroup{{
					Key: selectorRuleGroup, Label: "Rule",
					Fields: []node.PropertyDefinition{
						{
							Key: modelIndexKey, Label: "Model", Kind: node.PropertyOptions, Default: "1", Required: true,
							Options:     choices,
							Description: "The input whose model answers when this rule matches.",
						},
						{
							Key: "conditions", Label: "Conditions", Kind: node.PropertyConditions,
							Description: "When to use this model. Leave empty to match every item.",
						},
					},
				}},
			},
		},
		SharedSettings: settingsSince020("A date condition reads Unix seconds, such as 1767225600, as a day in January 1970."),
		ExecutorID:     ModelSelectorExecutorID,
		Validate:       validateModelSelector,
		PortsFor:       modelSelectorPorts,
	}
}

func selectorInputName(index int) string { return fmt.Sprintf("model%d", index) }

// selectorInputCount is how many model inputs the node has. A count nobody can
// use still draws the nearest one that works, and validation explains it. The
// editor mirrors this (modelSelectorInputs in ports.ts).
func selectorInputCount(parameters map[string]any) int {
	declared, ok := numericParameter(parameters, numberInputsKey)
	if !ok || declared < 2 {
		return 2
	}
	return int(math.Min(declared, MaxSelectorModels))
}

func modelSelectorPorts(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	count := selectorInputCount(parameters)
	inputs := make([]workflow.Port, 0, count)
	for index := 1; index <= count; index++ {
		inputs = append(inputs, workflow.Port{
			Name: selectorInputName(index), DisplayName: fmt.Sprintf("Model %d", index),
			Kind: workflow.ConnectionLanguageModel, Required: true, MaxConnections: 1,
		})
	}
	return inputs, []workflow.Port{{Name: "model", Kind: workflow.ConnectionLanguageModel}}
}

func validateModelSelector(n workflow.Node) error {
	if value, present := n.Parameters[numberInputsKey]; present && value != nil {
		count, ok := numericParameter(n.Parameters, numberInputsKey)
		if !ok || count != math.Trunc(count) || count < 2 || count > MaxSelectorModels {
			return fmt.Errorf("numberInputs must be a whole number from 2 to %d", MaxSelectorModels)
		}
	}
	rules, err := selectorRules(n.Parameters)
	if err != nil {
		return err
	}
	for index, rule := range rules {
		if !holdsTemplateText(rule[modelIndexKey]) {
			if _, err := selectorModelIndex(rule, selectorInputCount(n.Parameters)); err != nil {
				return fmt.Errorf("rule %d: %w", index+1, err)
			}
		}
		if _, err := readFilter(rule["conditions"], workflow.Item{}); err != nil {
			return fmt.Errorf("rule %d: %w", index+1, err)
		}
	}
	return nil
}

// selectorRules reads the rules, each `{modelIndex, conditions}`.
func selectorRules(parameters map[string]any) ([]map[string]any, error) {
	rows, _ := mapValue(parameters[selectorRulesKey])[selectorRuleGroup].([]any)
	if len(rows) == 0 {
		return nil, fmt.Errorf("add at least one rule to choose a model")
	}
	rules := make([]map[string]any, 0, len(rows))
	for index, row := range rows {
		rule, ok := row.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("rule %d is not an object", index+1)
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

// selectorModelIndex is the input a rule names, counted from 1. The editor
// stores it as text; an expression may answer with a number.
func selectorModelIndex(rule map[string]any, count int) (int, error) {
	value, present := rule[modelIndexKey]
	if !present || value == nil {
		return 1, nil
	}
	named := strings.TrimSpace(fmt.Sprint(value))
	if index, err := strconv.Atoi(named); err == nil && index >= 1 && index <= count {
		return index, nil
	}
	return 0, fmt.Errorf("it names model %q, but this node has models 1 to %d", named, count)
}

// executeModelSelector emits its rules as written beside the descriptors of its
// models. The choice depends on the item, which only the node that asks the
// model has, so that node makes it (resolveSelector).
func executeModelSelector(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	count := selectorInputCount(ir.Parameters)
	models := make([]any, 0, count)
	for index := 1; index <= count; index++ {
		descriptor, found, err := soleDescriptor(input[selectorInputName(index)], selectorInputName(index))
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if !found {
			return nil, fmt.Errorf("node %q: connect a chat model to the Model %d input", ir.Name, index)
		}
		models = append(models, descriptor)
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: map[string]any{
		"kind": modelSelectorKind, "nodeName": ir.Name, "models": models,
		selectorRulesKey: ir.Parameters[selectorRulesKey], workflow.OldResultsSetting: workflow.KeepsOldResults(ir.Settings),
	}}}}}, nil
}

// isModelDescriptor reports a descriptor that answers as a chat model.
func isModelDescriptor(descriptor map[string]any) bool {
	kind := textValue(descriptor["kind"], "")
	return kind == modelKind || kind == modelSelectorKind
}

// resolveSelector binds every model a selector can choose, so a missing
// credential or a refused address fails the run before any model is asked
// rather than on the first item that needs it.
func (backend *modelBackend) resolveSelector(ctx context.Context, nodeName string, descriptor map[string]any, request engine.Request) (resolvedModel, error) {
	selector := textValue(descriptor["nodeName"], nodeName)
	declared, _ := descriptor["models"].([]any)
	models := make([]resolvedModel, 0, len(declared))
	for index, entry := range declared {
		option, _ := entry.(map[string]any)
		if !isModelDescriptor(option) {
			return resolvedModel{}, fmt.Errorf("node %q: the Model %d input carries no chat model", selector, index+1)
		}
		model, err := backend.resolveModel(ctx, nodeName, option, request)
		if err != nil {
			return resolvedModel{}, err
		}
		models = append(models, model)
	}
	parameters := map[string]any{selectorRulesKey: descriptor[selectorRulesKey]}
	return resolvedModel{choose: func(scope expression.Context) (resolvedModel, error) {
		chosen, err := chooseModel(ctx, parameters, descriptor, len(models), scope)
		if err != nil {
			return resolvedModel{}, fmt.Errorf("node %q: %w", selector, err)
		}
		return models[chosen-1].forItem(scope)
	}}, nil
}

// chooseModel is the input named by the first rule the item matches.
func chooseModel(ctx context.Context, parameters, settings map[string]any, count int, scope expression.Context) (int, error) {
	rules, err := selectorRules(parameters)
	if err != nil {
		return 0, err
	}
	// The labels name places in the parameters of the node that asks.
	scope.ParameterLabel = nil
	scope.KeepUndefined = true
	for index, written := range rules {
		// One rule at a time: a rule after the one that matches is not read,
		// so an expression in it cannot fail the item.
		rule, err := expression.Resolve(written, scope)
		if err != nil {
			return 0, fmt.Errorf("rule %d: %w", index+1, err)
		}
		filter, err := readFilter(rule["conditions"], workflow.Item{JSON: scope.JSON})
		if err != nil {
			return 0, fmt.Errorf("rule %d: %w", index+1, err)
		}
		matched, err := filterPasses(ctx, filter, &scope, settings)
		if err != nil {
			return 0, fmt.Errorf("rule %d: %w", index+1, err)
		}
		if !matched {
			continue
		}
		chosen, err := selectorModelIndex(rule, count)
		if err != nil {
			return 0, fmt.Errorf("rule %d: %w", index+1, err)
		}
		return chosen, nil
	}
	return 0, fmt.Errorf("no rule matches this item; add a last rule with no conditions to choose a model for everything else")
}

// forItem is the model that answers one item: itself, or the one its selector
// chooses. scope is the item's, as the asking node's own expressions see it.
func (model resolvedModel) forItem(scope expression.Context) (resolvedModel, error) {
	chosen := model
	if model.choose != nil {
		var err error
		if chosen, err = model.choose(scope); err != nil {
			return resolvedModel{}, err
		}
	}
	chosen.fallback = nil
	if model.fallback != nil {
		fallback, err := model.fallback.forItem(scope)
		if err != nil {
			return resolvedModel{}, err
		}
		chosen.fallback = &fallback
	}
	return chosen, nil
}
