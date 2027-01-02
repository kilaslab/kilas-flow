//go:build linux && !race && (arm64 || (amd64 && !amd64.v2))

package pyrun

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"

	python "github.com/goccy/go-python"
	pyfs "github.com/goccy/go-python/fs"

	"github.com/kilaslab/kilas-flow/internal/pysource"
)

// The build CPython was configured with, which WebAssembly has none of and zoneinfo asks for.
const buildConfiguration = "build_time_vars = {}\n"

// TestWriteLibrary writes library.zip and internal/pysource/modules.txt when
// KILASFLOW_WRITE_PYTHON_LIBRARY=1: go-python's own library, compiled by go-python, with
// Go's copy of the time zone database; and the names of the modules there are. Run it
// twice after an update of third_party/go-python: the second time the names are read
// from the library that the first wrote.
func TestWriteLibrary(t *testing.T) {
	if os.Getenv("KILASFLOW_WRITE_PYTHON_LIBRARY") == "" {
		t.Skip("writes the library only when asked")
	}
	tree, err := pyfs.NewStdlibMemFS()
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.WriteFile("_sysconfigdata__wasi_wasm32-wasi.py", []byte(buildConfiguration), 0o644); err != nil {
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
    for name in sorted(files):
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
'\n'.join(sorted(names))`)
	if err != nil || result.Error != nil {
		t.Fatal(err, result.Error)
	}
	t.Log(result.Stdout)
	var written bytes.Buffer
	writer := zip.NewWriter(&written)
	total := 0
	add := func(name string, data []byte) {
		total += len(data)
		entry, err := writer.Create(name)
		if err == nil {
			_, err = entry.Write(data)
		}
		if err != nil {
			t.Fatal(name, err)
		}
	}
	names := strings.Split(result.Value.(python.StrValue).String(), "\n")
	for _, name := range names {
		name = strings.TrimPrefix(path.Clean(name), "/")
		data, err := read(tree, name)
		if err != nil {
			t.Fatal(name, err)
		}
		add(name, data)
	}
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	zones, err := zip.OpenReader(filepath.Join(strings.TrimSpace(string(root)), "lib/time/zoneinfo.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer zones.Close()
	for _, file := range zones.File {
		if strings.HasSuffix(file.Name, "/") {
			continue
		}
		source, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		var data bytes.Buffer
		_, err = data.ReadFrom(source)
		source.Close()
		if err != nil {
			t.Fatal(err)
		}
		add("tz/"+file.Name, data.Bytes())
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	t.Log(len(names), "modules and files,", total, "bytes,", written.Len(), "packed")
	if err := os.WriteFile("library.zip", written.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(written.Bytes(), packed) {
		t.Log("library.zip has changed: run this once more for the names of the modules")
		return
	}
	if err := os.WriteFile("../pysource/modules.txt", []byte(modules(t)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(tree *pyfs.MemFS, name string) ([]byte, error) {
	file, err := tree.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	data := make([]byte, info.Size())
	if len(data) > 0 {
		_, err = file.ReadAt(data, 0)
	}
	return data, err
}

// modules asks the interpreter which modules of the standard library it can import.
func modules(t *testing.T) string {
	t.Helper()
	runner := newRunner(t)
	executed, err := runner.Execute(job(`
import sys
have, lack = [], []
for name in sorted(sys.stdlib_module_names):
    if name in ("antigravity", "this", "idlelib", "turtledemo"):
        continue
    try:
        __import__(name)
        have.append(name)
    except BaseException:
        lack.append(name)
return {"have": "\n".join(have), "lack": "\n".join("-" + name for name in lack)}`, ""))
	if err != nil {
		t.Fatal(err)
	}
	said := returned(t, executed.Outputs)[0]
	return said["have"].(string) + "\n" + said["lack"].(string) + "\n"
}

// TestModules holds the list the server reads code against to what the interpreter has.
func TestModules(t *testing.T) {
	if got, want := modules(t), pysource.Modules(); got != want {
		t.Errorf("internal/pysource/modules.txt is out of date; see TestWriteLibrary. The interpreter has:\n%s", got)
	}
}
