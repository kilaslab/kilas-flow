package nodes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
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

// validateNewDedupeHistory refuses a value that is the same for every item, such as the
// name of a field without an expression around it: one item passed, and none ever after.
func validateNewDedupeHistory(n workflow.Node) error {
	if textOf(n.Parameters["operation"]) == dedupeOperationClear {
		return nil
	}
	valueKey := "dedupeValue"
	switch textOf(n.Parameters["logic"]) {
	case dedupeLogicIncremental:
		valueKey = "incrementalDedupeValue"
	case dedupeLogicDate:
		valueKey = "dateDedupeValue"
	default:
		if err := checkWhole(n.Parameters, "historySize", 1, dedupeMaxHistory); err != nil && !datastoreBraced(n.Parameters["historySize"]) {
			return err
		}
	}
	if value := n.Parameters[valueKey]; !holdsExpression(templateStringsAsExpressions(value)) {
		return fmt.Errorf("%s is %s for every item, so no item would pass after the first: take it from the item with an expression, such as {{ $json.id }}", valueKey, shownValue(value))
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
		return nil, fmt.Errorf("item %d: %w", request.ItemOffset+index+1, err)
	}
	if value == nil || value == "" {
		return nil, fmt.Errorf("item %d has no value to dedupe on", request.ItemOffset+index+1)
	}
	return value, nil
}

// dedupeItemValues is the value of every item, as read makes it. One that has none
// fails the step. Where the step continues on failure it fails alone: failures has its
// error, and the others are compared without it.
func dedupeItemValues[T any](ctx context.Context, ir workflow.IRNode, key string, input workflow.NodeInput, request engine.Request, read func(any) (T, error)) (values []T, failures []error, err error) {
	items := input["main"]
	values, failures = make([]T, len(items)), make([]error, len(items))
	for index, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		value, err := dedupeItemValue(ir, key, item, input, request, index)
		if err == nil {
			if values[index], err = read(value); err != nil {
				err = fmt.Errorf("item %d: %w", request.ItemOffset+index+1, err)
			}
		}
		if err != nil && !request.TolerateItemFailures {
			return nil, nil, err
		}
		failures[index] = err
	}
	return values, failures, nil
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
	// Read before anything is claimed: a run that fails at it has let nothing through.
	var retried []workflow.Item
	if request.RetriedOutput != nil {
		if retried, err = request.RetriedOutput(ctx, ir.ID, request.RunIndex); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	// Which of the items are new, and why one could not be checked.
	var isNew []bool
	var failures []error
	switch textOf(ir.Parameters["logic"]) {
	case dedupeLogicIncremental:
		isNew, failures, err = dedupeAboveMark(ctx, ir, input, request, store, tenant, workflowID, scope, "incremental", "incrementalDedupeValue", parseDedupeNumber)
	case dedupeLogicDate:
		isNew, failures, err = dedupeAboveMark(ctx, ir, input, request, store, tenant, workflowID, scope, "date", "dateDedupeValue", parseDedupeDate)
	default:
		isNew, failures, err = dedupeNewKeys(ctx, ir, input, request, store, tenant, workflowID, scope)
	}
	if err == nil && len(retried) > 0 {
		err = dedupeRetried(ctx, ir, input, request, retried, isNew, failures)
	}
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	kept, outcomes, failed := []workflow.Item{}, make(engine.ItemOutcomes, len(items)), false
	for index, item := range items {
		if failures[index] != nil {
			outcomes[index].Err, failed = fmt.Errorf("node %q: %w", ir.Name, failures[index]), true
		} else if isNew[index] {
			kept = append(kept, passItem(item))
			outcomes[index].Items = kept[len(kept)-1:]
		}
	}
	if failed {
		return nil, outcomes
	}
	return workflow.NodeOutput{kept}, nil
}

// dedupeRetried marks the items new that the run this one retries let through. That run
// failed after it, so the history has them although nothing was done with them: the
// retry, and every run after it, dropped them without a word.
func dedupeRetried(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, passed []workflow.Item, isNew []bool, failures []error) error {
	key := "dedupeValue"
	switch textOf(ir.Parameters["logic"]) {
	case dedupeLogicIncremental:
		key = "incrementalDedupeValue"
	case dedupeLogicDate:
		key = "dateDedupeValue"
	}
	digest := func(value any) (string, error) { return dedupeDigest(value), nil }
	request.TolerateItemFailures = true
	before, unread, err := dedupeItemValues(ctx, ir, key, workflow.NodeInput{"main": passed}, request, digest)
	if err != nil {
		return err
	}
	// How often it let each value through: two items may share one above a mark.
	left := make(map[string]int, len(before))
	for index, value := range before {
		if unread[index] == nil {
			left[value]++
		}
	}
	values, _, err := dedupeItemValues(ctx, ir, key, input, request, digest)
	if err != nil {
		return err
	}
	for index, value := range values {
		if failures[index] == nil && left[value] > 0 {
			isNew[index] = true
			left[value]--
		}
	}
	return nil
}

// dedupeDigest is what the history keeps of a value: a SHA-256 of its text,
// so the history holds no customer data and every row is the same size. A
// number and the string spelling it are the same value, as n8n compares them.
func dedupeDigest(value any) string {
	sum := sha256.Sum256([]byte(textValue(value, "")))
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

// dedupeNewKeys reports the items whose value no earlier run let through, and of
// several in this input that share a value the first.
func dedupeNewKeys(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, store engine.DedupeStore, tenant repository.TenantScope, workflowID, scope string) (isNew []bool, failures []error, err error) {
	historySize, err := dedupeHistorySize(ir, input, request)
	if err != nil {
		return nil, nil, err
	}
	digests, failures, err := dedupeItemValues(ctx, ir, "dedupeValue", input, request, func(value any) (string, error) { return dedupeDigest(value), nil })
	if err != nil {
		return nil, nil, err
	}
	distinct := make([]string, 0, len(digests))
	first := map[string]int{}
	for index, digest := range digests {
		if _, seen := first[digest]; !seen && failures[index] == nil {
			first[digest] = index
			distinct = append(distinct, digest)
		}
	}
	claimed, err := store.ClaimDedupeKeys(ctx, tenant, workflowID, scope, distinct, historySize)
	if err != nil {
		return nil, nil, err
	}
	isNew = make([]bool, len(digests))
	for position, digest := range distinct {
		isNew[first[digest]] = claimed[position]
	}
	return isNew, failures, nil
}

// dedupeMark is a value a mark orders: a number or an instant. The number is exact,
// as the IDs of some services are longer than a float64 holds: read as one, two that
// follow each other were the same, and the second was dropped.
type dedupeMark struct {
	number  *big.Rat
	text    string
	instant time.Time
	isTime  bool
}

func (mark dedupeMark) after(other dedupeMark) bool {
	if mark.isTime {
		return mark.instant.After(other.instant)
	}
	return mark.number.Cmp(other.number) > 0
}

func (mark dedupeMark) String() string {
	if mark.isTime {
		return mark.instant.UTC().Format(time.RFC3339Nano)
	}
	return mark.text
}

// digitsAlone is a number written with its digits alone, no longer than the store
// keeps a mark (64 characters).
var digitsAlone = regexp.MustCompile(`^[+-]?[0-9]{1,40}(\.[0-9]{1,20})?$`)

func parseDedupeNumber(value any) (dedupeMark, error) {
	text, isNumber := strings.TrimSpace(textValue(value, "")), false
	switch value.(type) {
	case string, float64, int, int64, uint64, json.Number:
		isNumber = true
	}
	if isNumber && !digitsAlone.MatchString(text) {
		number, err := strconv.ParseFloat(text, 64)
		isNumber = err == nil && !math.IsNaN(number) && !math.IsInf(number, 0)
		text = strconv.FormatFloat(number, 'g', -1, 64)
	}
	if isNumber {
		if number, ok := new(big.Rat).SetString(text); ok {
			return dedupeMark{number: number, text: text}, nil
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

// dedupeAboveMark reports the items whose value is above the highest one an
// earlier run let through, then raises the mark to the highest value seen.
// The mark moves only from the value this run read: when another run moved
// it first, the items are judged again against the new mark.
func dedupeAboveMark(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, store engine.DedupeStore, tenant repository.TenantScope, workflowID, scope, kind, key string, parse func(any) (dedupeMark, error)) (isNew []bool, failures []error, err error) {
	values, failures, err := dedupeItemValues(ctx, ir, key, input, request, parse)
	if err != nil {
		return nil, nil, err
	}
	for attempt := 0; attempt < dedupeMarkAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		stored, had, err := store.LoadDedupeMark(ctx, tenant, workflowID, scope, kind)
		if err != nil {
			return nil, nil, err
		}
		var mark dedupeMark
		if had {
			if mark, err = parse(stored); err != nil {
				return nil, nil, fmt.Errorf("the stored %s mark %q does not read back: clear the deduplication history", kind, stored)
			}
		}
		isNew = make([]bool, len(values))
		highest, raised := mark, false
		for index, value := range values {
			if failures[index] != nil || had && !value.after(mark) {
				continue
			}
			isNew[index] = true
			if !raised || value.after(highest) {
				highest, raised = value, true
			}
		}
		if !raised {
			return isNew, failures, nil
		}
		swapped, err := store.SwapDedupeMark(ctx, tenant, workflowID, scope, kind, stored, had, highest.String())
		if err != nil {
			return nil, nil, err
		}
		if swapped {
			return isNew, failures, nil
		}
	}
	return nil, nil, fmt.Errorf("the %s mark kept moving under other runs of this workflow; try again", kind)
}
