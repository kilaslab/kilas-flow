package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Execution Data saves what a workflow knows about its own run on the run: up
// to ten key/value pairs, such as the customer or the order it was for, which
// the execution history then shows and filters by. It is n8n's Execution Data
// node ("save custom execution data"), and it keeps n8n's parameter shape so
// an imported node runs unchanged.
const (
	// ExecutionDataNodeType is the node's type.
	ExecutionDataNodeType = "kilasflow.executionData"
	// ExecutionDataExecutorID is the server-owned binding for it.
	ExecutionDataExecutorID = "core.executionData"
)

func executionDataNode() node.Definition {
	return node.Definition{
		Type:        ExecutionDataNodeType,
		Version:     workflow.V(1),
		DisplayName: "Execution Data",
		Description: "Saves key/value pairs on this execution, such as a customer or order ID, so you can find the run in execution history and filter by them.",
		Category:    "Core",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:tags"},
		IconColor:   "#29a568",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "dataToSave", Label: "Data to save", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add saved field"},
				Description: fmt.Sprintf("Up to %d pairs. A key is 1 to %d characters from A-Z, a-z, 0-9 and _; a value longer than %d characters is cut to that length. "+
					"Both support expressions, resolved for every item: when several items set one key, the last item's value is saved.",
					execution.MaxCustomDataEntries, execution.MaxCustomDataKeyLength, execution.MaxCustomDataValueLength),
				Groups: []node.PropertyGroup{{
					Key: "values", Label: "Saved field",
					Fields: []node.PropertyDefinition{
						{
							Key: "key", Label: "Key", Kind: node.PropertyString, Required: true,
							Description: "The name the value is saved and filtered under, such as orderId.",
						},
						{
							Key: "value", Label: "Value", Kind: node.PropertyString,
							Description: "The value to save, such as an order number: use an expression to take it from the item. Text, a number or true/false.",
						},
					},
				}},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     ExecutionDataExecutorID,
		Validate:       validateExecutionData,
	}
}

// executionDataRows reads the node's rows, refusing more than an execution
// can hold.
func executionDataRows(parameters map[string]any) ([]map[string]any, error) {
	rows, err := fixedCollectionRows(parameters["dataToSave"], "dataToSave", "saved field")
	if err != nil {
		return nil, err
	}
	if len(rows) > execution.MaxCustomDataEntries {
		return nil, fmt.Errorf("dataToSave has %d saved fields, but an execution holds at most %d", len(rows), execution.MaxCustomDataEntries)
	}
	return rows, nil
}

// validateExecutionData judges what can be judged before a run: the number of
// rows, and every key and value written as plain text. An expression is
// judged when it is resolved.
func validateExecutionData(n workflow.Node) error {
	rows, err := executionDataRows(n.Parameters)
	if err != nil {
		return err
	}
	for index, row := range rows {
		key, literal := executionDataLiteral(row["key"])
		if literal {
			if problem := execution.CustomDataKeyProblem(key); problem != "" {
				return fmt.Errorf("saved field %d: %s", index+1, problem)
			}
		}
		if value, literal := executionDataLiteral(row["value"]); literal && utf8.RuneCountInString(value) > execution.MaxCustomDataValueLength {
			return fmt.Errorf("saved field %d: the value is longer than %d characters", index+1, execution.MaxCustomDataValueLength)
		}
	}
	return nil
}

// executionDataLiteral reads a cell the author wrote as plain text, and
// reports false for one an expression decides, which only a run can judge.
// A plain string holding {{ }} is an expression, as n8n treats it.
func executionDataLiteral(value any) (string, bool) {
	if expression.IsExpression(templateStringsAsExpressions(value)) {
		return "", false
	}
	text, err := customDataText(value)
	if err != nil {
		return "", false
	}
	return text, true
}

// executeExecutionData resolves every row against every item, saves the pairs
// on the execution and passes the items on unchanged.
//
// It is n8n's node: the items go through untouched, each item sets every row,
// and when several items set one key the last item's value is the one saved.
// Two differences, both refusals where n8n is silent. A key that is not valid
// once resolved fails the node, where n8n cut it to 50 characters; and a run
// whose Execution Data nodes would save more than ten keys fails the node that
// would add the eleventh, where n8n dropped the key without a word. A value
// longer than 255 characters is cut, as n8n cuts it.
func executeExecutionData(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := executionDataRows(ir.Parameters)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	items := input["main"]
	if len(rows) == 0 || len(items) == 0 {
		return workflow.NodeOutput{passItems(items)}, nil
	}
	if request.CustomData == nil {
		return nil, fmt.Errorf("node %q: this server keeps no custom execution data, so the run cannot be tagged", ir.Name)
	}
	if request.Execution.ID == "" {
		return nil, fmt.Errorf("node %q: custom data is saved on an execution, and this run has none", ir.Name)
	}
	values := map[string]string{}
	for index, item := range items {
		scope := expressionContext(item, input, request, index)
		for rowIndex, row := range rows {
			key, value, err := resolvedExecutionDataRow(row, scope)
			if err != nil {
				return nil, fmt.Errorf("node %q: item %d, saved field %d: %w", ir.Name, request.ItemOffset+index+1, rowIndex+1, err)
			}
			values[key] = value
		}
	}
	if len(values) > execution.MaxCustomDataEntries {
		return nil, fmt.Errorf("node %q: the items set %d different keys, but an execution holds at most %d", ir.Name, len(values), execution.MaxCustomDataEntries)
	}
	tenant := repository.TenantScope{ID: request.Execution.TenantID}
	if _, err := request.CustomData.MergeCustomData(ctx, tenant, request.Execution.ID, values); err != nil {
		if errors.Is(err, execution.ErrCustomDataLimit) {
			return nil, fmt.Errorf("node %q: an execution holds at most %d custom data keys: %w", ir.Name, execution.MaxCustomDataEntries, err)
		}
		return nil, fmt.Errorf("node %q: save custom execution data: %w", ir.Name, err)
	}
	return workflow.NodeOutput{passItems(items)}, nil
}

// resolvedExecutionDataRow resolves one row's key and value for one item.
func resolvedExecutionDataRow(row map[string]any, ctx expression.Context) (string, string, error) {
	resolved, err := expression.Resolve(map[string]any{
		"key":   templateStringsAsExpressions(row["key"]),
		"value": templateStringsAsExpressions(row["value"]),
	}, ctx)
	if err != nil {
		return "", "", err
	}
	key, err := customDataText(resolved["key"])
	if err != nil {
		return "", "", fmt.Errorf("the key %w", err)
	}
	if problem := execution.CustomDataKeyProblem(key); problem != "" {
		return "", "", errors.New(problem)
	}
	value, err := customDataText(resolved["value"])
	if err != nil {
		return "", "", fmt.Errorf("the value of %q %w", key, err)
	}
	return key, execution.TruncateCustomDataValue(value), nil
}

// customDataText reads a resolved cell as the text that is saved: a string as
// written, a number or a boolean as its literal, and nothing for a missing
// value. An object or a list is refused: it has no one text a filter could
// match.
func customDataText(value any) (string, error) {
	switch typed := value.(type) {
	case nil:
		return "", nil
	case string:
		return typed, nil
	case bool:
		return strconv.FormatBool(typed), nil
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64), nil
	case int:
		return strconv.Itoa(typed), nil
	case int64:
		return strconv.FormatInt(typed, 10), nil
	case json.Number:
		return typed.String(), nil
	case map[string]any:
		return "", errors.New("is an object; save text, a number or a boolean")
	case []any:
		return "", errors.New("is a list; save text, a number or a boolean")
	default:
		if at, ok := expression.DateOf(typed); ok {
			return expression.DateText(at), nil
		}
		return "", fmt.Errorf("is a %T; save text, a number or a boolean", value)
	}
}
