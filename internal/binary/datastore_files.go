package binary

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// DatastoreFilesDir is the directory under a tenant's payload directory that
// holds the files of its data tables' file columns (FEAT-27g2za):
//
//	<root>/<tenant>/.datastore-files/<datastore>/<file>
//
// A file column's files are not an execution's payloads. Execution payloads
// are pruned with their execution through DeleteExecution, which removes
// <root>/<tenant>/<execution>; a file in a data table must outlive every run
// that ever read it and go only with its row, its table or its tenant.
//
// The name is chosen so that it can never be an execution's directory: it
// starts with a dot, which safeSegment refuses, and every Scope is validated
// against safeSegment before a path is composed from it. So no
// DeleteExecution — whatever id a pruner hands it — can reach these files,
// while DeleteTenant, which removes the whole tenant directory, takes them
// with everything else the tenant owns.
const DatastoreFilesDir = ".datastore-files"

// PutDatastoreFile writes one file of a data table, refusing more than limit
// bytes (and never more than the store's own bound). It answers the file's id
// and its size. Like Put, the bound is enforced while reading, and a refused
// or failed write leaves nothing behind.
//
// A body that fails while it is read fails the write with that error wrapped,
// so a caller that bounds the body itself sees its own error through
// errors.Is.
func (store *FileStore) PutDatastoreFile(tenantID, datastoreID string, body io.Reader, limit int64) (string, int64, error) {
	directory, err := store.datastoreDirectory(tenantID, datastoreID)
	if err != nil {
		return "", 0, err
	}
	if limit <= 0 || limit > store.maxBytes {
		limit = store.maxBytes
	}
	id, err := workflow.NewID("file")
	if err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", 0, fmt.Errorf("create data table file directory: %w", err)
	}
	path := filepath.Join(directory, id)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, fmt.Errorf("create data table file: %w", err)
	}
	written, copyErr := store.write(file, io.LimitReader(body, limit+1))
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(path)
		if copyErr != nil {
			return "", 0, fmt.Errorf("write data table file: %w", copyErr)
		}
		return "", 0, fmt.Errorf("write data table file: %w", closeErr)
	}
	if written > limit {
		_ = os.Remove(path)
		return "", 0, fmt.Errorf("%w of %d bytes", ErrTooLarge, limit)
	}
	return id, written, nil
}

// OpenDatastoreFile opens one file of a data table for reading, with its size.
// A file of another tenant or another data table does not resolve, because
// both are part of the path rather than checked afterwards: an id is all a
// row's cell carries, and an id copied into another table's cell — by a host
// writing SQL into its own database, say — still only ever names a file in
// that table's own directory.
func (store *FileStore) OpenDatastoreFile(tenantID, datastoreID, fileID string) (io.ReadCloser, int64, error) {
	directory, err := store.datastoreDirectory(tenantID, datastoreID)
	if err != nil {
		return nil, 0, err
	}
	if !safeSegment.MatchString(fileID) {
		return nil, 0, ErrNotFound
	}
	path := filepath.Join(directory, fileID)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, 0, ErrNotFound
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, ErrNotFound
	}
	return file, info.Size(), nil
}

// DeleteDatastoreFile removes one file of a data table. A file that is not
// there is not an error, so a retried cleanup converges.
func (store *FileStore) DeleteDatastoreFile(tenantID, datastoreID, fileID string) error {
	directory, err := store.datastoreDirectory(tenantID, datastoreID)
	if err != nil {
		return err
	}
	if !safeSegment.MatchString(fileID) {
		return nil
	}
	if err := os.Remove(filepath.Join(directory, fileID)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove data table file: %w", err)
	}
	return nil
}

// DeleteDatastoreFiles removes every file of one data table: what dropping
// the table, or purging its tenant, leaves to the filesystem. It also takes
// any file an interrupted upload wrote and never committed to a row, because
// such a file lives in the same directory.
func (store *FileStore) DeleteDatastoreFiles(tenantID, datastoreID string) error {
	directory, err := store.datastoreDirectory(tenantID, datastoreID)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(directory); err != nil {
		return fmt.Errorf("remove data table files: %w", err)
	}
	return nil
}

// DatastoreFileIDs lists the files one data table holds on disk, for a test or
// an operator reconciling the store against the table. A table with no
// directory holds none.
func (store *FileStore) DatastoreFileIDs(tenantID, datastoreID string) ([]string, error) {
	directory, err := store.datastoreDirectory(tenantID, datastoreID)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read data table files: %w", err)
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			ids = append(ids, entry.Name())
		}
	}
	return ids, nil
}

// datastoreDirectory composes <root>/<tenant>/.datastore-files/<datastore>,
// refusing a tenant or a data table id that is not a safe segment, so no id
// can climb out of the store.
func (store *FileStore) datastoreDirectory(tenantID, datastoreID string) (string, error) {
	if !safeSegment.MatchString(tenantID) {
		return "", fmt.Errorf("a data table file needs a tenant")
	}
	if !safeSegment.MatchString(datastoreID) {
		return "", fmt.Errorf("a data table file needs a data table")
	}
	return filepath.Join(store.root, tenantID, DatastoreFilesDir, datastoreID), nil
}
