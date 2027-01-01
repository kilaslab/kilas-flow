package nodes_test

import (
	"bytes"
	"context"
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
