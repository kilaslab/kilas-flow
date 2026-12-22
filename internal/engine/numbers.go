package engine

import "github.com/kilaslab/kilas-flow/internal/workflow"

// maxExactInteger is the largest integer a JSON number, which is a float64
// everywhere an item is read, still tells from its neighbours: 2^53.
const maxExactInteger = 1 << 53

// jsonNumbers gives every whole number a node produced the one type numbers
// have inside an item, float64.
//
// Items are JSON, and everything that reads one (expressions, conditions, the
// nodes after it) knows the types JSON decodes to. A database driver answers
// with int64, and until the item had been through JSON `{{ $json.qty * 2 }}`
// was not a number and `{{ $json.id > 0 }}` was false, in the run and not in
// the trace of it. It is settled here, once, because an executor cannot be
// expected to know.
//
// An integer past 2^53 keeps its type: as a float64 it would silently become
// another number, and one that is only passed along, an ID of another system,
// must arrive as it was.
//
// The maps are the node's own answer and are changed in place, and only where
// there is something to change: most output has nothing to settle.
func jsonNumbers(output workflow.NodeOutput) {
	for _, items := range output {
		for _, item := range items {
			settleNumbers(item.JSON)
		}
	}
}

func settleNumbers(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for key, entry := range typed {
			if number, whole := jsonNumber(entry); whole {
				typed[key] = number
			} else {
				settleNumbers(entry)
			}
		}
	case []any:
		for index, entry := range typed {
			if number, whole := jsonNumber(entry); whole {
				typed[index] = number
			} else {
				settleNumbers(entry)
			}
		}
	}
}

// jsonNumber converts a Go integer that a float64 holds exactly.
func jsonNumber(value any) (float64, bool) {
	var number int64
	switch typed := value.(type) {
	case int64:
		number = typed
	case int32:
		number = int64(typed)
	case int:
		number = int64(typed)
	case uint32:
		number = int64(typed)
	case uint64:
		if typed > maxExactInteger {
			return 0, false
		}
		number = int64(typed)
	default:
		return 0, false
	}
	if number > maxExactInteger || number < -maxExactInteger {
		return 0, false
	}
	return float64(number), true
}
