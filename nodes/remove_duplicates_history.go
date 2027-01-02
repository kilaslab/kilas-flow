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
	"slices"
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

	// dedupeMovesKept is how many moves of a mark are remembered, for the runs that
	// made them to have them back. Those of one attempt at a run in a row are one.
	dedupeMovesKept = 100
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
	by, err := request.DedupeClaimant(ctx)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	// Which of the items are new, and why one could not be checked.
	var isNew []bool
	var failures []error
	switch textOf(ir.Parameters["logic"]) {
	case dedupeLogicIncremental:
		isNew, failures, err = dedupeAboveMark(ctx, ir, input, request, store, tenant, workflowID, scope, by, "incremental", "incrementalDedupeValue", parseDedupeNumber)
	case dedupeLogicDate:
		isNew, failures, err = dedupeAboveMark(ctx, ir, input, request, store, tenant, workflowID, scope, by, "date", "dateDedupeValue", parseDedupeDate)
	default:
		isNew, failures, err = dedupeNewKeys(ctx, ir, input, request, store, tenant, workflowID, scope, by)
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

// dedupeNewKeys reports the items whose value no earlier run let through, and of
// several in this input that share a value the first.
func dedupeNewKeys(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, store engine.DedupeStore, tenant repository.TenantScope, workflowID, scope string, by repository.DedupeClaimant) (isNew []bool, failures []error, err error) {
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
	claimed, err := store.ClaimDedupeKeys(ctx, tenant, workflowID, scope, distinct, historySize, by)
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

// dedupeMove is one step of a mark: By let through what is above From and not above To.
type dedupeMove struct {
	By   string `json:"by"`
	From string `json:"from,omitempty"`
	To   string `json:"to"`

	from, to dedupeMark
	// open is a step that the run may take over: it is as if the mark had not made it.
	open bool
}

func (move dedupeMove) holds(value dedupeMark) bool {
	return (move.From == "" || value.after(move.from)) && !value.after(move.to)
}

// readDedupeMoves reads the steps that a mark remembers. They are in order, and each
// begins where the one before it ended or after.
func readDedupeMoves(text string, by repository.DedupeClaimant, parse func(any) (dedupeMark, error)) (moves []dedupeMove, err error) {
	if text == "" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(text), &moves); err != nil {
		return nil, err
	}
	for index := range moves {
		move := &moves[index]
		move.open = by.MayTake(move.By)
		if move.to, err = parse(move.To); err == nil && move.From != "" {
			move.from, err = parse(move.From)
		}
		if err != nil {
			return nil, err
		}
	}
	return moves, nil
}

// claimDedupeMoves is what a mark remembers once by has let through values up to
// highest: of the open steps what is not above it is by's now, and so is what the mark
// rises by.
func claimDedupeMoves(moves []dedupeMove, by, mark string, highest dedupeMark, rises bool) (string, error) {
	if by == "" && len(moves) == 0 {
		return "", nil
	}
	claimed := make([]dedupeMove, 0, len(moves)+2)
	add := func(move dedupeMove) {
		if last := len(claimed) - 1; last >= 0 && claimed[last].By == move.By && claimed[last].To == move.From {
			claimed[last].To = move.To
			return
		}
		claimed = append(claimed, move)
	}
	for _, move := range moves {
		if !move.open || move.From != "" && !highest.after(move.from) {
			add(move)
			continue
		}
		rest := move
		move.By = by
		if move.to.after(highest) {
			move.To, rest.From = highest.String(), highest.String()
			add(move)
			move = rest
		}
		add(move)
	}
	if rises && by != "" {
		add(dedupeMove{By: by, From: mark, To: highest.String()})
	}
	text, err := json.Marshal(claimed[max(0, len(claimed)-dedupeMovesKept):])
	return string(text), err
}

// dedupeAboveMark reports the items whose value is above the highest one an
// earlier run let through, or in a step of the mark that this run may take over,
// then raises the mark to the highest value seen. The mark changes only from what
// this run read: when another run moved it first, the items are judged again
// against the new mark.
func dedupeAboveMark(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, store engine.DedupeStore, tenant repository.TenantScope, workflowID, scope string, by repository.DedupeClaimant, kind, key string, parse func(any) (dedupeMark, error)) (isNew []bool, failures []error, err error) {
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
		var moves []dedupeMove
		if had {
			if mark, err = parse(stored.Value); err == nil {
				moves, err = readDedupeMoves(stored.Moves, by, parse)
			}
			if err != nil {
				return nil, nil, fmt.Errorf("the stored %s mark %q does not read back: clear the deduplication history", kind, stored.Value)
			}
		}
		isNew = make([]bool, len(values))
		var highest dedupeMark
		found := false
		for index, value := range values {
			if failures[index] != nil || had && !value.after(mark) &&
				!slices.ContainsFunc(moves, func(move dedupeMove) bool { return move.open && move.holds(value) }) {
				continue
			}
			isNew[index] = true
			if !found || value.after(highest) {
				highest, found = value, true
			}
		}
		if !found {
			return isNew, failures, nil
		}
		next, rises := stored, !had || highest.after(mark)
		if rises {
			next.Value = highest.String()
		}
		if next.Moves, err = claimDedupeMoves(moves, by.String(), stored.Value, highest, rises); err != nil {
			return nil, nil, err
		}
		swapped, err := store.SwapDedupeMark(ctx, tenant, workflowID, scope, kind, stored, had, next)
		if err != nil {
			return nil, nil, err
		}
		if swapped {
			return isNew, failures, nil
		}
	}
	return nil, nil, fmt.Errorf("the %s mark kept moving under other runs of this workflow; try again", kind)
}
