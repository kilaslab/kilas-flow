package nodes

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	encoding "encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// fileFolder is a store of files in a folder, whose files can be counted.
func fileFolder(t *testing.T) (engine.BinaryStore, func() int) {
	t.Helper()
	root := t.TempDir()
	store, err := binary.NewFileStore(root, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	return binary.For(store, "tenant-1", "exec-1"), func() int {
		files := 0
		if err := filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				files++
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return files
	}
}

func compression(t *testing.T, store engine.BinaryStore, contents []byte, parameters map[string]any) (map[string]workflow.BinaryRef, error) {
	t.Helper()
	reference, err := store.Put("files.zip", "application/zip", bytes.NewReader(contents))
	if err != nil {
		t.Fatal(err)
	}
	output, err := executeCompression(context.Background(), workflow.IRNode{Name: "Files", Parameters: parameters},
		workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}}}, engine.Request{Binaries: store})
	if err != nil {
		return nil, err
	}
	return output[0][0].Binary, nil
}

// Files are packed and unpacked on their way from the store to the store.
func TestCompressionHoldsNoFileInMemory(t *testing.T) {
	const megabytes = 40
	text := bytes.Repeat([]byte("a line of an export, 1234\n"), megabytes<<20/26)
	var archive, single bytes.Buffer
	packed := zip.NewWriter(&archive)
	entry, _ := packed.Create("export.csv")
	_, _ = entry.Write(text)
	_ = packed.Close()
	zipped := gzip.NewWriter(&single)
	_, _ = zipped.Write(text)
	_ = zipped.Close()
	for name, test := range map[string]struct {
		contents   []byte
		parameters map[string]any
		same       bool
	}{
		"unpack a ZIP archive": {archive.Bytes(), map[string]any{"operation": "decompress"}, true},
		"unpack a gzip file":   {single.Bytes(), map[string]any{"operation": "decompress"}, true},
		"pack a ZIP archive":   {text, map[string]any{"operation": "compress", "outputFormat": "zip", "binaryPropertyOutput": "file_0"}, false},
		"pack a gzip file":     {text, map[string]any{"operation": "compress", "outputFormat": "gzip"}, false},
	} {
		store, _ := fileFolder(t)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		made, err := compression(t, store, test.contents, test.parameters)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if taken := (after.TotalAlloc - before.TotalAlloc) >> 20; taken > megabytes/8 {
			t.Errorf("%s: %d MB were taken for a file of %d MB", name, taken, megabytes)
		}
		stored, _, err := store.Get(made["file_0"].ID)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		contents, err := io.ReadAll(stored)
		_ = stored.Close()
		if err != nil || test.same && !bytes.Equal(contents, text) {
			t.Errorf("%s: another file came out (%v)", name, err)
		}
		if !test.same { // It comes out again as it was.
			back, err := compression(t, store, contents, map[string]any{"operation": "decompress"})
			if err != nil || back["file_0"].Size != int64(len(text)) {
				t.Errorf("%s: unpacked again it is %+v, %v", name, back, err)
			}
		}
	}
}

// An archive that would unpack to too much is refused before its first file is stored,
// and one that says less than it holds stops at what it said.
func TestCompressionStoresNothingOfAnArchiveThatIsTooLarge(t *testing.T) {
	large := func(files, bytesEach int) []byte {
		var archive bytes.Buffer
		packed := zip.NewWriter(&archive)
		for index := range files {
			entry, _ := packed.Create(fmt.Sprintf("%d.txt", index))
			_, _ = entry.Write(make([]byte, bytesEach))
		}
		_ = packed.Close()
		return archive.Bytes()
	}
	lying := large(1, 1<<20)
	// The size in the archive's directory, at the end.
	directory := bytes.LastIndex(lying, []byte("PK\x01\x02"))
	encoding.LittleEndian.PutUint32(lying[directory+24:], 1000)
	var bomb bytes.Buffer
	packed := gzip.NewWriter(&bomb)
	_, _ = packed.Write(make([]byte, 65<<20))
	_ = packed.Close()
	for name, test := range map[string]struct {
		contents []byte
		want     string
	}{
		"too much together": {large(9, 15<<20), "larger than 134217728 bytes together"},
		"too many files":    {large(1001, 1), "more than 1000 files"},
		"one too large":     {large(2, 65<<20), "unpacks to more than"},
		"a large gzip file": {bomb.Bytes(), "unpacks to more than"},
		"says too little":   {lying, "0.txt"},
	} {
		store, files := fileFolder(t)
		made, err := compression(t, store, test.contents, map[string]any{"operation": "decompress"})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v, %v, want an error with %q", name, made, err, test.want)
		}
		if left := files(); left != 1 {
			t.Errorf("%s: %d files are stored beside the archive", name, left-1)
		}
	}
}

// The list of files in an archive has no limit of its own, and takes several times its
// length.
func TestCompressionAsksForTheListOfAnArchive(t *testing.T) {
	var archive bytes.Buffer
	packed := zip.NewWriter(&archive)
	for index := range 30_000 {
		_, _ = packed.Create(fmt.Sprintf("%d/", index))
	}
	_ = packed.Close()
	store, _ := fileFolder(t)
	reference, err := store.Put("files.zip", "application/zip", bytes.NewReader(archive.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}
	for megabytes, fits := range map[int64]bool{4: false, 32: true} {
		account := runmemory.New(megabytes<<20, false).Account()
		ctx, _ := runmemory.Begin(t.Context(), account)
		taken := allocated(func() {
			_, err = executeCompression(ctx, workflow.IRNode{Name: "Files", Parameters: map[string]any{"operation": "decompress"}},
				workflow.NodeInput{"main": {item}}, engine.Request{Binaries: store})
		})
		if fits && (err != nil || account.Data() < taken/2) {
			t.Errorf("%v, %d KB asked for and %d taken", err, account.Data()>>10, taken>>10)
		}
		if !fits && !runmemory.Refused(err) {
			t.Errorf("%v, want a refusal", err)
		}
		account.Close()
	}
}

// Runs that each open an archive with a long list go on one after another.
func TestRunsThatOpenLongArchivesWaitForEachOther(t *testing.T) {
	var archive bytes.Buffer
	packed := zip.NewWriter(&archive)
	for index := range 30_000 {
		_, _ = packed.Create(fmt.Sprintf("%d/", index))
	}
	_ = packed.Close()
	store, _ := fileFolder(t)
	pool := runmemory.New(14<<20, false)
	const runs = 6
	ended := make(chan error, runs)
	for range runs {
		reference, err := store.Put("files.zip", "application/zip", bytes.NewReader(archive.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}
		go func() {
			account := pool.Account()
			defer account.Close()
			ctx, _ := runmemory.Begin(t.Context(), account)
			_, err := executeCompression(ctx, workflow.IRNode{Name: "Files", Parameters: map[string]any{"operation": "decompress"}},
				workflow.NodeInput{"main": {item}}, engine.Request{Binaries: store})
			ended <- err
		}()
	}
	for range runs {
		if err := <-ended; err != nil {
			t.Error(err)
		}
	}
}

// closings is a store that counts its files that are open.
type closings struct {
	engine.BinaryStore
	open int
}

type openFile struct {
	*io.SectionReader
	body  io.Closer
	store *closings
}

func (file openFile) Close() error { file.store.open--; return file.body.Close() }

func (store *closings) Get(id string) (io.ReadCloser, workflow.BinaryRef, error) {
	body, meta, err := store.BinaryStore.Get(id)
	if err != nil {
		return nil, meta, err
	}
	store.open++
	return openFile{io.NewSectionReader(body.(io.ReaderAt), 0, 1<<30), body, store}, meta, nil
}

func TestCompressionClosesItsFiles(t *testing.T) {
	files, _ := fileFolder(t)
	store := &closings{BinaryStore: files}
	for _, parameters := range []map[string]any{{"operation": "compress"}, {"operation": "decompress"}} {
		_, _ = compression(t, store, []byte("no archive"), parameters)
		if store.open != 0 {
			t.Errorf("%v: %d files are left open", parameters, store.open)
		}
	}
}

// A file whose making fails is not stored, and what failed is told as it is.
func TestAFileThatIsNotWrittenToItsEndIsNotStored(t *testing.T) {
	failure := errors.New("no more")
	store, files := fileFolder(t)
	if _, err := putWritten(store, "a.txt", "text/plain", func(file io.Writer) error {
		_, _ = file.Write(make([]byte, 100_000))
		return failure
	}); err != failure {
		t.Errorf("%v, want %v", err, failure)
	}
	if _, err := putWritten(store, "a.txt", "text/plain", func(io.Writer) error { panic("a fault") }); err == nil {
		t.Error("a fault goes unseen")
	}
	if _, err := putWritten(refusing{store}, "a.txt", "text/plain", func(file io.Writer) error {
		_, err := file.Write(make([]byte, 100_000))
		return err
	}); !errors.Is(err, errDiskFull) || !strings.Contains(err.Error(), "a.txt") {
		t.Errorf("%v, want the store's error with the name", err)
	}
	if left := files(); left != 0 {
		t.Errorf("%d files are stored", left)
	}
}

var errDiskFull = errors.New("the disk is full")

type refusing struct{ engine.BinaryStore }

func (refusing) Put(_, _ string, body io.Reader) (workflow.BinaryRef, error) {
	_, _ = body.Read(make([]byte, 10))
	return workflow.BinaryRef{}, errDiskFull
}
