// Package pysource reads the Python of a Code node without running it: what it imports
// and which of n8n's own names it uses, so that an import or a check can say what will
// be missing. It does not parse Python. It tells code from text and comments, which is
// enough for both questions.
//
// It knows nothing of the interpreter (internal/pyrun), which only worker processes
// carry.
package pysource

import (
	_ "embed"
	"slices"
	"strings"
	"sync"
)

// modules are the modules of Python's standard library, one to a line; those the
// interpreter here was built without have a - in front. internal/pyrun's TestModules
// holds the list to the interpreter.
//
//go:embed modules.txt
var modules string

// Modules is the list as it is kept.
func Modules() string { return modules }

var standard = sync.OnceValue(func() map[string]bool {
	known := map[string]bool{}
	for name := range strings.Lines(modules) {
		name = strings.TrimSpace(name)
		known[strings.TrimPrefix(name, "-")] = !strings.HasPrefix(name, "-")
	}
	return known
})

// Problem is one thing code asks for that this server's Python does not have.
type Problem struct {
	// What completes "this node's code …", as in: imports pandas.
	What string
	// Line is the line it is on, counted from 1.
	Line int
	// Certain says that the code cannot run. A name is not certain: the code may make
	// it in a way that is not seen here.
	Certain bool
}

// n8nNames are the names n8n gave code in its older Python, and has no more, that are
// not here either, with what they were.
var n8nNames = map[string]string{
	"_node": "another node's data", "_now": "the time", "_today": "the date", "_workflow": "the workflow", "_execution": "the run",
	"_prevNode": "the previous node", "_vars": "variables", "_env": "environment variables", "_jmespath": "JMESPath", "_getWorkflowStaticData": "static data",
	"_runIndex": "the run's index", "_secrets": "secrets", "_query": "a tool's question",
}

// Problems lists what code asks for and will not get. An import inside a function or a
// try is left out: code may have an answer to it that is not there.
func Problems(source string) []Problem {
	var found []Problem
	seen := map[string]bool{}
	note := func(problem Problem) {
		if !seen[problem.What] {
			seen[problem.What] = true
			found = append(found, problem)
		}
	}
	for _, statement := range statements(source) {
		if !statement.indented {
			for _, name := range imports(statement.words) {
				if has, known := standard()[name]; !known {
					note(Problem{What: "imports " + name + ", a package from outside Python's standard library", Line: statement.line, Certain: true})
				} else if !has {
					note(Problem{What: "imports " + name + ", a part of Python that is left out here", Line: statement.line, Certain: true})
				}
			}
		}
		for index, word := range statement.words {
			if what := n8nNames[word.text]; what != "" && !(index > 0 && statement.words[index-1].text == ".") && !assigned(source, word.text) {
				note(Problem{What: "uses " + word.text + ", n8n's older name for " + what, Line: word.line})
			}
		}
	}
	return found
}

// assigned reports that the code makes the name itself, as far as a look can tell.
func assigned(source, name string) bool {
	for line := range strings.Lines(source) {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, name); ok {
			rest = strings.TrimSpace(rest)
			if strings.HasPrefix(rest, "=") && !strings.HasPrefix(rest, "==") || strings.HasPrefix(rest, ":") {
				return true
			}
		}
		if strings.HasPrefix(line, "def "+name+"(") || strings.HasPrefix(line, "for "+name+" ") || strings.HasSuffix(strings.TrimSuffix(line, ":"), " as "+name) {
			return true
		}
	}
	return false
}

// imports are the top names of the modules a statement imports.
func imports(words []word) []string {
	if len(words) < 2 {
		return nil
	}
	top := func(at int) string {
		if at < len(words) && isName(words[at].text) {
			return words[at].text
		}
		return ""
	}
	switch words[0].text {
	case "from":
		if name := top(1); name != "" && slices.ContainsFunc(words, func(w word) bool { return w.text == "import" }) {
			return []string{name}
		}
	case "import":
		var names []string
		for at := 1; at < len(words); at++ {
			if words[at-1].text == "," || at == 1 {
				if name := top(at); name != "" {
					names = append(names, name)
				}
			}
		}
		return names
	}
	return nil
}

func isName(text string) bool {
	return text != "" && (text[0] == '_' || text[0] >= 'a' && text[0] <= 'z' || text[0] >= 'A' && text[0] <= 'Z' || text[0] >= 0x80)
}

// word is a name, a number or one other character. Text and comments give none.
type word struct {
	text string
	line int
}

// statement is a logical line, or a part of one between semicolons.
type statement struct {
	words    []word
	line     int
	indented bool
}

func statements(source string) []statement {
	var all []statement
	current, line, depth, fresh, indented := statement{}, 1, 0, true, false
	end := func() {
		if len(current.words) > 0 {
			all = append(all, current)
		}
		current = statement{}
	}
	add := func(text string) {
		if len(current.words) == 0 {
			current.line, current.indented = line, indented
		}
		current.words = append(current.words, word{text: text, line: line})
		fresh = false
	}
	for at := 0; at < len(source); {
		c := source[at]
		switch {
		case c == '\n':
			if depth == 0 {
				end()
				fresh, indented = true, false
			}
			line++
			at++
		case c == '\\' && at+1 < len(source) && (source[at+1] == '\n' || source[at+1] == '\r'):
			at++
			if source[at] == '\r' {
				at++
			}
			if at < len(source) && source[at] == '\n' {
				line++
				at++
			}
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			if fresh && c != '\r' {
				indented = true
			}
			at++
		case c == '#':
			for at < len(source) && source[at] != '\n' {
				at++
			}
		case c == '"' || c == '\'':
			length, lines := text(source[at:])
			add(`""`)
			at += length
			line += lines
		case c == ';' && depth == 0:
			end()
			at++
		case isName(source[at : at+1]), c >= '0' && c <= '9':
			from := at
			for at < len(source) && (isName(source[at:at+1]) || source[at] >= '0' && source[at] <= '9') {
				at++
			}
			// The letters in front of a text belong to it, as in r"\d" and f"{x}".
			if at < len(source) && (source[at] == '"' || source[at] == '\'') && at-from <= 2 && strings.Trim(strings.ToLower(source[from:at]), "rbfut") == "" {
				continue
			}
			add(source[from:at])
		default:
			switch c {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth = max(depth-1, 0)
			}
			add(source[at : at+1])
			at++
		}
	}
	end()
	return all
}

// text measures the text that source begins with, and the lines in it.
func text(source string) (length, lines int) {
	quote := source[:1]
	if strings.HasPrefix(source, strings.Repeat(quote, 3)) {
		quote = source[:3]
	}
	at := len(quote)
	for at < len(source) {
		switch {
		case source[at] == '\\':
			if at+1 < len(source) && source[at+1] == '\n' {
				lines++
			}
			at += 2
			continue
		case strings.HasPrefix(source[at:], quote):
			return at + len(quote), lines
		case source[at] == '\n':
			if len(quote) == 1 {
				// Never closed: a syntax error, which the interpreter tells better.
				return at, lines
			}
			lines++
		}
		at++
	}
	return len(source), lines
}
