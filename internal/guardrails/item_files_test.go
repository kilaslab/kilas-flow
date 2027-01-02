package guardrails_test

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Items share the map of their files: the rows of one spreadsheet, and every copy the
// runner hands to a step. A step that wrote into it would give its file to all of them,
// so a file is added with workflow.WithFile, or to a map made in the same function,
// which no item has yet.
//
// What is written into is told by its type, so that a variable or a helper that has an
// item's map hides nothing. These maps are no item's that has more than one:
//   - the files that a Code step's job knows, by their ID
//   - the map that a Code step's result was just given, for a file that is stored later
//   - the files of a request that is being built
var mapsOfNoItem = []string{"job.Files", "l.files", "waiting.refs", "built.files"}

const workflowPackage = "github.com/kilaslab/kilas-flow/internal/workflow"

// writesIntoFiles are the places that write into a map of files which the function did
// not make.
func writesIntoFiles(set *token.FileSet, files []*ast.File, info *types.Info) []string {
	var found []string
	isFiles := func(expression ast.Expr) bool {
		if info.TypeOf(expression) == nil {
			return false
		}
		held, is := info.TypeOf(expression).Underlying().(*types.Map)
		if !is {
			return false
		}
		named, is := types.Unalias(held.Elem()).(*types.Named)
		return is && named.Obj().Name() == "BinaryRef" && named.Obj().Pkg().Path() == workflowPackage
	}
	// isMade reports whether the value is a map of its own.
	isMade := func(value ast.Expr) bool {
		switch value := ast.Unparen(value).(type) {
		case *ast.CompositeLit:
			return true
		case *ast.Ident:
			return value.Name == "nil"
		case *ast.CallExpr:
			switch types.ExprString(value.Fun) {
			case "make", "maps.Clone", "workflow.WithFile", "WithFile":
				return true
			}
		}
		return false
	}
	for _, file := range files {
		for _, declared := range file.Decls {
			function, is := declared.(*ast.FuncDecl)
			if !is || function.Body == nil {
				continue
			}
			// made are the function's variables of this type: whether they only ever hold
			// maps of their own.
			made := map[types.Object]bool{}
			assign := func(target ast.Expr, value ast.Expr) {
				name, is := ast.Unparen(target).(*ast.Ident)
				if !is || !isFiles(name) {
					return
				}
				object := info.ObjectOf(name)
				before, known := made[object]
				made[object] = (before || !known) && value != nil && isMade(value)
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				switch typed := node.(type) {
				case *ast.AssignStmt:
					for index, target := range typed.Lhs {
						var value ast.Expr
						if len(typed.Lhs) == len(typed.Rhs) {
							value = typed.Rhs[index]
						}
						assign(target, value)
					}
				case *ast.ValueSpec:
					for index, name := range typed.Names {
						if len(typed.Values) == 0 {
							assign(name, ast.NewIdent("nil"))
						} else if len(typed.Values) == len(typed.Names) {
							assign(name, typed.Values[index])
						} else {
							assign(name, nil)
						}
					}
				case *ast.RangeStmt:
					if typed.Value != nil {
						assign(typed.Value, nil)
					}
				}
				return true
			})
			check := func(node ast.Node, target ast.Expr) {
				if !isFiles(target) || slices.Contains(mapsOfNoItem, types.ExprString(target)) {
					return
				}
				name, is := ast.Unparen(target).(*ast.Ident)
				if !is || !made[info.ObjectOf(name)] {
					found = append(found, set.Position(node.Pos()).String())
				}
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				switch typed := node.(type) {
				case *ast.AssignStmt:
					for _, target := range typed.Lhs {
						if entry, is := ast.Unparen(target).(*ast.IndexExpr); is {
							check(entry, entry.X)
						}
					}
				case *ast.CallExpr:
					switch types.ExprString(typed.Fun) {
					case "delete", "clear", "maps.Copy", "maps.Insert", "maps.DeleteFunc":
						check(typed, typed.Args[0])
					}
				}
				return true
			})
		}
	}
	return found
}

func TestNobodyWritesIntoTheFilesOfAnItem(t *testing.T) {
	list := exec.Command("go", "list", "-deps", "-export", "-json=ImportPath,Dir,Export,GoFiles,Imports", "./...")
	list.Dir = filepath.Join("..", "..")
	list.Stderr = os.Stderr
	output, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	type listed struct {
		ImportPath, Dir, Export string
		GoFiles, Imports        []string
	}
	exports := map[string]string{}
	var ours []listed
	for decoder := json.NewDecoder(strings.NewReader(string(output))); ; {
		var one listed
		if err := decoder.Decode(&one); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		exports[one.ImportPath] = one.Export
		if one.ImportPath == workflowPackage || slices.Contains(one.Imports, workflowPackage) {
			ours = append(ours, one)
		}
	}
	if len(ours) < 30 {
		t.Errorf("read %d packages, want all that handle items", len(ours))
	}
	set := token.NewFileSet()
	imports := importer.ForCompiler(set, "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })
	for _, one := range ours {
		var files []*ast.File
		for _, name := range one.GoFiles {
			file, err := parser.ParseFile(set, filepath.Join(one.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, file)
		}
		info := newTypesInfo()
		if _, err := (&types.Config{Importer: imports}).Check(one.ImportPath, set, files, info); err != nil {
			t.Fatal(err)
		}
		for _, place := range writesIntoFiles(set, files, info) {
			t.Errorf("%s writes into the files of an item, which other items share: use workflow.WithFile", place)
		}
	}
}

func newTypesInfo() *types.Info {
	return &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
}

func TestAWriteIntoTheFilesOfAnItemIsFound(t *testing.T) {
	for source, want := range map[string]int{
		`item.Binary["data"] = file`:                                              1,
		`items[0].Binary["data"], err = file, nil`:                                1,
		`delete(item.Binary, "data")`:                                             1,
		`maps.Copy(item.Binary, given)`:                                           1,
		`files := item.Binary; files["data"] = file`:                              1,
		`files := map[string]BinaryRef{}; files = item.Binary; clear(files)`:      1,
		`for _, item := range items { files := item.Binary; clear(files) }`:       1,
		`func() { given["data"] = file }()`:                                       1,
		`for _, files := range all { files["data"] = file }`:                      1,
		`item.Binary = WithFile(nil, "a", file)`:                                  0,
		`files := map[string]BinaryRef{}; maps.Copy(files, item.Binary)`:          0,
		`var files map[string]BinaryRef; files = maps.Clone(given); clear(files)`: 0,
		`more := map[string]string{}; more["data"] = item.Binary["data"].ID`:      0,
	} {
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, "fixture.go", `package workflow
import "maps"
type BinaryRef struct{ ID string }
type Item struct{ Binary map[string]BinaryRef }
func WithFile(files map[string]BinaryRef, name string, file BinaryRef) map[string]BinaryRef { return maps.Clone(files) }
func a(item Item, items []Item, given map[string]BinaryRef, all []map[string]BinaryRef, file BinaryRef, err error) {
`+source+"\n}", 0)
		if err != nil {
			t.Fatal(err)
		}
		info, files := newTypesInfo(), []*ast.File{file}
		if _, err := (&types.Config{Importer: importer.ForCompiler(set, "source", nil)}).Check(workflowPackage, set, files, info); err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		if found := writesIntoFiles(set, files, info); len(found) != want {
			t.Errorf("%s: found %v, want %d", source, found, want)
		}
	}
}
