package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// filesystemCalls are the functions that open, list, stat, write or resolve a
// path on this machine, by import path. A verb that reached one of them with a
// caller-named path would bypass localFiles — and with it the refusal and the
// os.Root confinement of `mcp serve --http`. io/fs functions are absent on
// purpose: they take an fs.FS, which here is the bundle embedded in the binary.
var filesystemCalls = map[string]map[string]bool{
	"os": set("ReadFile", "WriteFile", "Open", "OpenFile", "Create", "CreateTemp", "Mkdir", "MkdirAll",
		"MkdirTemp", "ReadDir", "Stat", "Lstat", "Remove", "RemoveAll", "Rename", "Chmod", "Chown", "Lchown",
		"Chtimes", "Truncate", "Symlink", "Link", "Readlink", "DirFS", "OpenRoot", "OpenInRoot", "Getwd", "Chdir",
		"CopyFS"),
	"path/filepath": set("Abs", "EvalSymlinks", "Walk", "WalkDir", "Glob"),
	"io/ioutil":     nil, // every function
	"github.com/kilaslab/kilas-flow/internal/nodepack": set("ValidateFile", "ValidateDir", "LoadDir",
		"WritePackDir", "WriteChecksum"),
	"github.com/kilaslab/kilas-flow/internal/skills":      set("LoadDir"),
	"github.com/kilaslab/kilas-flow/internal/packinstall": set("Install", "Uninstall", "List"),
	"github.com/kilaslab/kilas-flow/internal/config":      set("Load", "LoadExplicit"),
}

// filesystemAllowed are the places that may call them: the localFiles layer
// itself, and the operator's own files, named on the command line that started
// the process and never by a tool call (files.go explains why).
var filesystemAllowed = map[string]bool{
	"files.go":                   true,
	"config.go readConfigFile":   true,
	"config.go readTokenFile":    true,
	"config.go saveConfig":       true,
	"mcp_http.go mcpBearerToken": true,
	// The pack verbs that change or read the server's packs directory. No tool
	// call reaches them over HTTP, and install and uninstall over stdio
	// neither; requireOperator refuses one that would
	// (TestPackVerbsAreTheOperatorsOverMCP).
	"verbs_pack_install.go packTarget":       true,
	"verbs_pack_install.go runPackInstall":   true,
	"verbs_pack_install.go runPackUninstall": true,
	"verbs_pack_install.go runPackList":      true,
}

func set(names ...string) map[string]bool {
	held := make(map[string]bool, len(names))
	for _, name := range names {
		held[name] = true
	}

	return held
}

// TestVerbsOpenCallerPathsOnlyThroughLocalFiles is the static half of the
// drift guard. TestMCPHTTPTouchesNoPathWithoutTheOptIn watches localFiles, so
// it cannot see a verb that calls the os package directly; this reads the
// package's source and fails on any filesystem call outside the places allowed
// to make one.
func TestVerbsOpenCallerPathsOnlyThroughLocalFiles(t *testing.T) {
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}

	fset := token.NewFileSet()
	var found []string
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") || filesystemAllowed[source] {
			continue
		}
		file, err := parser.ParseFile(fset, source, nil, 0)
		if err != nil {
			t.Fatal(err)
		}

		guarded := map[string]string{} // local name → import path
		for _, spec := range file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if _, watched := filesystemCalls[path]; !watched {
				continue
			}
			name := filepath.Base(path)
			if spec.Name != nil {
				name = spec.Name.Name
			}
			guarded[name] = path
		}
		if len(guarded) == 0 {
			continue
		}

		for _, decl := range file.Decls {
			function := ""
			if fn, ok := decl.(*ast.FuncDecl); ok {
				function = fn.Name.Name
			}
			if filesystemAllowed[source+" "+function] {
				continue
			}
			ast.Inspect(decl, func(node ast.Node) bool {
				selector, ok := node.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := selector.X.(*ast.Ident)
				if !ok {
					return true
				}
				path, watched := guarded[pkg.Name]
				if !watched || pkg.Obj != nil {
					return true
				}
				if names := filesystemCalls[path]; names == nil || names[selector.Sel.Name] {
					found = append(found, fset.Position(selector.Pos()).String()+": "+pkg.Name+"."+selector.Sel.Name)
				}

				return true
			})
		}
	}

	sort.Strings(found)
	for _, place := range found {
		t.Errorf("%s reaches the filesystem directly: open a caller-named path through ctx.Env.localFS() "+
			"(files.go), or add the function to filesystemAllowed if the path is the operator's own", place)
	}
}
