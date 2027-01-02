package pyrun

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path"
	"strings"
	"testing"

	python "github.com/goccy/go-python"
	pyfs "github.com/goccy/go-python/fs"
)

// TestCompileLibrary writes stdlib-pyc.zip when KILASFLOW_COMPILE_STDLIB=1:
// go-python's own library, compiled by go-python.
func TestCompileLibrary(t *testing.T) {
	if os.Getenv("KILASFLOW_COMPILE_STDLIB") == "" {
		t.Skip("writes stdlib-pyc.zip only when asked")
	}
	tree, err := pyfs.NewStdlibMemFS()
	if err != nil {
		t.Fatal(err)
	}
	p, err := python.New(python.Config{FS: tree})
	if err != nil {
		t.Fatal(err)
	}
	result, err := p.Eval(context.Background(), `
import os, importlib._bootstrap_external as external, _imp
names = []
for base, folders, files in os.walk('/'):
    for name in files:
        full = os.path.join(base, name)
        if name.endswith('.py'):
            source = open(full, 'rb').read()
            try:
                code = compile(source, full, 'exec', dont_inherit=True)
            except SyntaxError as error:
                print(full, error)
                continue
            with open(full + 'c', 'wb') as out:
                out.write(external._code_to_hash_pyc(code, _imp.source_hash(_imp.pyc_magic_number_token, source), False))
            names.append(full + 'c')
        elif not name.endswith('.pyc'):
            names.append(full)
'\n'.join(names)`)
	if err != nil || result.Error != nil {
		t.Fatal(err, result.Error)
	}
	t.Log(result.Stdout)
	var packed bytes.Buffer
	writer := zip.NewWriter(&packed)
	names := strings.Split(result.Value.(python.StrValue).String(), "\n")
	total := 0
	for _, name := range names {
		name = strings.TrimPrefix(path.Clean(name), "/")
		file, err := tree.OpenFile(name, os.O_RDONLY, 0)
		if err != nil {
			t.Fatal(name, err)
		}
		info, _ := file.Stat()
		data := make([]byte, info.Size())
		if _, err := file.ReadAt(data, 0); err != nil && len(data) > 0 {
			t.Log(name, err)
		}
		total += len(data)
		entry, _ := writer.Create(name)
		_, _ = entry.Write(data)
	}
	_ = writer.Close()
	t.Log(len(names), "files,", total, "bytes,", packed.Len(), "packed")
	if err := os.WriteFile("stdlib-pyc.zip", packed.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
