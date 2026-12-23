package expression

import (
	"strings"
	"sync"
)

// parsed remembers the trees of the expressions evaluated lately.
//
// A node evaluates the same few texts for every item, and a workflow for every
// run, and reading a short one took longer than answering it. A tree depends on
// its text alone and is never changed, so one serves every run of every tenant.
var parsed = parsedExpressions{trees: map[string]node{}}

const (
	// parsedCount and parsedLength bound what is remembered: past the first
	// everything is forgotten, and a text past the second is not kept.
	parsedCount  = 2048
	parsedLength = 1024
)

type parsedExpressions struct {
	mu    sync.RWMutex
	trees map[string]node
}

func (parsed *parsedExpressions) get(body string) (node, error) {
	parsed.mu.RLock()
	tree, found := parsed.trees[body]
	parsed.mu.RUnlock()
	if found {
		return tree, nil
	}
	if len(body) > parsedLength {
		return parseExpression(body)
	}
	// The text can be a part of a whole document, and the tree holds parts of
	// the text: remembered as they are, they would keep the document.
	body = strings.Clone(body)
	tree, err := parseExpression(body)
	if err != nil {
		return tree, err
	}
	parsed.mu.Lock()
	defer parsed.mu.Unlock()
	if len(parsed.trees) >= parsedCount {
		clear(parsed.trees)
	}
	parsed.trees[body] = tree
	return tree, nil
}
