package engine

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A stored file belongs to one execution, and a call has two. Each gets the files of
// the items it is handed as its own, under the IDs they have, so that deleting one run
// takes nothing from the other.

// callInput is the input of a called workflow: its items, and the files on them. named
// is the same without the files' IDs, which a caller that runs again gives anew.
func callInput(items []workflow.Item) (input, named []byte, err error) {
	fields := map[string]any{"items": itemsJSON(items)}
	files := chatfiles.OfItems(items)
	if len(files) > 0 {
		fields[chatfiles.RequestKey] = files
	}
	if input, err = json.Marshal(fields); err != nil || len(files) == 0 {
		return input, input, err
	}
	for _, file := range files {
		delete(file.(map[string]any), "id")
	}
	named, err = json.Marshal(fields)
	return input, named, err
}

// shareFiles gives an execution the files on items of another one. A file that is
// gone is left to the step that reads it, as in the execution it is from.
func (service *Service) shareFiles(tenantID, from, to string, items []workflow.Item) error {
	if service.binaries == nil || from == "" {
		return nil
	}
	for _, item := range items {
		for property, file := range item.Binary {
			err := service.binaries.Share(binary.Scope{TenantID: tenantID, ExecutionID: from}, file.ID, binary.Scope{TenantID: tenantID, ExecutionID: to})
			if err != nil && !errors.Is(err, binary.ErrNotFound) {
				return fmt.Errorf("hand over the file %q: %w", property, err)
			}
		}
	}
	return nil
}

// startWithFiles gives an execution the files on items before start stores it, since a
// worker may take it at once. What a failed start leaves behind is swept later (see
// package chatfiles): the failure may be one after the execution was stored. Files that
// could not all be handed over go at once, unless to may be an execution from before.
func (service *Service) startWithFiles(tenantID, from, to string, mayExist bool, items []workflow.Item, start func() error) error {
	has := false
	for _, item := range items {
		has = has || len(item.Binary) > 0
	}
	if !has || service.binaries == nil || from == "" {
		return start()
	}
	scope := binary.Scope{TenantID: tenantID, ExecutionID: to}
	if err := service.binaries.Hold(scope); err != nil {
		return fmt.Errorf("hand over the files: %w", err)
	}
	if err := service.shareFiles(tenantID, from, to, items); err != nil {
		if !mayExist && service.binaries.DeleteExecution(scope) == nil {
			_ = service.binaries.Release(scope)
		}
		return err
	}
	if err := start(); err != nil {
		return err
	}
	if err := service.binaries.Release(scope); err != nil {
		service.log.Warn("the files of a called workflow stay marked until the next sweep", "execution", to, "error", err)
	}
	return nil
}
