package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestPythonIsOffUntilSwitchedOn(t *testing.T) {
	code := Default().Code
	if code.PythonEnabled || code.PythonTimeout != 10*time.Second || code.PythonMemoryMB != 0 || code.PythonMaxConcurrent != 0 {
		t.Errorf("defaults = %+v", code)
	}
	t.Setenv("KILASFLOW_CODE_PYTHON_ENABLED", "true")
	t.Setenv("KILASFLOW_CODE_PYTHON_TIMEOUT", "3s")
	t.Setenv("KILASFLOW_CODE_PYTHON_MEMORY_MB", "64")
	t.Setenv("KILASFLOW_CODE_PYTHON_MAX_CONCURRENT", "2")
	loaded, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if code := loaded.Code; !code.PythonEnabled || code.PythonTimeout != 3*time.Second || code.PythonMemoryMB != 64 || code.PythonMaxConcurrent != 2 {
		t.Errorf("loaded = %+v", code)
	}
}
