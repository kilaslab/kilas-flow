package nodes

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	encoding "encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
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
