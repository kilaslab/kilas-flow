package chatfiles_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
)

// Strip takes the contents out of an old input and touches nothing else, and
// leaves every input that holds none exactly as it was written.
func TestStripServesAnOldInputWithoutItsFiles(t *testing.T) {
	t.Parallel()
	old := `{"chatInput":"hi","n":12345678901234567890,"$chatFiles":[{"fileName":"a.txt","mimeType":"text/plain","data":"c2VjcmV0"}]}`
	served := string(chatfiles.Strip(json.RawMessage(old)))
	if strings.Contains(served, "c2VjcmV0") || !strings.Contains(served, `"a.txt"`) || !strings.Contains(served, "12345678901234567890") {
		t.Errorf("Strip() = %s, want the file named, its contents gone and the number as written", served)
	}
	for _, input := range []string{
		``, `null`, `not json`, `[1]`, `{"data":"kept"}`,
		`{ "$chatFiles": [{"fileName":"a.txt","id":"bin_1"}] }`,
		`{"$chatFiles":"text"}`, `{"note":"$chatFiles","data":"kept"}`,
	} {
		if served := string(chatfiles.Strip(json.RawMessage(input))); served != input {
			t.Errorf("Strip(%s) = %s, want it unchanged", input, served)
		}
	}
}

// Only a list this package can read is copied for a retry: a workflow whose
// own webhook takes a body with this key is retried as it always was.
func TestCarriedTakesOnlyALikelyFileList(t *testing.T) {
	t.Parallel()
	for input, want := range map[string]bool{
		`{"$chatFiles":[{"fileName":"a","id":"bin_1"}]}`:     true,
		`{"$chatFiles":[{"fileName":"a","data":""}]}`:        true,
		`{"$chatFiles":[{"fileName":"a","id":"bin_1"},"b"]}`: false,
		`{"$chatFiles":[{"fileName":"a","data":"%%%"}]}`:     false,
		`{"$chatFiles":[]}`:                                            false,
		`{"$chatFiles":{"id":"bin_1"}}`:                                false,
		`{"body":{"$chatFiles":[{"fileName":"nested","id":"bin_1"}]}}`: false,
	} {
		if got := chatfiles.Carried(json.RawMessage(input), chatfiles.Key); got != want {
			t.Errorf("Carried(%s) = %v, want %v", input, got, want)
		}
	}
}

func heldStore(t *testing.T) *binary.FileStore {
	t.Helper()
	store, err := binary.NewFileStore(t.TempDir(), 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// Storage that uses up the accept time leaves nothing to queue with. The run
// certainly does not exist, so its files must not wait an hour for the sweep.
func TestFilesWrittenPastTheDeadlineAreDeletedAtOnce(t *testing.T) {
	t.Parallel()
	store := heldStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	var scope binary.Scope
	var id string
	err := chatfiles.Queue(ctx, store, "tenant-a",
		func(minted binary.Scope) (json.RawMessage, error) {
			scope = minted
			stored, err := store.Put(scope, "a.txt", "text/plain", strings.NewReader("contents"))
			id = stored.ID
			cancel()
			return json.RawMessage(`{}`), err
		},
		func(string, json.RawMessage) error { return ctx.Err() })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Queue() = %v, want the context's error", err)
	}
	if _, _, err := store.Get(scope, id); !errors.Is(err, binary.ErrNotFound) {
		t.Errorf("the file is still stored: Get() error = %v", err)
	}
	if held, err := store.Held(time.Now().Add(time.Minute)); err != nil || len(held) != 0 {
		t.Errorf("Held() = %v, %v, want no mark", held, err)
	}
}

// stuckStore cannot delete one execution's files.
type stuckStore struct {
	*binary.FileStore
	stuck string
}

func (store stuckStore) DeleteExecution(scope binary.Scope) error {
	if scope.ExecutionID == store.stuck {
		return errors.New("permission denied")
	}
	return store.FileStore.DeleteExecution(scope)
}

func TestSweepPassesOverFilesItCannotDelete(t *testing.T) {
	t.Parallel()
	files := heldStore(t)
	for _, id := range []string{"exec-1", "exec-2"} {
		if err := files.Hold(binary.Scope{TenantID: "tenant-a", ExecutionID: id}); err != nil {
			t.Fatal(err)
		}
	}
	missing := func(context.Context, string, string) (bool, error) { return false, nil }
	soon := time.Now().Add(time.Minute)
	deleted, err := chatfiles.Sweep(context.Background(), stuckStore{files, "exec-1"}, missing, soon)
	if deleted != 1 || err == nil || !strings.Contains(err.Error(), "exec-1") {
		t.Errorf("Sweep() = %d, %v, want the other execution settled and exec-1 named", deleted, err)
	}
	if held, _ := files.Held(soon); len(held) != 1 || held[0].ExecutionID != "exec-1" {
		t.Errorf("Held() = %v, want exec-1 alone, for the next sweep", held)
	}
}
