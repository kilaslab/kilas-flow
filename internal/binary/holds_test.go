package binary_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
)

func TestHeldListsWhatWasMarkedBeforeAndNotReleased(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, err := binary.NewFileStore(root, 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	soon := time.Now().Add(time.Minute)
	if held, err := store.Held(soon); err != nil || len(held) != 0 {
		t.Fatalf("Held() on a store with no mark = %v, %v", held, err)
	}
	kept, settled := binary.Scope{TenantID: "tenant-a", ExecutionID: "exec-1"}, binary.Scope{TenantID: "tenant-b", ExecutionID: "exec-2"}
	for _, scope := range []binary.Scope{kept, settled} {
		if err := store.Hold(scope); err != nil {
			t.Fatalf("Hold() error = %v", err)
		}
	}
	for range 2 { // twice: another process may have released it already
		if err := store.Release(settled); err != nil {
			t.Fatalf("Release() error = %v", err)
		}
	}
	// A mark cut short names no tenant to delete under.
	if err := os.WriteFile(filepath.Join(root, ".held", "exec-3"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if held, err := store.Held(soon); err != nil || !reflect.DeepEqual(held, []binary.Scope{kept}) {
		t.Errorf("Held() = %v, %v, want %v alone", held, err, kept)
	}
	if held, err := store.Held(time.Now().Add(-time.Minute)); err != nil || len(held) != 0 {
		t.Errorf("Held() before the mark was made = %v, %v, want none", held, err)
	}
	for _, scope := range []binary.Scope{{TenantID: "../b", ExecutionID: "exec-1"}, {TenantID: "tenant-a", ExecutionID: "../../x"}, {TenantID: ".held", ExecutionID: "exec-1"}} {
		if store.Hold(scope) == nil || store.Release(scope) == nil {
			t.Errorf("%+v was accepted as a scope", scope)
		}
	}
}
