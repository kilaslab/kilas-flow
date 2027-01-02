package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// The Go half, which amd64 runs: the generated code touches memory in one way only,
//
//	*(*T)(unsafe.Add(mBase, offset))
//
// with mBase the memory's start and T a number of at most eight bytes. An offset
// whose type is uint32 stays below 4 GiB whatever the script does, so what is
// checked is that type, and that unsafe is used in no other way.

var widths = map[string]int64{"int8": 1, "uint8": 1, "int16": 2, "uint16": 2, "int32": 4, "uint32": 4, "float32": 4, "int64": 8, "uint64": 8, "float64": 8}

func pure(root string) (furthest int64, problems []string) {
	files, err := filepath.Glob(filepath.Join(root, "p*", "*.go"))
	if err != nil || len(files) == 0 {
		return 0, []string{"no generated code in " + root}
	}
	for _, part := range []string{"*.go", "base/*.go"} {
		more, _ := filepath.Glob(filepath.Join(root, part))
		files = append(files, more...)
	}
	var wait sync.WaitGroup
	var lock sync.Mutex
	accesses := 0
	room := make(chan struct{}, 3)
	for _, file := range files {
		if strings.HasPrefix(filepath.Base(file), "decls_") {
			continue // The declarations of the assembly, which asm.go reads.
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			room <- struct{}{}
			defer func() { <-room }()
			far, count, found := pureFile(file)
			lock.Lock()
			defer lock.Unlock()
			furthest, accesses, problems = max(furthest, far), accesses+count, append(problems, found...)
		}()
	}
	wait.Wait()
	fmt.Println("Go: memory accesses", accesses)
	return furthest, problems
}

func pureFile(name string) (furthest int64, accesses int, problems []string) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, name, nil, parser.SkipObjectResolution)
	if err != nil {
		return 0, 0, []string{err.Error()}
	}
	text := func(n ast.Node) string {
		var s strings.Builder
		_ = printer.Fprint(&s, files, n)
		return s.String()
	}
	fail := func(n ast.Node, why string) {
		problems = append(problems, fmt.Sprintf("%s: %s: %s", files.Position(n.Pos()), why, text(n)))
	}
	// Constant offsets are kept in an array, _consts.
	var largest int64
	for _, d := range file.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, s := range g.Specs {
			v, ok := s.(*ast.ValueSpec)
			if !ok || len(v.Names) != 1 || v.Names[0].Name != "_consts" {
				continue
			}
			for _, e := range v.Values[0].(*ast.CompositeLit).Elts {
				n, err := strconv.ParseInt(text(e), 0, 64)
				if err != nil || n < 0 || n >= 1<<32 {
					fail(e, "a constant offset past 4 GiB")
				}
				largest = max(largest, n)
			}
		}
	}
	// known are the uses of unsafe that were read as part of an access.
	known := map[*ast.SelectorExpr]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.StarExpr:
			cast, ok := n.X.(*ast.CallExpr)
			if !ok || len(cast.Args) != 1 {
				return true
			}
			to, ok := cast.Fun.(*ast.ParenExpr)
			if !ok {
				return true
			}
			pointer, ok := to.X.(*ast.StarExpr)
			if !ok {
				return true
			}
			width := widths[text(pointer.X)]
			add, ok := cast.Args[0].(*ast.CallExpr)
			if !ok || width == 0 || len(add.Args) != 2 {
				return true
			}
			call, ok := add.Fun.(*ast.SelectorExpr)
			if !ok || text(call) != "unsafe.Add" {
				return true
			}
			if text(add.Args[0]) != "mBase" {
				fail(n, "an access from another base")
				return true
			}
			offset := add.Args[1]
			literal, isLiteral := offset.(*ast.BasicLit)
			switch {
			case isLiteral:
				if v, err := strconv.ParseInt(literal.Value, 0, 64); err != nil || v < 0 || v >= 1<<32 {
					fail(n, "a literal offset past 4 GiB")
				}
			case isUint32(offset):
				furthest = max(furthest, 1<<32-1+width)
			case strings.HasPrefix(text(offset), "_consts["):
			default:
				fail(n, "an offset that is not a uint32")
				return true
			}
			known[call] = true
			accesses++
		case *ast.AssignStmt:
			for i, left := range n.Lhs {
				if id, ok := left.(*ast.Ident); ok && id.Name == "mBase" && (len(n.Rhs) != len(n.Lhs) || text(n.Rhs[i]) != "m.M") {
					fail(n, "the base is set to something else")
				}
				if text(left) != "m.M" {
					continue
				}
				if text(n.Rhs[i]) != "unsafe.Pointer(unsafe.SliceData(m.Memory))" {
					fail(n, "the memory's start is set to something else")
				}
				ast.Inspect(n.Rhs[i], func(n ast.Node) bool {
					if s, ok := n.(*ast.SelectorExpr); ok {
						known[s] = true
					}
					return true
				})
			}
		}
		return true
	})
	ast.Inspect(file, func(n ast.Node) bool {
		s, ok := n.(*ast.SelectorExpr)
		if !ok || known[s] {
			return true
		}
		if x, ok := s.X.(*ast.Ident); !ok || x.Name != "unsafe" {
			return true
		}
		// The type of the module's field M.
		if strings.HasSuffix(name, "base/base.go") && s.Sel.Name == "Pointer" {
			return true
		}
		fail(s, "unsafe used in another way")
		return true
	})
	return max(furthest, largest+8), accesses, problems
}

// isUint32 reports an expression whose type can only be uint32: a conversion to it,
// or a sum with one, since Go adds no two types.
func isUint32(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.CallExpr:
		id, ok := e.Fun.(*ast.Ident)
		return ok && id.Name == "uint32"
	case *ast.BinaryExpr:
		return e.Op != token.SHL && e.Op != token.SHR && (isUint32(e.X) || isUint32(e.Y))
	case *ast.ParenExpr:
		return isUint32(e.X)
	}
	return false
}
