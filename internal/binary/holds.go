package binary

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// holdsDir keeps one mark per scope whose payloads were written before their
// execution was. No tenant can be named it: safeSegment refuses a leading dot.
const holdsDir = ".held"

// Hold marks a scope as written ahead of its execution.
//
// The execution row is what every deletion path finds payloads through, so
// payloads stored first are invisible to all of them until the row exists, and
// a process that dies in between leaves them on the disk for ever. The mark is
// what a sweep finds instead. It is written before the first payload and holds
// the tenant; its file name is the execution.
func (store *FileStore) Hold(scope Scope) error {
	if err := scope.validate(); err != nil {
		return err
	}
	directory := filepath.Join(store.root, holdsDir)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create the binary holds directory: %w", err)
	}
	if err := os.WriteFile(filepath.Join(directory, scope.ExecutionID), []byte(scope.TenantID), 0o600); err != nil {
		return fmt.Errorf("mark binary payloads as held: %w", err)
	}
	return nil
}

// Release takes a scope's mark off. A scope with none is not an error: two
// sweeps may settle one mark.
func (store *FileStore) Release(scope Scope) error {
	if err := scope.validate(); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(store.root, holdsDir, scope.ExecutionID)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("release held binary payloads: %w", err)
	}
	return nil
}

// Held lists the scopes marked before a moment and not released since.
//
// A mark that names no tenant is one whose writer died while writing it, so
// before any payload: it is dropped rather than reported.
func (store *FileStore) Held(before time.Time) ([]Scope, error) {
	directory := filepath.Join(store.root, holdsDir)
	entries, err := os.ReadDir(directory)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the binary holds directory: %w", err)
	}
	var held []Scope
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().Before(before) {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		tenant, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read a binary hold: %w", err)
		}
		scope := Scope{TenantID: string(tenant), ExecutionID: entry.Name()}
		if scope.validate() != nil {
			_ = os.Remove(path)
			continue
		}
		held = append(held, scope)
	}
	return held, nil
}
