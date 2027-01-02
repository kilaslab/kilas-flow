package nodes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datetime"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Remove Duplicates across executions: n8n's "remove items processed in
// previous executions" and "clear deduplication history". The history lives
// in the engine's DedupeStore, not in the workflow's static data, so it can
// hold thousands of values without crowding a Code node's static data out of
// its cap, and so two runs of the same workflow at once cannot both let the
// same value through.

const (
	dedupeOperationSeen  = "removeItemsSeenInPreviousExecutions"
	dedupeOperationClear = "clearDeduplicationHistory"

	dedupeLogicKeys        = "removeItemsWithAlreadySeenKeys"
	dedupeLogicIncremental = "removeItemsUpToStoredIncrementalKey"
	dedupeLogicDate        = "removeItemsUpToStoredDate"

	dedupeScopeNode     = "node"
	dedupeScopeWorkflow = "workflow"

	dedupeDefaultHistory = 10000
	// dedupeMaxHistory bounds one scope's keys: past this the history is a
	// table scan no deduplication is worth.
	dedupeMaxHistory = 1_000_000

	// dedupeMarkAttempts is how often a mark is re-read when another run
	// moved it between the read and the write.
	dedupeMarkAttempts = 16
)

func validateDedupeHistoryConfiguration(n workflow.Node) error {
	switch scope := textOf(n.Parameters["scope"]); scope {
	case "", dedupeScopeNode, dedupeScopeWorkflow:
	default:
		return fmt.Errorf("scope %q is not supported", scope)
	}
	if textOf(n.Parameters["operation"]) == dedupeOperationClear {
		switch mode := textOf(n.Parameters["mode"]); mode {
		case "", "cleanDatabase":
			return nil
		default:
			return fmt.Errorf("clearing mode %q is not supported", mode)
		}
	}
	valueKey := ""
	switch logic := textOf(n.Parameters["logic"]); logic {
	case "", dedupeLogicKeys:
		valueKey = "dedupeValue"
		if size, literal := n.Parameters["historySize"].(float64); literal && (size < 1 || size > dedupeMaxHistory || size != math.Trunc(size)) {
			return fmt.Errorf("the history size must be a whole number from 1 to %d, not %v", dedupeMaxHistory, size)
		}
	case dedupeLogicIncremental:
		valueKey = "incrementalDedupeValue"
	case dedupeLogicDate:
		valueKey = "dateDedupeValue"
	default:
		return fmt.Errorf("logic %q is not supported", logic)
	}
	if value, ok := n.Parameters[valueKey]; !ok || value == nil || value == "" {
		return fmt.Errorf("the value to dedupe on is required: set %s to an expression such as {{ $json.id }}", valueKey)
	}
	return nil
}

// dedupeTarget is where a node's history lives: the store, the execution's
// tenant and workflow, and the scope.
func dedupeTarget(ir workflow.IRNode, request engine.Request) (engine.DedupeStore, repository.TenantScope, string, string, error) {
	if request.Dedupe == nil {
		return nil, repository.TenantScope{}, "", "", errors.New("this server keeps no deduplication history, so items seen in previous executions cannot be told apart")
	}
	workflowID := request.Execution.WorkflowID
	if workflowID == "" {
		return nil, repository.TenantScope{}, "", "", errors.New("deduplication history belongs to a saved workflow: save the workflow, then run it again")
	}
	scope := "workflow"
	if textOf(ir.Parameters["scope"]) != dedupeScopeWorkflow {
		id := ir.ID
		if id == "" {
			id = ir.Name
		}
		scope = "node:" + id
	}
	return request.Dedupe, repository.TenantScope{ID: request.Execution.TenantID}, workflowID, scope, nil
}

// dedupeItemValue resolves one item's value for key, which is usually an
// expression such as {{ $json.id }}.
func dedupeItemValue(ir workflow.IRNode, key string, item workflow.Item, input workflow.NodeInput, request engine.Request, index int) (any, error) {
	value, err := resolveDedupeParameter(ir.Parameters[key], expressionContext(item, input, request, index))
	if err != nil {
		return nil, fmt.Errorf("item %d: %w", request.ItemOffset+index, err)
	}
	if value == nil || value == "" {
		return nil, fmt.Errorf("item %d has no value to dedupe on", request.ItemOffset+index)
	}
	return value, nil
}

// resolveDedupeParameter resolves one authored parameter, whose plain string
// holding {{ }} is an expression as n8n treats it.
func resolveDedupeParameter(authored any, ctx expression.Context) (any, error) {
	resolved, err := expression.Resolve(map[string]any{"value": templateStringsAsExpressions(authored)}, ctx)
	if err != nil {
		return nil, err
	}
	return resolved["value"], nil
}

func executeClearDedupeHistory(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	store, tenant, workflowID, scope, err := dedupeTarget(ir, request)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if err := store.ClearDedupe(ctx, tenant, workflowID, scope); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return workflow.NodeOutput{passItems(input["main"])}, nil
}

func executeDedupeAgainstHistory(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	items := input["main"]
	store, tenant, workflowID, scope, err := dedupeTarget(ir, request)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if len(items) == 0 {
		return workflow.NodeOutput{[]workflow.Item{}}, nil
	}
	var kept []workflow.Item
	switch textOf(ir.Parameters["logic"]) {
	case dedupeLogicIncremental:
		kept, err = dedupeAboveMark(ctx, ir, input, request, store, tenant, workflowID, scope, "incremental", "incrementalDedupeValue", parseDedupeNumber)
	case dedupeLogicDate:
		kept, err = dedupeAboveMark(ctx, ir, input, request, store, tenant, workflowID, scope, "date", "dateDedupeValue", parseDedupeDate)
	default:
		kept, err = dedupeNewKeys(ctx, ir, input, request, store, tenant, workflowID, scope)
	}
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return workflow.NodeOutput{kept}, nil
}

// dedupeDigest is what the history keeps of a value: a SHA-256 of its text,
// so the history holds no customer data and every row is the same size. A
// number and the string spelling it are the same value, as n8n compares them.
// A date keeps the text that the history's rows were made of, where one in UTC
// ends in +00:00: with Z, every date seen so far would count as new.
func dedupeDigest(value any) string {
	text := textValue(value, "")
	if date, isDate := expression.DateOf(value); isDate {
		text = date.Format("2006-01-02T15:04:05.000-07:00")
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func dedupeHistorySize(ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (int, error) {
	raw, ok := ir.Parameters["historySize"]
	if !ok || raw == nil || raw == "" {
		return dedupeDefaultHistory, nil
	}
	value, err := resolveDedupeParameter(raw, expressionContext(input["main"][0], input, request, 0))
	if err != nil {
		return 0, fmt.Errorf("history size: %w", err)
	}
	size, ok := numericValue(value)
	if text, isText := value.(string); isText {
		parsed, parseErr := strconv.ParseFloat(strings.TrimSpace(text), 64)
		size, ok = parsed, parseErr == nil
	}
	if !ok || size < 1 || size > dedupeMaxHistory || size != math.Trunc(size) {
		return 0, fmt.Errorf("the history size must be a whole number from 1 to %d, not %v", dedupeMaxHistory, value)
	}
	return int(size), nil
}

// dedupeNewKeys keeps the items whose value no earlier run let through, and
// the first of several items in this input that share a value.
func dedupeNewKeys(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, store engine.DedupeStore, tenant repository.TenantScope, workflowID, scope string) ([]workflow.Item, error) {
	historySize, err := dedupeHistorySize(ir, input, request)
	if err != nil {
		return nil, err
	}
	items := input["main"]
	itemDigests := make([]string, len(items))
	distinct := make([]string, 0, len(items))
	first := map[string]int{}
	for index, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		value, err := dedupeItemValue(ir, "dedupeValue", item, input, request, index)
		if err != nil {
			return nil, err
		}
		digest := dedupeDigest(value)
		itemDigests[index] = digest
		if _, seen := first[digest]; !seen {
			first[digest] = index
			distinct = append(distinct, digest)
		}
	}
	claimed, err := store.ClaimDedupeKeys(ctx, tenant, workflowID, scope, distinct, historySize)
	if err != nil {
		return nil, err
	}
	isNew := make(map[string]bool, len(distinct))
	for position, digest := range distinct {
		isNew[digest] = claimed[position]
	}
	kept := []workflow.Item{}
	for index, item := range items {
		digest := itemDigests[index]
		if isNew[digest] && first[digest] == index {
			kept = append(kept, passItem(item))
		}
	}
	return kept, nil
}

// dedupeMark is a value a mark orders: a number or an instant.
type dedupeMark struct {
	number  float64
	instant time.Time
	isTime  bool
}

func (mark dedupeMark) after(other dedupeMark) bool {
	if mark.isTime {
		return mark.instant.After(other.instant)
	}
	return mark.number > other.number
}

func (mark dedupeMark) String() string {
	if mark.isTime {
		return mark.instant.UTC().Format(time.RFC3339Nano)
	}
	return strconv.FormatFloat(mark.number, 'g', -1, 64)
}

func parseDedupeNumber(value any) (dedupeMark, error) {
	if number, ok := numericValue(value); ok && !math.IsNaN(number) && !math.IsInf(number, 0) {
		return dedupeMark{number: number}, nil
	}
	if text, ok := value.(string); ok {
		number, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err == nil && !math.IsNaN(number) && !math.IsInf(number, 0) {
			return dedupeMark{number: number}, nil
		}
	}
	return dedupeMark{}, fmt.Errorf("%v is not a number", value)
}

func parseDedupeDate(value any) (dedupeMark, error) {
	instant, err := datetime.Parse(value, time.UTC)
	if err != nil {
		return dedupeMark{}, fmt.Errorf("%v is not a date: %w", value, err)
	}
	return dedupeMark{instant: instant, isTime: true}, nil
}

// dedupeAboveMark keeps the items whose value is above the highest one an
// earlier run let through, then raises the mark to the highest value seen.
// The mark moves only from the value this run read: when another run moved
// it first, the items are judged again against the new mark.
func dedupeAboveMark(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, store engine.DedupeStore, tenant repository.TenantScope, workflowID, scope, kind, key string, parse func(any) (dedupeMark, error)) ([]workflow.Item, error) {
	items := input["main"]
	values := make([]dedupeMark, len(items))
	for index, item := range items {
		raw, err := dedupeItemValue(ir, key, item, input, request, index)
		if err != nil {
			return nil, err
		}
		if values[index], err = parse(raw); err != nil {
			return nil, fmt.Errorf("item %d: %w", request.ItemOffset+index, err)
		}
	}
	for attempt := 0; attempt < dedupeMarkAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		stored, had, err := store.LoadDedupeMark(ctx, tenant, workflowID, scope, kind)
		if err != nil {
			return nil, err
		}
		var mark dedupeMark
		if had {
			if mark, err = parse(stored); err != nil {
				return nil, fmt.Errorf("the stored %s mark %q does not read back: clear the deduplication history", kind, stored)
			}
		}
		kept := []workflow.Item{}
		highest, raised := mark, false
		for index, item := range items {
			if had && !values[index].after(mark) {
				continue
			}
			kept = append(kept, passItem(item))
			if !raised || values[index].after(highest) {
				highest, raised = values[index], true
			}
		}
		if !raised {
			return kept, nil
		}
		swapped, err := store.SwapDedupeMark(ctx, tenant, workflowID, scope, kind, stored, had, highest.String())
		if err != nil {
			return nil, err
		}
		if swapped {
			return kept, nil
		}
	}
	return nil, fmt.Errorf("the %s mark kept moving under other runs of this workflow; try again", kind)
}
