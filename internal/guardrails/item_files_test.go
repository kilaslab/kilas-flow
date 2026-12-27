package guardrails_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Items share the map of their files: the rows of one spreadsheet, and every copy the
// runner hands to a step. A step that wrote into it would give its file to all of them,
// so a file is added with workflow.WithFile, or to a map that no item has yet.
//
// Two files have a field of the same name on a type of their own.
var ownFileMaps = map[string]string{
	"internal/jsrun/items.go":       "wire",
	"internal/wasmpack/executor.go": "converted",
}

// writesIntoFiles are the places in a file that write into the map of an item's files.
func writesIntoFiles(set *token.FileSet, file *ast.File, own string) []string {
	var found []string
	isFiles := func(expression ast.Expr) bool {
		selector, is := ast.Unparen(expression).(*ast.SelectorExpr)
		if !is || selector.Sel.Name != "Binary" {
			return false
		}
		holder, named := selector.X.(*ast.Ident)
		return own == "" || !named || holder.Name != own
	}
	note := func(node ast.Node) { found = append(found, set.Position(node.Pos()).String()) }
	ast.Inspect(file, func(node ast.Node) bool {
		switch typed := node.(type) {
		case *ast.AssignStmt:
			for _, target := range typed.Lhs {
				if entry, is := target.(*ast.IndexExpr); is && isFiles(entry.X) {
					note(entry)
				}
			}
		case *ast.CallExpr:
			name := ""
			switch called := typed.Fun.(type) {
			case *ast.Ident:
				name = called.Name
			case *ast.SelectorExpr:
				name = called.Sel.Name
			}
			switch name {
			case "delete", "clear", "Copy", "Insert", "DeleteFunc":
				if len(typed.Args) > 0 && isFiles(typed.Args[0]) {
					note(typed)
				}
			}
		}
		return true
	})
	return found
}

func TestNobodyWritesIntoTheFilesOfAnItem(t *testing.T) {
	root := filepath.Join("..", "..")
	read := 0
	for _, directory := range []string{"cmd", "internal", "nodes", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, directory), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			read++
			relative, _ := filepath.Rel(root, path)
			for _, place := range writesIntoFiles(set, file, ownFileMaps[filepath.ToSlash(relative)]) {
				t.Errorf("%s writes into the files of an item, which other items share: use workflow.WithFile", place)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if read < 500 {
		t.Errorf("read %d files, want the whole server's", read)
	}
}

func TestAWriteIntoTheFilesOfAnItemIsFound(t *testing.T) {
	for source, want := range map[string]int{
		`item.Binary["data"] = file`:                       1,
		`items[0].Binary["data"], err = file, nil`:         1,
		`delete(item.Binary, "data")`:                      1,
		`maps.Copy(item.Binary, files)`:                    1,
		`wire.Binary["data"] = file`:                       0,
		`item.Binary = workflow.WithFile(nil, "a", file)`:  0,
		`maps.Copy(files, item.Binary)`:                    0,
		`files["data"] = item.Binary["data"]; clear(more)`: 0,
	} {
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, "fixture.go", "package a\nfunc a() {\n"+source+"\n}", 0)
		if err != nil {
			t.Fatal(err)
		}
		if found := writesIntoFiles(set, file, "wire"); len(found) != want {
			t.Errorf("%s: found %v, want %d", source, found, want)
		}
	}
}
