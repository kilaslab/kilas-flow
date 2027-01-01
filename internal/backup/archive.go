// Package backup writes everything a server keeps into one file, and puts it back.
//
// The file is a gzipped tar: what it is (backup.json), the database, the files of
// runs and workflows, and at the very end what has to be in it (end.json). A file
// that was cut short has no end, and is refused.
package backup

import (
	"archive/tar"
	"bufio"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

const (
	format       = 1
	manifestName = "backup.json"
	endName      = "end.json"
	sqliteName   = "database.db"
	schemaName   = "postgres/schema.json"
	rowsFolder   = "postgres/rows/"
	filesFolder  = "files/"

	sqliteMagic = "SQLite format 3\x00"
	// What is read whole into memory before it is written.
	chunk = 1 << 20
	// The largest of the two descriptions. They hold one short line for each table.
	maxDescription = 64 << 20
)

// Folder is a directory of the server whose files belong to the backup.
type Folder struct {
	// Name is what it is called in the file, and Key the setting that names it.
	Name, Key string
	// Path is where it is on this server, or empty where the setting is.
	Path string
}

// Manifest says what a backup is.
type Manifest struct {
	Format  int       `json:"format"`
	Server  string    `json:"serverVersion"`
	Created time.Time `json:"createdAt"`
	Driver  string    `json:"driver"`
	Schema  int64     `json:"schemaVersion"`
	Prefix  string    `json:"tablePrefix,omitempty"`
	// KeyCheck is a word sealed with the credential key. Whoever restores the backup
	// learns from it whether they have that key, before anything is replaced.
	KeyCheck []byte `json:"keyCheck,omitempty"`
	// Credentials counts them. Without a KeyCheck nobody can tell which key they need.
	Credentials int64 `json:"credentials,omitempty"`
}

// KeyUnknown reports credentials of which the backup does not know the key.
func (manifest Manifest) KeyUnknown() bool {
	return manifest.Credentials > 0 && len(manifest.KeyCheck) == 0
}

// sealedCredentials are those of a server, as they are stored.
type sealedCredentials struct {
	total int64
	some  []sealedCredential
}

type sealedCredential struct {
	ID, Tenant, Type string
	Payload          []byte
}

func (sealedCredentials) count(prefix string) string {
	return `SELECT count(*) FROM "` + prefix + `credentials"`
}

// newest reads enough to tell a wrong key from a few credentials that no key opens.
func (sealedCredentials) newest(prefix string) string {
	return `SELECT id, tenant_id, type, payload FROM "` + prefix + `credentials" ORDER BY id DESC LIMIT 20`
}

// ErrNoKey is a server with credentials whose key was not given.
var ErrNoKey = errors.New("the server holds credentials, and its encryption key is not set here")

// takeKey notes which key the credentials need, and refuses one that opens none of
// them: a backup that names the wrong key is refused later by whoever has the right one.
func (manifest *Manifest) takeKey(options Options, found sealedCredentials) (err error) {
	manifest.Credentials = found.total
	if options.LostKey {
		return nil
	}
	if found.total > 0 && options.Cipher == nil {
		return ErrNoKey
	}
	opens := func(one sealedCredential) bool {
		_, err := options.Cipher.Open(one.Payload, credentials.CredentialAAD(one.Tenant, one.ID, one.Type))
		return err == nil
	}
	if len(found.some) > 0 && !slices.ContainsFunc(found.some, opens) {
		return ErrOtherKey
	}
	manifest.KeyCheck, err = sealKeyCheck(options.Cipher)
	return err
}

// ErrOtherKey is a key that opens none of the server's credentials.
var ErrOtherKey = errors.New("the encryption key that is set here opens none of the server's credentials")

// Contents is what went into a backup, and what came out of one.
type Contents struct {
	// Rows counts those of each table of a PostgreSQL database.
	Rows map[string]int64 `json:"rows,omitempty"`
	// Database is the size of a SQLite file.
	Database int64             `json:"database,omitempty"`
	Folders  map[string]Counts `json:"folders"`
	// Changed are files that were written to while they were copied, and Skipped
	// what is neither a file nor a folder nor a link.
	Changed []string `json:"changed,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
}

// Counts are the files of a folder.
type Counts struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

func (contents *Contents) count(folder string, bytes int64) {
	counts := contents.Folders[folder]
	counts.Files++
	counts.Bytes += bytes
	contents.Folders[folder] = counts
}

// ErrKey is a backup whose credentials the configured key does not open.
var ErrKey = errors.New("the encryption key of this server is not the one the backup was made with")

const keyWord = "kilasflow"

// keyAAD belongs to no credential: no tenant has an empty name.
var keyAAD = credentials.CredentialAAD("", "backup", "key-check")

func sealKeyCheck(cipher *credentials.Cipher) ([]byte, error) {
	if cipher == nil {
		return nil, nil
	}
	return cipher.Seal(map[string]string{"word": keyWord}, keyAAD)
}

// opens reports whether cipher opens the credentials of the backup.
func (manifest Manifest) opens(cipher *credentials.Cipher) bool {
	if len(manifest.KeyCheck) == 0 {
		return true
	}
	if cipher == nil {
		return false
	}
	fields, err := cipher.Open(manifest.KeyCheck, keyAAD)
	return err == nil && fields["word"] == keyWord
}

// writer writes the file.
type writer struct {
	zip *gzip.Writer
	tar *tar.Writer
	now time.Time
}

func newWriter(out io.Writer, now time.Time) *writer {
	// The fastest level: the data of runs is compressed already.
	zip, _ := gzip.NewWriterLevel(out, gzip.BestSpeed)
	return &writer{zip: zip, tar: tar.NewWriter(zip), now: now}
}

func (out *writer) header(name string, size int64) error {
	return out.tar.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: 0o600, ModTime: out.now, Format: tar.FormatPAX})
}

func (out *writer) bytes(name string, content []byte) error {
	if err := out.header(name, int64(len(content))); err != nil {
		return err
	}
	_, err := out.tar.Write(content)
	return err
}

func (out *writer) json(name string, value any) error {
	content, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return out.bytes(name, content)
}

func (out *writer) close() error {
	if err := out.tar.Close(); err != nil {
		return err
	}
	return out.zip.Close()
}

// parts writes a stream of unknown length as entries of one chunk each.
type parts struct {
	out    *writer
	name   string
	number int
	buffer []byte
}

func (stream *parts) Write(content []byte) (int, error) {
	written := len(content)
	for len(content) > 0 {
		room := min(chunk-len(stream.buffer), len(content))
		stream.buffer = append(stream.buffer, content[:room]...)
		content = content[room:]
		if len(stream.buffer) == chunk {
			if err := stream.flush(); err != nil {
				return 0, err
			}
		}
	}
	return written, nil
}

func (stream *parts) flush() error {
	if len(stream.buffer) == 0 {
		return nil
	}
	stream.number++
	err := stream.out.bytes(fmt.Sprintf("%s/%08d", stream.name, stream.number), stream.buffer)
	stream.buffer = stream.buffer[:0]
	return err
}

// reader reads the file, entry by entry.
type reader struct {
	tar  *tar.Reader
	zip  *gzip.Reader
	next *tar.Header
}

// open reads what the backup is. copied is set where the file is a bare SQLite
// database, such as the copy a server makes before an upgrade.
func open(in io.Reader) (from *reader, manifest Manifest, copied io.Reader, err error) {
	buffered := bufio.NewReaderSize(in, 64<<10)
	if magic, _ := buffered.Peek(len(sqliteMagic)); string(magic) == sqliteMagic {
		return nil, Manifest{}, buffered, nil
	}
	zip, err := gzip.NewReader(buffered)
	if err != nil {
		return nil, Manifest{}, nil, errors.New("this is no backup of kilasflow")
	}
	from = &reader{zip: zip, tar: tar.NewReader(zip)}
	if err := from.advance(); err != nil {
		return nil, Manifest{}, nil, err
	}
	if from.next == nil || path.Clean(from.next.Name) != manifestName {
		return nil, Manifest{}, nil, errors.New("this is no backup made with kilasflow -backup. " +
			"One made by hand, with tar or pg_dump, goes back the way it was made")
	}
	if err := from.json(&manifest); err != nil {
		return nil, Manifest{}, nil, err
	}
	if manifest.Format != format {
		return nil, Manifest{}, nil, fmt.Errorf("the backup was made by a newer kilasflow (%s): restore it with that version or a later one", manifest.Server)
	}
	return from, manifest, nil, from.advance()
}

// advance goes to the next entry; next is nil behind the last.
func (from *reader) advance() error {
	header, err := from.tar.Next()
	switch {
	case errors.Is(err, io.EOF):
		from.next = nil
		return nil
	case err != nil:
		return cut(err)
	}
	from.next = header
	return nil
}

func (from *reader) json(into any) error {
	content, err := io.ReadAll(io.LimitReader(from.tar, maxDescription))
	if err != nil {
		return cut(err)
	}
	if err := json.Unmarshal(content, into); err != nil {
		return fmt.Errorf("read %s of the backup: %w", from.next.Name, err)
	}
	return nil
}

// stream reads the entries whose names begin with prefix as one.
type stream struct {
	from   *reader
	prefix string
}

func (one *stream) Read(into []byte) (int, error) {
	for one.from.next != nil && strings.HasPrefix(one.from.next.Name, one.prefix) {
		read, err := one.from.tar.Read(into)
		if read > 0 || (err != nil && !errors.Is(err, io.EOF)) {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return read, cut(err)
		}
		if err == nil {
			return 0, nil
		}
		if err := one.from.advance(); err != nil {
			return 0, err
		}
	}
	return 0, io.EOF
}

// end reads to the very end, where the checksum is.
func (from *reader) end() (Contents, error) {
	var contents Contents
	if from.next == nil || from.next.Name != endName {
		return contents, errCut
	}
	if err := from.json(&contents); err != nil {
		return contents, err
	}
	if err := from.advance(); err != nil {
		return contents, err
	}
	if from.next != nil {
		return contents, fmt.Errorf("the backup goes on behind its end, with %q", from.next.Name)
	}
	if _, err := io.Copy(io.Discard, from.zip); err != nil {
		return contents, cut(err)
	}
	return contents, nil
}

// blame is why a restore failed: the file, where the rest of it does not fit its
// checksum, and otherwise err. A damaged file can hold SQL that only fails to run.
func (from *reader) blame(ctx context.Context, err error) error {
	if err == nil || ctx.Err() != nil {
		return err
	}
	if _, broken := io.Copy(io.Discard, &cancelled{ctx, from.zip}); broken != nil && ctx.Err() == nil {
		return cut(broken)
	}
	return err
}

var errCut = errors.New("the backup is not complete: it ends too early")

// cut says plainly what a damaged file is.
func cut(err error) error {
	var corrupt flate.CorruptInputError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, io.ErrUnexpectedEOF):
		return errCut
	case errors.Is(err, gzip.ErrChecksum), errors.Is(err, gzip.ErrHeader), errors.Is(err, tar.ErrHeader), errors.As(err, &corrupt):
		return fmt.Errorf("the backup is damaged: %w", err)
	}
	return fmt.Errorf("read the backup: %w", err)
}

// inside is a name of an entry below a folder, checked: the file may have been made
// by somebody else.
func inside(name string) (string, error) {
	clean := path.Clean(name)
	if clean == "." || !fs.ValidPath(clean) {
		return "", fmt.Errorf("the backup holds a file with the name %q", name)
	}
	return clean, nil
}
