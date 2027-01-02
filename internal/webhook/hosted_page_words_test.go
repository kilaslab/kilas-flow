package webhook

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

// Every word a hosted page adds has its Indonesian. The words are the literal
// texts the page functions are called with, so a new one without a
// translation fails here rather than showing up in the middle of an
// Indonesian page.
func TestEveryHostedPageWordIsTranslated(t *testing.T) {
	files := token.NewFileSet()
	seen := 0
	for _, name := range []string{"chat.go", "form.go", "form_waiting.go", "hosted_page.go", "send_and_wait.go", "webhook.go"} {
		file, err := parser.ParseFile(files, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			function, ok := call.Fun.(*ast.Ident)
			if !ok || (function.Name != "writeMessage" && function.Name != "writeAnswer" && function.Name != "pageWord" && function.Name != "word") {
				return true
			}
			for _, argument := range call.Args {
				literal, ok := argument.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					continue
				}
				text, _ := strconv.Unquote(literal.Value)
				seen++
				if indonesianPageWords[text] == "" {
					t.Errorf("%s: %q has no Indonesian", files.Position(literal.Pos()), text)
				}
			}
			return true
		})
	}
	for _, notice := range []PageNotice{NoticeReceived, NoticeLinkUsed, NoticeLinkOver, NoticeLinkUnknown, NoticeLinkForPrograms, NoticeTryAgain} {
		if indonesianPageWords[notice.title] == "" || indonesianPageWords[notice.message] == "" {
			t.Errorf("%q has no Indonesian", notice)
		}
	}
	if seen < 40 {
		t.Errorf("found %d words, want the pages' texts: did a function change its name?", seen)
	}
	for _, field := range []FormField{{Kind: "text"}, {Kind: "file"}, {Kind: "dropdown"}, {Kind: "dropdown", Multiple: true}, {Kind: "radio"}, {Kind: "checkbox"}} {
		if problem := missingFieldProblem(field); indonesianPageWords[problem] == "" {
			t.Errorf("%q has no Indonesian", problem)
		}
	}
}
