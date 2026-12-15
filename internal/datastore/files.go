package datastore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

// File columns (FEAT-27g2za).
//
// A file column holds at most one file per row. The bytes live in the binary
// store under the table's own directory (binary.DatastoreFilesDir), keyed by
// tenant and table rather than by execution, so they survive execution
// pruning and go only with their cell, their row, their table or their tenant.
// The cell holds the file's metadata as JSON text (FileMeta): what a host
// reading the table with SQL sees, and what every read returns. The bytes are
// never in a row.
//
// Only PutFile and ClearFile write a file cell. Every row write — insert,
// update, upsert, import, the node — refuses a value for one, null included,
// so a cell can never be pointed at a file it was not given.
//
// Ordering is what keeps the store and the tables agreeing:
//
//   - an upload writes its bytes first and the cell second, in a
//     transaction; a transaction that does not commit removes the bytes it
//     wrote, so a rollback leaves no file behind;
//   - a cell that loses its file (replaced, cleared, its row deleted, its
//     column dropped) has the file removed only after the statement that
//     emptied it committed, from the value that statement itself returned
//     (DELETE ... RETURNING), so a concurrent upload's file is never the one
//     removed and a rollback never removes a file still referenced;
//   - dropping a table, or purging a tenant, removes the table's whole
//     directory after the commit, which also takes a file an interrupted
//     upload wrote and never committed.
//
// A crash between an upload's write and its commit can still leave one file
// that no cell names. It lives in its table's directory, so the table's drop
// or its tenant's purge removes it.

// DefaultMaxFileBytes is the per-file bound until SetFileStorage says
// otherwise: ten mebibytes.
const DefaultMaxFileBytes int64 = 10 << 20

// maxFileNameBytes bounds a stored file name. 255 bytes is what most
// filesystems allow one name, so a name kept here still saves as one file.
const maxFileNameBytes = 255

// FileStorage is where a file column's bytes live. *binary.FileStore
// implements it; a test can stand in a failing one.
type FileStorage interface {
	PutDatastoreFile(tenantID, datastoreID string, body io.Reader, limit int64) (string, int64, error)
	OpenDatastoreFile(tenantID, datastoreID, fileID string) (io.ReadCloser, int64, error)
	DeleteDatastoreFile(tenantID, datastoreID, fileID string) error
	DeleteDatastoreFiles(tenantID, datastoreID string) error
}

var (
	// ErrFileStorageUnavailable reports a file operation on a server with no
	// binary storage. It names the setting, because the person who sees it
	// is rarely the one who left it unset.
	ErrFileStorageUnavailable = errors.New(
		"datastore: file columns need binary storage, which this server does not have: set binary.root (KILASFLOW_BINARY_ROOT) to a writable directory")
	// ErrFileNotFound reports a download of a cell that holds no file, or
	// whose file is no longer in the store.
	ErrFileNotFound = errors.New("datastore: this cell holds no file")
)

// FileTooLargeError refuses an upload past the per-file bound.
type FileTooLargeError struct {
	Column string
	Limit  int64
}

func (err *FileTooLargeError) Error() string {
	return fmt.Sprintf("datastore: a file in column %q may be at most %d bytes", err.Column, err.Limit)
}

// NotAFileColumnError refuses a file operation on a column of another type.
type NotAFileColumnError struct {
	Column string
	Type   ColumnType
}

func (err *NotAFileColumnError) Error() string {
	return fmt.Sprintf("datastore: column %q is a %s column, not a file column", err.Column, err.Type)
}

// FileValueError refuses a row write that names a file column: a file cell
// is written by uploading to it, never by a value.
type FileValueError struct {
	Column string
}

func (err *FileValueError) Error() string {
	return fmt.Sprintf("datastore: column %q is a file column, which a row write cannot set: upload the file to the row's cell, or clear the cell, through the file endpoint", err.Column)
}

// FileStorageError is a failure of the store underneath, not of the request:
// a full disk, a permission, a vanished directory. Its text names paths on
// the server, so an API answers it as a server fault and logs it.
type FileStorageError struct {
	Op  string
	Err error
}

func (err *FileStorageError) Error() string {
	return fmt.Sprintf("datastore: %s: %v", err.Op, err.Err)
}

func (err *FileStorageError) Unwrap() error { return err.Err }

// FileMeta is what a file cell holds and every read returns: never the bytes.
// SHA256 is the hex digest of the bytes, computed while they were written.
type FileMeta struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	MimeType string `json:"mimeType"`
	SHA256   string `json:"sha256"`
}

// Value is the metadata as a row carries it: a plain map, so an expression in
// a workflow reads it like any other object.
func (meta FileMeta) Value() map[string]any {
	return map[string]any{
		"id": meta.ID, "name": meta.Name, "size": meta.Size,
		"mimeType": meta.MimeType, "sha256": meta.SHA256,
	}
}

// fileIDPattern is a file id the store mints: the "file_" prefix and a UUID.
var fileIDPattern = regexp.MustCompile(`^file_[0-9a-f-]{36}$`)

// encodeFileMeta is a cell's text: the metadata in field order.
func encodeFileMeta(meta FileMeta) (string, error) {
	encoded, err := json.Marshal(meta)
	if err != nil {
		return "", fmt.Errorf("datastore: encode file metadata: %w", err)
	}
	return string(encoded), nil
}

// decodeFileMeta reads a cell back. ok is false for text that is not file
// metadata with an id the store could have minted, which is never trusted as
// a file: a host writing SQL into its own table can put anything in a cell.
func decodeFileMeta(raw any) (FileMeta, bool) {
	var text string
	switch v := deref(raw).(type) {
	case string:
		text = v
	case map[string]any:
		encoded, err := json.Marshal(v)
		if err != nil {
			return FileMeta{}, false
		}
		text = string(encoded)
	default:
		return FileMeta{}, false
	}
	var meta FileMeta
	if err := json.Unmarshal([]byte(text), &meta); err != nil || !fileIDPattern.MatchString(meta.ID) {
		return FileMeta{}, false
	}
	return meta, true
}

// FileMetaOf reads a file cell as a row returned it. ok is false for an empty
// cell or one that does not hold file metadata.
func FileMetaOf(value any) (FileMeta, bool) {
	if value == nil {
		return FileMeta{}, false
	}
	return decodeFileMeta(value)
}

// normalizeFileColumn checks what a file column may carry: an accept list,
// and none of the constraints that a cell written only by upload cannot
// honour.
func normalizeFileColumn(i int, col ColumnInput, def ColumnDef) (ColumnDef, error) {
	field := func(name string) string { return fmt.Sprintf("columns[%d].%s", i, name) }
	switch {
	case col.Unique:
		return ColumnDef{}, fielderr.New(field("unique"), "A file column %q cannot be unique: two rows may hold the same file.", col.Name)
	case col.Required:
		return ColumnDef{}, fielderr.New(field("required"), "A file column %q cannot be required: a row exists before its file is uploaded to it.", col.Name)
	case col.Default != nil:
		return ColumnDef{}, fielderr.New(field("default"), "A file column %q cannot have a default: each file is uploaded to its own row.", col.Name)
	case len(col.Options) > 0:
		return ColumnDef{}, fielderr.New(field("options"), "Column %q is a file column: only an options column takes a list of allowed values.", col.Name)
	case strings.TrimSpace(col.References) != "":
		return ColumnDef{}, fielderr.New(field("references"), "Column %q is a file column: only a reference column points into another data table.", col.Name)
	}
	accept, err := normalizeAccept(col.Name, col.Accept)
	if err != nil {
		return ColumnDef{}, fielderr.At(err, field("accept"))
	}
	if len(accept) > 0 {
		def.Accept = accept
	}
	return def, nil
}

// SetFileStorage gives the engine somewhere to keep file columns' bytes and
// the per-file bound. Without it a file column cannot be created, and a table
// that already has one (the storage was switched off after) still reads, but
// refuses uploads and downloads. maxBytes <= 0 means DefaultMaxFileBytes.
// onCleanupError hears a file that could not be removed after the write that
// released it committed: the write stands, and the operator learns of the
// file left on disk. It may be nil.
func (e *Engine) SetFileStorage(storage FileStorage, maxBytes int64, onCleanupError func(error)) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxFileBytes
	}
	e.files = storage
	e.maxFileBytes = maxBytes
	e.fileCleanupError = onCleanupError
}

// MaxFileBytes is the per-file bound uploads are held to, and zero when the
// engine has no file storage.
func (e *Engine) MaxFileBytes() int64 {
	if e.files == nil {
		return 0
	}
	return e.maxFileBytes
}

// refuseFileColumnsWithoutStorage refuses a definition that adds a file
// column on a server with no binary storage. field is where the refusal is
// placed: a create names the column's index, an add names "type".
func (e *Engine) refuseFileColumnsWithoutStorage(cols []ColumnDef, field func(index int) string) error {
	if e.files != nil {
		return nil
	}
	for index, col := range cols {
		if col.Type == ColumnFile {
			return fielderr.New(field(index), "Column %q is a file column, and this server has no binary storage for files. Ask the operator to set binary.root (KILASFLOW_BINARY_ROOT).", col.Name)
		}
	}
	return nil
}

// FileUpload is one file sent to a cell: what its client called it and said
// it is, and its bytes.
type FileUpload struct {
	Name        string
	ContentType string
	Body        io.Reader
}

// SanitizeFileName is the name a file is kept under: the last path element of
// what the client sent (either separator), valid UTF-8 with control and
// format characters removed, at most 255 bytes, "file" when nothing is left.
// It is a label, never a path, but a name that reaches a Content-Disposition
// header or a person's downloads folder must not be able to say more than a
// name.
func SanitizeFileName(raw string) string {
	raw = strings.ToValidUTF8(raw, "")
	raw = path.Base(strings.ReplaceAll(raw, `\`, "/"))
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, raw)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "." || cleaned == ".." || cleaned == "/" {
		cleaned = ""
	}
	for len(cleaned) > maxFileNameBytes {
		_, size := utf8.DecodeLastRuneInString(cleaned)
		cleaned = cleaned[:len(cleaned)-size]
	}
	if cleaned == "" {
		return "file"
	}
	return cleaned
}

// limitedFileReader reads a body and fails once it has given more than limit
// bytes, with a FileTooLargeError, so the store removes what it wrote.
type limitedFileReader struct {
	reader io.Reader
	left   int64
	err    error
}

func (reader *limitedFileReader) Read(p []byte) (int, error) {
	if reader.left < 0 {
		return 0, reader.err
	}
	if int64(len(p)) > reader.left+1 {
		p = p[:reader.left+1]
	}
	n, err := reader.reader.Read(p)
	reader.left -= int64(n)
	if reader.left < 0 {
		return n, reader.err
	}
	return n, err
}

// fileColumn resolves a column name to a file column of the table.
func fileColumn(cols []ColumnDef, name string) (ColumnDef, error) {
	for _, col := range cols {
		if strings.EqualFold(col.Name, name) {
			if col.Type != ColumnFile {
				return ColumnDef{}, &NotAFileColumnError{Column: col.Name, Type: col.Type}
			}
			return col, nil
		}
	}
	if canonical, reserved := reservedColumns[strings.ToLower(name)]; reserved {
		return ColumnDef{}, fmt.Errorf("datastore: column name %q is reserved (reserved word %q)", name, canonical)
	}
	return ColumnDef{}, fmt.Errorf("datastore: unknown column %q", name)
}

// fileColumns lists a table's file columns.
func fileColumns(cols []ColumnDef) []ColumnDef {
	var out []ColumnDef
	for _, col := range cols {
		if col.Type == ColumnFile {
			out = append(out, col)
		}
	}
	return out
}

// PutFile stores one file in one cell — a row's file column — replacing what
// the cell held, and answers the row as it now reads.
//
// The upload is refused before anything is written when the column is not a
// file column or the row does not exist; while it is written when it passes
// the per-file bound; and before the row changes when its type, resolved from
// its bytes (ResolveFileType), is not one the column accepts. The cell is
// then written in a transaction that removes the new file if it does not
// commit, and the file the cell held before is removed after it commits.
func (e *Engine) PutFile(ctx context.Context, tenantID, dsID string, rowID int64, column string, upload FileUpload) (Row, error) {
	if e.files == nil {
		return nil, ErrFileStorageUnavailable
	}
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return nil, err
	}
	col, err := fileColumn(cols, column)
	if err != nil {
		return nil, err
	}
	// The row must exist before a byte is stored. The transaction below
	// checks again, because the row can go while the bytes are written.
	if _, err := e.Get(ctx, tenantID, dsID, rowID); err != nil {
		return nil, err
	}
	head := make([]byte, 512)
	n, err := io.ReadFull(upload.Body, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("datastore: read the upload: %w", err)
	}
	head = head[:n]
	if int64(n) > e.maxFileBytes {
		return nil, &FileTooLargeError{Column: col.Name, Limit: e.maxFileBytes}
	}
	mediaType := ResolveFileType(upload.ContentType, head)
	if !AcceptsFileType(col.Accept, mediaType) {
		return nil, &FileTypeError{Column: col.Name, Type: mediaType, Accept: col.Accept}
	}

	digest := sha256.New()
	tooLarge := &FileTooLargeError{Column: col.Name, Limit: e.maxFileBytes}
	body := &limitedFileReader{
		reader: io.TeeReader(io.MultiReader(bytes.NewReader(head), upload.Body), digest),
		left:   e.maxFileBytes,
		err:    tooLarge,
	}
	fileID, size, err := e.files.PutDatastoreFile(tenantID, dsID, body, e.maxFileBytes)
	if err != nil {
		if errors.Is(err, tooLarge) || errors.Is(err, binary.ErrTooLarge) {
			return nil, tooLarge
		}
		return nil, &FileStorageError{Op: "store the file", Err: err}
	}
	meta := FileMeta{
		ID: fileID, Name: SanitizeFileName(upload.Name), Size: size,
		MimeType: mediaType, SHA256: hex.EncodeToString(digest.Sum(nil)),
	}
	cell, err := encodeFileMeta(meta)
	if err != nil {
		e.removeFiles(tenantID, dsID, []string{fileID})
		return nil, err
	}
	previous, err := e.writeFileCell(ctx, table, col, rowID, &cell)
	if err != nil {
		// Nothing names the new file: the transaction did not commit.
		e.removeFiles(tenantID, dsID, []string{fileID})
		return nil, err
	}
	if previous != "" && previous != fileID {
		e.removeFiles(tenantID, dsID, []string{previous})
	}
	return e.Get(ctx, tenantID, dsID, rowID)
}

// ClearFile empties one file cell and removes its file, answering the row as
// it now reads. Clearing an empty cell changes nothing and is not an error.
func (e *Engine) ClearFile(ctx context.Context, tenantID, dsID string, rowID int64, column string) (Row, error) {
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return nil, err
	}
	col, err := fileColumn(cols, column)
	if err != nil {
		return nil, err
	}
	previous, err := e.writeFileCell(ctx, table, col, rowID, nil)
	if err != nil {
		return nil, err
	}
	if previous != "" {
		e.removeFiles(tenantID, dsID, []string{previous})
	}
	return e.Get(ctx, tenantID, dsID, rowID)
}

// writeFileCell sets (or with a nil cell, empties) one file cell and answers
// the id of the file the cell held before, "" for none. The read of the old
// value and the write share a transaction, and on PostgreSQL the read locks
// the row, so two uploads to one cell each learn the file the other
// replaced and none is left on disk. SQLite serialises writers on its single
// connection. An emptying write of an empty cell writes nothing.
func (e *Engine) writeFileCell(ctx context.Context, table string, col ColumnDef, rowID int64, cell *string) (string, error) {
	dialect := e.dialect()
	q := func(name string) string { return quoteIdent(dialect, name) }
	var previous string
	err := e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		read := "SELECT " + q(col.Name) + " FROM " + q(table) + " WHERE " + q("id") + " = ?"
		if dialect == "postgres" {
			read += " FOR UPDATE"
		}
		e.emit(read)
		rows, err := tx.Raw(read, rowID).Rows()
		if err != nil {
			return fmt.Errorf("datastore: read file cell: %w", err)
		}
		found := false
		var current any
		for rows.Next() {
			found = true
			if err := rows.Scan(&current); err != nil {
				rows.Close()
				return fmt.Errorf("datastore: read file cell: %w", err)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("datastore: read file cell: %w", err)
		}
		rows.Close()
		if !found {
			return fmt.Errorf("%w: %d", ErrRowNotFound, rowID)
		}
		if meta, ok := FileMetaOf(current); ok {
			previous = meta.ID
		}
		if cell == nil && current == nil {
			return nil
		}
		var value any
		if cell != nil {
			value = *cell
		}
		write := "UPDATE " + q(table) + " SET " + q(col.Name) + " = ?, " + q("updatedAt") + " = " + stampNow(dialect, table) +
			" WHERE " + q("id") + " = ?"
		e.emit(write)
		if err := tx.Exec(write, value, rowID).Error; err != nil {
			return fmt.Errorf("datastore: write file cell: %w", err)
		}
		return e.fail(StageFile)
	})
	if err != nil {
		return "", err
	}
	return previous, nil
}

// OpenFile opens the file one cell holds, with its metadata. The caller
// closes the reader.
func (e *Engine) OpenFile(ctx context.Context, tenantID, dsID string, rowID int64, column string) (io.ReadCloser, FileMeta, error) {
	if e.files == nil {
		return nil, FileMeta{}, ErrFileStorageUnavailable
	}
	_, cols, _, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return nil, FileMeta{}, err
	}
	col, err := fileColumn(cols, column)
	if err != nil {
		return nil, FileMeta{}, err
	}
	row, err := e.Get(ctx, tenantID, dsID, rowID)
	if err != nil {
		return nil, FileMeta{}, err
	}
	meta, ok := FileMetaOf(row[col.Name])
	if !ok {
		return nil, FileMeta{}, ErrFileNotFound
	}
	// The table's own directory, whatever id the cell names: a cell can only
	// ever reach a file of its own table in its own tenant.
	body, size, err := e.files.OpenDatastoreFile(tenantID, dsID, meta.ID)
	if err != nil {
		if errors.Is(err, binary.ErrNotFound) {
			return nil, FileMeta{}, ErrFileNotFound
		}
		return nil, FileMeta{}, &FileStorageError{Op: "open the file", Err: err}
	}
	meta.Size = size
	return body, meta, nil
}

// removeFiles deletes files whose cells no longer name them. It runs after
// the statement that released them committed, so a failure cannot undo the
// write: it is reported to the operator's hook and the file stays on disk
// until its table or its tenant goes.
func (e *Engine) removeFiles(tenantID, dsID string, ids []string) {
	if e.files == nil {
		return
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if err := e.files.DeleteDatastoreFile(tenantID, dsID, id); err != nil && e.fileCleanupError != nil {
			e.fileCleanupError(fmt.Errorf("datastore: remove file %s of %s: %w", id, dsID, err))
		}
	}
}

// removeTableFiles deletes a dropped table's whole file directory.
func (e *Engine) removeTableFiles(tenantID, dsID string) {
	if e.files == nil {
		return
	}
	if err := e.files.DeleteDatastoreFiles(tenantID, dsID); err != nil && e.fileCleanupError != nil {
		e.fileCleanupError(fmt.Errorf("datastore: remove the files of %s: %w", dsID, err))
	}
}

// fileIDsOf collects the file ids the given rows' file cells name.
func fileIDsOf(rows []Row, cols []ColumnDef) []string {
	var ids []string
	for _, row := range rows {
		for _, col := range cols {
			if meta, ok := FileMetaOf(row[col.Name]); ok {
				ids = append(ids, meta.ID)
			}
		}
	}
	return ids
}

// deleteReleasingFiles runs a DELETE and answers how many rows it removed and
// the ids of the files their cells named. A table with no file column runs
// the statement as it is. One with file columns appends RETURNING for them,
// so the ids are the values the statement itself removed — not a read taken
// before it, which a concurrent upload could have changed since. Both SQLite
// (3.35 and later) and PostgreSQL support DELETE ... RETURNING.
func (e *Engine) deleteReleasingFiles(db *gorm.DB, statement string, cols []ColumnDef, args ...any) (int64, []string, error) {
	files := fileColumns(cols)
	if len(files) == 0 {
		e.emit(statement)
		res := db.Exec(statement, args...)
		return res.RowsAffected, nil, res.Error
	}
	dialect := e.dialect()
	quoted := make([]string, len(files))
	for i, col := range files {
		quoted[i] = quoteIdent(dialect, col.Name)
	}
	statement += " RETURNING " + strings.Join(quoted, ", ")
	e.emit(statement)
	rows, err := db.Raw(statement, args...).Rows()
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var deleted int64
	var ids []string
	for rows.Next() {
		cells := make([]any, len(files))
		holders := make([]any, len(files))
		for i := range cells {
			holders[i] = &cells[i]
		}
		if err := rows.Scan(holders...); err != nil {
			return 0, nil, err
		}
		deleted++
		for _, cell := range cells {
			if meta, ok := FileMetaOf(cell); ok {
				ids = append(ids, meta.ID)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	return deleted, ids, nil
}

// columnFileIDs reads the file ids one file column holds, inside the
// transaction that drops the column. On PostgreSQL the table is locked first,
// as the DROP COLUMN would lock it anyway, so no upload commits a file into
// the column between this read and the drop; SQLite serialises writers.
func (e *Engine) columnFileIDs(tx *gorm.DB, table string, col ColumnDef) ([]string, error) {
	dialect := e.dialect()
	if dialect == "postgres" {
		lock := "LOCK TABLE " + quoteIdent(dialect, table) + " IN ACCESS EXCLUSIVE MODE"
		e.emit(lock)
		if err := tx.Exec(lock).Error; err != nil {
			return nil, fmt.Errorf("datastore: lock %s: %w", table, err)
		}
	}
	statement := "SELECT " + quoteIdent(dialect, col.Name) + " FROM " + quoteIdent(dialect, table) +
		" WHERE " + quoteIdent(dialect, col.Name) + " IS NOT NULL"
	e.emit(statement)
	rows, err := tx.Raw(statement).Rows()
	if err != nil {
		return nil, fmt.Errorf("datastore: read the files of %s: %w", col.Name, err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var cell any
		if err := rows.Scan(&cell); err != nil {
			return nil, fmt.Errorf("datastore: read the files of %s: %w", col.Name, err)
		}
		if meta, ok := FileMetaOf(cell); ok {
			ids = append(ids, meta.ID)
		}
	}
	return ids, rows.Err()
}
