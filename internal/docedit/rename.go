// Package docedit changes a workflow document the way the editor's own buttons
// do, for a caller that has no editor: it renames a node and every mention of
// it, lays the nodes out, and says what differs between two documents.
//
// A document is handled as the JSON it was read as, so a field this build does
// not know is saved as it was.
package docedit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// Document is a workflow document as JSON. Numbers are json.Number.
type Document = map[string]any

// Read parses a document.
func Read(raw []byte) (Document, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var document Document
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("read the workflow document: %w", err)
	}
	return document, nil
}

// Errors of Rename.
var (
	ErrNoNode    = errors.New("the workflow has no such node")
	ErrNameTaken = errors.New("another node has this name already")
	ErrNoName    = errors.New("a node needs a name")
	ErrAmbiguous = errors.New("several nodes have this name: give the node's id")
)

// Rename gives a node, found by its id or its name, another name, and writes
// that in every expression and script that reads the node by name. It answers
// how many other places it changed. The pinned output, which is kept by name, moves
// along.
func Rename(document Document, node, to string) (changed int, err error) {
	to = strings.TrimSpace(to)
	if to == "" {
		return 0, ErrNoName
	}
	nodes := objects(document["nodes"])
	target, err := find(nodes, node)
	if err != nil {
		return 0, err
	}
	from := text(target["name"])
	if from == to {
		return 0, nil
	}
	for _, other := range nodes {
		if text(other["name"]) == to {
			return 0, ErrNameTaken
		}
	}
	rewriter := &rewriter{from: from, to: to}
	for _, each := range nodes {
		for _, scope := range []string{"parameters", "settings"} {
			values, _ := each[scope].(map[string]any)
			for key, value := range values {
				// What an imported node was in n8n is kept word for word.
				if key != "original" {
					values[key] = rewriter.value(value)
				}
			}
		}
	}
	target["name"] = to
	if pins, _ := document["pinData"].(map[string]any); pins != nil {
		if pin, pinned := pins[from]; pinned {
			delete(pins, from)
			pins[to] = pin
		}
	}
	return rewriter.changed, nil
}

func find(nodes []map[string]any, wanted string) (map[string]any, error) {
	var named []map[string]any
	for _, node := range nodes {
		if text(node["id"]) == wanted {
			return node, nil
		}
		if text(node["name"]) == wanted {
			named = append(named, node)
		}
	}
	switch len(named) {
	case 0:
		return nil, ErrNoNode
	case 1:
		return named[0], nil
	}
	return nil, ErrAmbiguous
}

func objects(value any) []map[string]any {
	list, _ := value.([]any)
	found := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		if object, ok := entry.(map[string]any); ok {
			found = append(found, object)
		}
	}
	return found
}

func object(value any) map[string]any {
	found, _ := value.(map[string]any)
	return found
}

func text(value any) string {
	found, _ := value.(string)
	return found
}

type rewriter struct {
	from, to string
	changed  int
}

func (rewriter *rewriter) value(value any) any {
	switch value := value.(type) {
	case string:
		return rewriter.text(value)
	case []any:
		for index, item := range value {
			value[index] = rewriter.value(item)
		}
	case map[string]any:
		for key, item := range value {
			value[key] = rewriter.value(item)
		}
	}
	return value
}

// text rewrites each reference to the node in an expression or a script, in
// every form an expression reads a node by: $('Name') and $items('Name'),
// $node['Name'] and $node.Name, each also with ?. and with spaces. A quoted
// name keeps its quote. The editor does the same (renameNode in document.ts),
// and testdata/rename.json holds both to it.
func (rewriter *rewriter) text(source string) string {
	if !strings.Contains(source, "$") {
		return source
	}
	var out strings.Builder
	done := 0
	for index := 0; index < len(source); index++ {
		if source[index] != '$' || !startsName(source, index) {
			continue
		}
		replacement, start, end, found := rewriter.reference(source, index)
		if !found {
			continue
		}
		out.WriteString(source[done:start])
		out.WriteString(replacement)
		done = end
		index = end - 1
		rewriter.changed++
	}
	if done == 0 {
		return source
	}
	out.WriteString(source[done:])
	return out.String()
}

// startsName reports a $ that begins a name: not inside one (a$) and not a
// member (x.$), though a spread's three dots may stand before it.
func startsName(source string, index int) bool {
	if index == 0 {
		return true
	}
	previous := source[index-1]
	if previous == '_' || previous == '$' || previous >= '0' && previous <= '9' ||
		previous >= 'a' && previous <= 'z' || previous >= 'A' && previous <= 'Z' {
		return false
	}
	return previous != '.' || strings.HasSuffix(source[:index], "...")
}

// reference reads the reference that starts at a $, and when it is the node's
// says what takes the place of source[start:end].
func (rewriter *rewriter) reference(source string, index int) (replacement string, start, end int, found bool) {
	at := index + 1
	if strings.HasPrefix(source[at:], "node") {
		after := skipSpace(source, at+len("node"))
		if member, ok := strings.CutPrefix(source[after:], "?."); ok {
			bracket := skipSpace(source, len(source)-len(member))
			if strings.HasPrefix(source[bracket:], "[") {
				return rewriter.quoted(source, skipSpace(source, bracket+1), "]")
			}
		}
		if strings.HasPrefix(source[after:], "[") {
			return rewriter.quoted(source, skipSpace(source, after+1), "]")
		}
		return rewriter.member(source, after)
	}
	at += len(source[at:]) - len(strings.TrimPrefix(source[at:], "items"))
	at = skipSpace(source, at)
	if !strings.HasPrefix(source[at:], "(") {
		return "", 0, 0, false
	}
	return rewriter.quoted(source, skipSpace(source, at+1), "),")
}

// quoted reads a name in quotes that one of the closing characters follows.
func (rewriter *rewriter) quoted(source string, open int, closing string) (string, int, int, bool) {
	if open >= len(source) || !strings.ContainsRune("'\"`", rune(source[open])) {
		return "", 0, 0, false
	}
	quote := source[open]
	end := open + 1
	for end < len(source) && source[end] != quote {
		if source[end] == '\\' {
			end++
		} else if quote == '`' && strings.HasPrefix(source[end:], "${") {
			// A name put together at run time.
			return "", 0, 0, false
		}
		end++
	}
	if end >= len(source) {
		return "", 0, 0, false
	}
	next := skipSpace(source, end+1)
	if next >= len(source) || !strings.ContainsRune(closing, rune(source[next])) {
		return "", 0, 0, false
	}
	if name, ok := expression.Unescape(source[open+1 : end]); !ok || name != rewriter.from {
		return "", 0, 0, false
	}
	return escape(rewriter.to, quote), open + 1, end, true
}

// member reads $node.Name, where at is behind $node and its spaces.
func (rewriter *rewriter) member(source string, at int) (string, int, int, bool) {
	dot := at
	optional := strings.HasPrefix(source[at:], "?.")
	if optional {
		dot++
	}
	if dot >= len(source) || source[dot] != '.' {
		return "", 0, 0, false
	}
	start := skipSpace(source, dot+1)
	end := start
	for end < len(source) {
		char, size := utf8.DecodeRuneInString(source[end:])
		if !inName(char) {
			break
		}
		end += size
	}
	if source[start:end] != rewriter.from {
		return "", 0, 0, false
	}
	to := rewriter.to
	if isName(to) {
		return to, start, end, true
	}
	quote := byte('\'')
	if strings.Contains(to, "'") && !strings.Contains(to, `"`) {
		quote = '"'
	}
	index := "[" + string(quote) + escape(to, quote) + string(quote) + "]"
	if optional {
		index = "?." + index
	}
	return index, at, end, true
}

func skipSpace(source string, at int) int {
	for at < len(source) {
		char, size := utf8.DecodeRuneInString(source[at:])
		if !unicode.IsSpace(char) && char != '\uFEFF' {
			break
		}
		at += size
	}
	return at
}

func inName(char rune) bool {
	return char == '$' || char == '_' || unicode.IsLetter(char) || unicode.Is(unicode.Nd, char)
}

// isName reports a name that an expression reads after a dot.
func isName(name string) bool {
	for index, char := range name {
		if !inName(char) || index == 0 && unicode.Is(unicode.Nd, char) {
			return false
		}
	}
	return name != ""
}

// escape writes a name for between two quotes.
func escape(name string, quote byte) string {
	name = strings.ReplaceAll(name, `\`, `\\`)
	name = strings.ReplaceAll(name, string(quote), `\`+string(quote))
	if quote == '`' {
		return strings.ReplaceAll(name, "${", `\${`)
	}
	return strings.NewReplacer("\n", `\n`, "\r", `\r`).Replace(name)
}
