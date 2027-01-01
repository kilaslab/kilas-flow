package templates

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

var verb = regexp.MustCompile(`%[-+# 0]*[0-9.]*(\[\d+\])?[a-zA-Z%]`)

func sentences(t *testing.T, root string) []string {
	files := token.NewFileSet()
	consts := map[string]ast.Expr{}
	var trees []*ast.File
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		tree, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		trees = append(trees, tree)
		for _, decl := range tree.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.CONST {
				for _, spec := range gen.Specs {
					value := spec.(*ast.ValueSpec)
					for i, name := range value.Names {
						if i < len(value.Values) {
							consts[name.Name] = value.Values[i]
						}
					}
				}
			}
		}
		return nil
	})
	var fold func(ast.Expr, int) (string, bool)
	fold = func(expr ast.Expr, depth int) (string, bool) {
		switch e := expr.(type) {
		case *ast.BasicLit:
			if e.Kind == token.STRING {
				s, _ := strconv.Unquote(e.Value)
				return s, true
			}
		case *ast.ParenExpr:
			return fold(e.X, depth)
		case *ast.BinaryExpr:
			if e.Op == token.ADD {
				l, lok := fold(e.X, depth)
				r, rok := fold(e.Y, depth)
				return l + r, lok || rok
			}
		case *ast.Ident:
			if value, ok := consts[e.Name]; ok && depth < 4 {
				return fold(value, depth+1)
			}
		case *ast.CallExpr:
			if sel, ok := e.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Sprintf" || sel.Sel.Name == "Errorf") && len(e.Args) > 0 {
				if format, ok := fold(e.Args[0], depth); ok {
					return verb.ReplaceAllStringFunc(format, func(v string) string {
						switch v[len(v)-1] {
						case '%':
							return "%"
						case 'q':
							return "{q}"
						case 'd':
							return "{n}"
						}
						return "{*}"
					}), true
				}
			}
		}
		return "{*}", false
	}
	found := map[string]bool{}
	for _, tree := range trees {
		ast.Inspect(tree, func(node ast.Node) bool {
			expr, ok := node.(ast.Expr)
			if !ok {
				return true
			}
			switch expr.(type) {
			case *ast.BinaryExpr, *ast.BasicLit, *ast.CallExpr:
			default:
				return true
			}
			s, ok := fold(expr, 0)
			s = strings.ReplaceAll(s, "{*}{*}", "{*}")
			if ok && len(s) > 25 && strings.Contains(s, " ") {
				found[s] = true
				return false
			}
			return true
		})
	}
	var all []string
	for s := range found {
		all = append(all, s)
	}
	letters := func(s string) int { return len(strings.NewReplacer("{*}", "", "{q}", "", "{n}", "").Replace(s)) }
	sort.Slice(all, func(i, j int) bool { return letters(all[i]) > letters(all[j]) })
	return all
}

func TestLabReasons(t *testing.T) {
	all := sentences(t, "../..")
	type form struct {
		text string
		re   *regexp.Regexp
	}
	var forms []form
	for _, s := range all {
		p := regexp.QuoteMeta(s)
		p = strings.ReplaceAll(p, `\{\*\}`, `(?s:.*)`)
		p = strings.ReplaceAll(p, `\{q\}`, `"(?s:.*)"`)
		p = strings.ReplaceAll(p, `\{n\}`, `-?\d+`)
		forms = append(forms, form{s, regexp.MustCompile("^" + p + "$")})
	}
	counts, templates := map[string]int{}, map[string]map[int]bool{}
	unmatched, total := 0, 0
	fixtures := loadFixtures(t)
	catalog := shippedCatalog(t)
	for _, current := range fixtures {
		imported, err := n8n.Import(current.payload, catalog)
		if err != nil {
			continue
		}
		for _, issue := range imported.Unsupported {
			total++
			key := ""
			for _, f := range forms {
				if f.re.MatchString(issue.Reason) {
					key = f.text
					break
				}
			}
			if key == "" {
				unmatched++
				words := strings.Fields(issue.Reason)
				key = "?? " + issue.Type + "/" + issue.Field + " " + strings.Join(words[:min(4, len(words))], " ")
			}
			counts[key]++
			if templates[key] == nil {
				templates[key] = map[int]bool{}
			}
			templates[key][current.Template] = true
		}
	}
	type row struct {
		Text      string
		Count     int
		Templates int
	}
	rows := []row{}
	for key, count := range counts {
		rows = append(rows, row{key, count, len(templates[key])})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Templates > rows[j].Templates })
	out, _ := json.MarshalIndent(map[string]any{"total": total, "unmatched": unmatched, "templates": len(fixtures), "sentences": len(all), "rows": rows}, "", " ")
	if err := os.WriteFile("/tmp/reasons.json", out, 0o644); err != nil {
		t.Fatal(err)
	}
}
