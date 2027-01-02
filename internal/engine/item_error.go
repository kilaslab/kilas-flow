package engine

import (
	"errors"
	"fmt"
	"strings"
)

// AtItem names the item that stopped a node, by its place in the node's whole input and
// counted from 1. index is its place among the count items of this call. A run of a single
// item has nothing to tell apart and keeps the error as it is.
func AtItem(node string, request Request, index, count int, err error) error {
	var suspended *SuspendError
	if err == nil || count < 2 && request.ItemOffset == 0 && !request.TolerateItemFailures || errors.As(err, &suspended) {
		return err
	}
	text, ofNode := strings.CutPrefix(err.Error(), fmt.Sprintf("node %q: ", node))
	if strings.HasPrefix(text, "item ") {
		return err
	}
	text = fmt.Sprintf("item %d: %s", request.ItemOffset+index+1, text)
	if ofNode {
		text = fmt.Sprintf("node %q: %s", node, text)
	}
	return &itemFailure{text: text, err: err}
}

// itemFailure is an error with the item it is about.
type itemFailure struct {
	text string
	err  error
}

func (failure *itemFailure) Error() string { return failure.text }
func (failure *itemFailure) Unwrap() error { return failure.err }
