package parser

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
	"time"

	jsast "github.com/dop251/goja/ast"
	"github.com/dop251/goja/unistring"
)

// nested has every way to nest without an end, each as what opens a level, what is in
// the middle and what closes a level.
var nested = map[string][3]string{
	"parentheses":    {"(", "1", ")"},
	"array":          {"[", "", "]"},
	"object":         {"({a:", "1", "})"},
	"computed key":   {"({[", "1", "]:1})"},
	"index":          {"a[", "1", "]"},
	"call":           {"f(", "1", ")"},
	"optional call":  {"f?.(", "1", ")"},
	"template":       {"`${", "1", "}`"},
	"tagged":         {"f`${", "1", "}`"},
	"not":            {"!", "1", ""},
	"typeof":         {"typeof ", "1", ""},
	"await":          {"await ", "1", ""},
	"yield":          {"yield ", "1", ""},
	"sum":            {"1+(", "1", ")"},
	"minus":          {"- ", "1", ""},
	"increment":      {"++ ", "a", ""},
	"new":            {"new ", "A", ""},
	"new call":       {"new A(", "1", ")"},
	"power":          {"2**", "2", ""},
	"conditional":    {"1?", "1", ":1"},
	"alternate":      {"1?1:", "1", ""},
	"assignment":     {"a=", "1", ""},
	"arrow":          {"a=>", "1", ""},
	"arrow block":    {"a=>{", "", "}"},
	"arrow default":  {"(a=", "1", ")=>1"},
	"async arrow":    {"async a=>", "1", ""},
	"async default":  {"async (a=", "1", ")=>1"},
	"function":       {"(function(){", "", "})"},
	"default":        {"(function(a=", "1", "){})"},
	"method":         {"({a(){", "", "}})"},
	"getter":         {"({get a(){", "", "}})"},
	"class":          {"(class extends ", "A", "{})"},
	"bare class":     {"class extends ", "A", "{}"},
	"class key":      {"(class{[", "1", "](){}})"},
	"field":          {"(class{a=", "1", "})"},
	"static block":   {"(class{static{", "", "}})"},
	"block":          {"{", "", "}"},
	"if":             {"if(1)", ";", ""},
	"if block":       {"if(1){", "", "}"},
	"else":           {"if(1);else ", ";", ""},
	"while":          {"while(1)", ";", ""},
	"do":             {"do ", ";", "while(1)"},
	"for":            {"for(;;)", ";", ""},
	"for in":         {"for(a in b)", ";", ""},
	"for of":         {"for(a of b)", ";", ""},
	"label":          {"", ";", ""}, // see source
	"switch":         {"switch(1){case 1:", "", "}"},
	"try":            {"try{", "", "}finally{}"},
	"catch":          {"try{}catch(a){", "", "}"},
	"with":           {"with(a)", ";", ""},
	"let array":      {"let [a=", "1", "]=1"},
	"array pattern":  {"[", "a", "]"},
	"object pattern": {"{a:", "b", "}"},
}

func source(name string, levels int) string {
	shape, known := nested[name]
	if !known {
		panic(name)
	}
	text := strings.Repeat(shape[0], levels) + shape[1] + strings.Repeat(shape[2], levels)
	switch name {
	case "label":
		var labels strings.Builder
		for level := range levels {
			labels.WriteString("l" + strings.Repeat("a", level%50) + string(rune('a'+level/50%26)) + string(rune('a'+level/1300)) + ":")
		}
		return labels.String() + ";"
	case "increment", "let array", "bare class":
		// Not valid, but what comes first is read all the same.
		return "(" + text + ")"
	case "await":
		return "async function f() { " + text + " }"
	case "yield":
		return "function* f() { " + text + " }"
	case "array pattern", "object pattern":
		return "let " + text + " = 1"
	}
	return text
}

func TestNestingHasAnEnd(t *testing.T) {
	for name := range nested {
		if name == "arrow default" || name == "async default" {
			continue // see TestArrowFunctionsInParameters
		}
		_, err := ParseFile(nil, "", source(name, 20*maxDepth), 0)
		list, ok := err.(ErrorList)
		if !ok {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if name != "increment" && name != "let array" && list[0].Message != TooDeep {
			t.Errorf("%s: %v", name, list[0])
		}
		if len(list) == 0 || list[len(list)-1].Message != TooDeep {
			t.Errorf("%s went on after it was too deep: %d errors", name, len(list))
		}
		if name == "increment" || name == "let array" || name == "with" {
			continue
		}
		if _, err := ParseFile(nil, "", source(name, 300), 0); err != nil {
			t.Errorf("300 levels of %s: %v", name, err)
		}
	}
}

// Each of them is read twice as often as the one around it.
func TestArrowFunctionsInParameters(t *testing.T) {
	for _, name := range []string{"arrow default", "async default"} {
		if _, err := ParseFile(nil, "", source(name, 12), 0); err != nil {
			t.Errorf("12 of %s: %v", name, err)
		}
		began := time.Now()
		for _, levels := range []int{40, 400} {
			_, err := ParseFile(nil, "", source(name, levels), 0)
			if list, ok := err.(ErrorList); !ok || list[0].Message != TooOften {
				t.Errorf("%d of %s: %v", levels, name, err)
			}
		}
		if took := time.Since(began); took > 20*time.Second {
			t.Errorf("%s took %s", name, took)
		}
	}
}

// What is wrong before it gets too deep is still what the error says first.
func TestTheFirstErrorStays(t *testing.T) {
	_, err := ParseFile(nil, "", "a b;\n"+source("parentheses", 20*maxDepth), 0)
	if list, ok := err.(ErrorList); !ok || len(list) < 2 || list[0].Message == TooDeep || list[0].Position.Line != 1 {
		t.Errorf("%v", err)
	}
}

// Each thing the parser reads next to each other is a level of its own only while it is
// read.
func TestWhatStandsSideBySideIsNoNesting(t *testing.T) {
	for _, text := range []string{
		strings.Repeat("(1);", 10*maxDepth),
		"[" + strings.Repeat("[!a, new A, class {}],", 2*maxDepth) + "]",
		"a" + strings.Repeat("+(1)", 10*maxDepth),
		strings.Repeat("(a)=>1;", 2*maxDepth), // read twice, see mark and restore
	} {
		if _, err := ParseFile(nil, "", text, 0); err != nil {
			t.Errorf("%.20s: %v", text, err)
		}
	}
}

// Without the functions that count a level, none of the parser's can reach itself.
func TestEveryRecursionIsCounted(t *testing.T) {
	files := token.NewFileSet()
	calls := map[string][]string{}
	counted := map[string]bool{}
	for _, name := range []string{"parser.go", "expression.go", "statement.go", "lexer.go", "scope.go", "error.go"} {
		file, err := goparser.ParseFile(files, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Recv == nil || function.Body == nil {
				continue
			}
			from := function.Name.Name
			ast.Inspect(function.Body, func(node ast.Node) bool {
				if selected, ok := node.(*ast.SelectorExpr); ok {
					if self, ok := selected.X.(*ast.Ident); ok && self.Name == "self" {
						calls[from] = append(calls[from], selected.Sel.Name)
						counted[from] = counted[from] || selected.Sel.Name == "deeper"
					}
				}
				return true
			})
		}
	}
	if len(counted) == 0 || len(calls) < 80 {
		t.Fatalf("%d functions", len(calls))
	}
	var walk func(name string, path []string)
	done := map[string]bool{}
	walk = func(name string, path []string) {
		if at := slices.Index(path, name); at >= 0 {
			t.Errorf("goes in circles without counting: %s", strings.Join(append(path[at:], name), " > "))
			return
		}
		// These go down a tree that was read before, and is no deeper.
		if done[name] || counted[name] || strings.HasPrefix(name, "reinterpret") {
			return
		}
		for _, next := range calls[name] {
			walk(next, append(path[:len(path):len(path)], name))
		}
		done[name] = true
	}
	for name := range calls {
		walk(name, nil)
	}
}

func TestTheLastCodePointInText(t *testing.T) {
	for source, want := range map[string]int{"'\\u{10FFFF}'": 2, "`\\u{10ffff}a`": 3, "'\\u{0010FFFF}\\u{61}'": 3} {
		program, err := ParseFile(nil, "", source, 0)
		if err != nil {
			t.Errorf("%s: %v", source, err)
			continue
		}
		var text unistring.String
		switch literal := program.Body[0].(*jsast.ExpressionStatement).Expression.(type) {
		case *jsast.StringLiteral:
			text = literal.Value
		case *jsast.TemplateLiteral:
			text = literal.Elements[0].Parsed
		}
		if units := text.AsUtf16(); len(units) != want+1 || units[1] != 0xDBFF || units[2] != 0xDFFF {
			t.Errorf("%s: %x", source, units)
		}
	}
	if _, err := ParseFile(nil, "", "'\\u{110000}'", 0); err == nil {
		t.Error("there is no code point after it")
	}
}
