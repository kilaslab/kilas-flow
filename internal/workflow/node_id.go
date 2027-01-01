package workflow

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// maxNodeID is how many characters of a node's id the tables of runs, webhooks
// and schedules hold. PostgreSQL refuses a longer one and SQLite does not.
const maxNodeID = 64

// StorableNodeID says whether every database can keep what a node of this id
// does.
func StorableNodeID(id string) bool {
	return utf8.RuneCountInString(id) <= maxNodeID && utf8.ValidString(id) && !strings.ContainsRune(id, 0)
}

// NodeIDProblems lists the nodes whose runs a database could not keep for their
// id, as ValidationErrors, or returns nil. before is the revision the document
// was made from, or nil: a node that is in it already is left alone, as it may
// be one that never runs.
func NodeIDProblems(document Document, before *Document) error {
	known := map[string]bool{}
	if before != nil {
		for _, node := range before.Nodes {
			known[node.ID] = true
		}
	}
	problems := &ValidationErrors{}
	for index, node := range document.Nodes {
		if StorableNodeID(node.ID) || known[node.ID] {
			continue
		}
		problems.add(ValidationError{
			Code: ErrorInvalidConfig, Path: fmt.Sprintf("/nodes/%d/id", index), NodeID: node.ID,
			Message: fmt.Sprintf("the id of node %q is too long or holds a character that cannot be stored: use at most %d characters, and no NUL", node.Name, maxNodeID),
		})
	}
	if len(problems.Issues) == 0 {
		return nil
	}
	return problems
}
