package nodes_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestADataLoaderReadsTheFilesOfItsItems(t *testing.T) {
	t.Parallel()
	store := binaryStore(t)
	file := func(name, mediaType string, content []byte) workflow.BinaryRef {
		ref, err := store.Put(name, mediaType, bytes.NewReader(content))
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	item := workflow.Item{
		JSON: map[string]any{"id": "f1", "text": "not this"},
		Binary: map[string]workflow.BinaryRef{
			"data":  file("harga.md", "text/markdown", []byte("# Harga\nKopi 20.000")),
			"extra": file("jam.txt", "application/octet-stream", []byte("Buka jam 8")),
			"photo": file("toko.png", "image/png", []byte("\x89PNG")),
		},
	}
	load := func(item workflow.Item, parameters map[string]any) ([]string, error) {
		output, err := nodes.ExecuteDocumentLoaderForTest(context.Background(), workflow.IRNode{Name: "Loader", Parameters: parameters},
			workflow.NodeInput{"main": {item}}, engine.Request{Binaries: store})
		if err != nil {
			return nil, err
		}
		var texts []string
		for _, document := range output[0] {
			if document.JSON["metadata"].(map[string]any)["id"] != "f1" {
				t.Errorf("metadata = %v, want the file's id", document.JSON["metadata"])
			}
			texts = append(texts, document.JSON["text"].(string))
		}
		return texts, nil
	}

	pdf := workflow.Item{JSON: item.JSON, Binary: map[string]workflow.BinaryRef{"data": file("katalog.pdf", "application/pdf", minimalPDF("KatalogProduk"))}}
	if got, err := load(pdf, map[string]any{"source": "files"}); err != nil || len(got) != 1 || !strings.Contains(got[0], "KatalogProduk") {
		t.Errorf("a PDF = %q, %v", got, err)
	}

	one := map[string]any{"source": "files", "binaryMode": "specificField", "binaryDataKey": "extra"}
	if got, err := load(item, one); err != nil || !reflect.DeepEqual(got, []string{"Buka jam 8"}) {
		t.Errorf("one property = %q, %v", got, err)
	}
	if _, err := load(item, map[string]any{"source": "files"}); err == nil || !strings.Contains(err.Error(), "image/png") {
		t.Errorf("a picture among the files: %v, want it named", err)
	}
	delete(item.Binary, "photo")
	if got, err := load(item, map[string]any{"source": "files", "text": "hidden"}); err != nil || !reflect.DeepEqual(got, []string{"# Harga\nKopi 20.000", "Buka jam 8"}) {
		t.Errorf("every file = %q, %v", got, err)
	}
	// An import from before the setting holds n8n's dataType, and reads its Text.
	if got, err := load(item, map[string]any{"dataType": "binary", "text": "from Extract"}); err != nil || !reflect.DeepEqual(got, []string{"from Extract"}) {
		t.Errorf("an older import = %q, %v", got, err)
	}
	item.Binary = nil
	if _, err := load(item, map[string]any{"source": "files"}); err == nil || !strings.Contains(err.Error(), "carries no file") {
		t.Errorf("no file: %v", err)
	}
}

func wordFile(t *testing.T, text string) []byte {
	t.Helper()
	var packed bytes.Buffer
	archive := zip.NewWriter(&packed)
	part, err := archive.Create("word/document.xml")
	if err == nil {
		_, err = part.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`))
	}
	if err = errors.Join(err, archive.Close()); err != nil {
		t.Fatal(err)
	}
	return packed.Bytes()
}

// A Word document is told by its type, its name or its contents, or read as one where
// the loader says so.
func TestADataLoaderReadsWordDocuments(t *testing.T) {
	t.Parallel()
	const word = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	store := binaryStore(t)
	load := func(name, mediaType string, content []byte, format any) (string, error) {
		ref, err := store.Put(name, mediaType, bytes.NewReader(content))
		if err != nil {
			t.Fatal(err)
		}
		// The type the store settles on is not what is tested here.
		ref.MediaType = mediaType
		parameters := map[string]any{"source": "files"}
		if format != nil {
			parameters["fileFormat"] = format
		}
		output, err := nodes.ExecuteDocumentLoaderForTest(context.Background(), workflow.IRNode{Name: "Loader", Parameters: parameters},
			workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": ref}}}}, engine.Request{Binaries: store})
		if err != nil {
			return "", err
		}
		return output[0][0].JSON["text"].(string), nil
	}
	document := wordFile(t, "Cuti 12 hari")
	for name, test := range map[string]struct {
		file, mediaType string
		format          any
	}{
		"by its type":       {"aturan", word, nil},
		"by its name":       {"aturan.docx", "application/octet-stream", nil},
		"by its contents":   {"aturan", "application/octet-stream", "auto"},
		"with the old type": {"aturan.docx", "application/msword", nil},
		"as chosen":         {"aturan.txt", "text/plain", "docx"},
		"by an expression":  {"aturan.txt", "text/plain", loaderExpression("{{ 'do' + 'cx' }}")},
	} {
		if got, err := load(test.file, test.mediaType, document, test.format); err != nil || got != "Cuti 12 hari" {
			t.Errorf("%s: read %q, %v", name, got, err)
		}
	}
	if got, err := load("harga", "application/x-odd", []byte("Kopi 20.000"), "text"); err != nil || got != "Kopi 20.000" {
		t.Errorf("text of an odd type = %q, %v", got, err)
	}
	if _, err := load("lama.doc", "application/msword", []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"), nil); err == nil || !strings.Contains(err.Error(), "save it as .docx") {
		t.Errorf("an old .doc: %v", err)
	}
	if _, err := load("a.docx", word, document, "epub"); err == nil || !strings.Contains(err.Error(), "File format must be") {
		t.Errorf("an unknown format: %v", err)
	}
}
