package nodes_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestExtractFromFileReadsTextAndJSON(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	textRef, err := store.Put("note.txt", "text/plain", strings.NewReader("hello from a file"))
	if err != nil {
		t.Fatalf("Put text = %v", err)
	}
	jsonRef, err := store.Put("doc.json", "application/json", strings.NewReader(`{"ok":true}`))
	if err != nil {
		t.Fatalf("Put json = %v", err)
	}

	executor := engine.ExecutorFunc(nodes.ExecuteExtractFromFileForTest)
	textOut, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "text", "binaryPropertyName": "data"},
	}, workflow.NodeInput{"main": {{Binary: map[string]workflow.BinaryRef{"data": textRef}}}}, engine.Request{Binaries: store})
	if err != nil {
		t.Fatalf("text extract = %v", err)
	}
	if textOut[0][0].JSON["text"] != "hello from a file" {
		t.Fatalf("text = %#v", textOut[0][0].JSON["text"])
	}

	jsonOut, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "json"},
	}, workflow.NodeInput{"main": {{Binary: map[string]workflow.BinaryRef{"data": jsonRef}}}}, engine.Request{Binaries: store})
	if err != nil {
		t.Fatalf("json extract = %v", err)
	}
	decoded, _ := jsonOut[0][0].JSON["text"].(map[string]any)
	if decoded["ok"] != true {
		t.Fatalf("json = %#v", jsonOut[0][0].JSON["text"])
	}

	// Replace item data: off unless asked for (the run above wrote to a field),
	// and when on the file's object is the item's whole data.
	replace := func(contents string, parameters map[string]any) (workflow.NodeOutput, error) {
		ref, err := store.Put("doc.json", "application/json", strings.NewReader(contents))
		if err != nil {
			t.Fatalf("Put json = %v", err)
		}
		return executor.Execute(context.Background(), workflow.IRNode{
			ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
		}, workflow.NodeInput{"main": {{JSON: map[string]any{"before": 1.0}, Binary: map[string]workflow.BinaryRef{"data": ref}}}}, engine.Request{Binaries: store})
	}
	on := map[string]any{"operation": "json", "replaceJson": true, "destinationKey": "ignored"}
	for name, contents := range map[string]string{"an object": `{"ok":true,"n":{"a":1}}`, "an object after a byte order mark": "\ufeff" + `{"ok":true,"n":{"a":1}}`} {
		replaced, err := replace(contents, on)
		if err != nil {
			t.Fatalf("%s: replace = %v", name, err)
		}
		item := replaced[0][0]
		if nested, _ := item.JSON["n"].(map[string]any); len(item.JSON) != 2 || item.JSON["ok"] != true || nested["a"] != 1.0 || item.Binary["data"].ID == "" {
			t.Fatalf("%s: item = %#v, want the file's object as the whole data and the file kept", name, item)
		}
	}
	for contents, kind := range map[string]string{`[{"ok":true}]`: "a JSON array", `"words"`: "a JSON string", `42`: "a JSON number", `false`: "true or false", `null`: "null"} {
		if _, err := replace(contents, on); err == nil || !strings.Contains(err.Error(), "the file holds "+kind+", not a JSON object") {
			t.Errorf("replace of %s = %v, want it refused as %s", contents, err, kind)
		}
	}
	if _, err := replace(`{"ok":true}`, map[string]any{"operation": "text", "replaceJson": true}); err == nil || !strings.Contains(err.Error(), "replaceJson needs the json operation") {
		t.Errorf("replace with the text operation = %v, want it refused", err)
	}
	if kept, err := replace(`{"ok":true}`, map[string]any{"operation": "json", "replaceJson": false}); err != nil || kept[0][0].JSON["before"] != 1.0 {
		t.Errorf("replace turned off = %#v (%v), want the item's own data kept", kept, err)
	}

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Lookup(nodes.ExtractFromFileNodeType, workflow.V(1))
	for name, test := range map[string]struct {
		parameters map[string]any
		needle     string
	}{
		"on with the json operation": {map[string]any{"operation": "json", "replaceJson": true}, ""},
		"off with another operation": {map[string]any{"operation": "csv", "replaceJson": false}, ""},
		"on with another operation":  {map[string]any{"operation": "csv", "replaceJson": true}, "replaceJson needs the json operation"},
		"on with the default (pdf)":  {map[string]any{"replaceJson": true}, "replaceJson needs the json operation"},
		"not a boolean":              {map[string]any{"operation": "json", "replaceJson": "yes"}, "replaceJson must be true or false"},
	} {
		err := definition.Validate(workflow.Node{Parameters: test.parameters})
		if (test.needle == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), test.needle)) {
			t.Errorf("%s: Validate() = %v, want %q", name, err, test.needle)
		}
	}
}

// A field that the item does not have stands for its only file, and never for one of
// several: that was another one from run to run.
func TestAFieldThatIsNotThereIsNotAnyOfTheItemsFiles(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	files := map[string]workflow.BinaryRef{}
	for _, name := range []string{"terms", "invoice"} {
		file, err := store.Put(name+".html", "text/html", strings.NewReader("<p>"+name+"</p>"))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = file
	}
	for name, read := range map[string]func(files map[string]workflow.BinaryRef) (any, error){
		"Extract From File": func(files map[string]workflow.BinaryRef) (any, error) {
			out, err := engine.ExecutorFunc(nodes.ExecuteExtractFromFileForTest).Execute(context.Background(), workflow.IRNode{Name: "x", Parameters: map[string]any{"operation": "text"}},
				workflow.NodeInput{"main": {{Binary: files}}}, engine.Request{Binaries: store})
			if err != nil {
				return nil, err
			}
			return out[0][0].JSON["text"], nil
		},
		"HTML": func(files map[string]workflow.BinaryRef) (any, error) {
			out, err := runHTMLErr(t, store, map[string]any{
				"operation": "extractHtmlContent", "sourceData": "binary",
				"extractionValues": extractionRows(map[string]any{"key": "p", "cssSelector": "p"}),
			}, workflow.Item{Binary: files})
			if err != nil {
				return nil, err
			}
			return out[0].JSON["p"], nil
		},
	} {
		if text, err := read(map[string]workflow.BinaryRef{"invoice": files["invoice"]}); err != nil || !strings.Contains(fmt.Sprint(text), "invoice") {
			t.Errorf("%s, the only file: %v, %v", name, text, err)
		}
		for range 20 {
			if text, err := read(files); err == nil || !strings.Contains(err.Error(), `has no binary property "data"; it has invoice, terms`) {
				t.Fatalf("%s, two files and neither named: read %v, %v", name, text, err)
			}
		}
	}
}

func TestExtractFromFileReadsAPDFTextLayer(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	ref, err := store.Put("hello.pdf", "application/pdf", bytes.NewReader(minimalPDF("HelloPDF")))
	if err != nil {
		t.Fatalf("Put pdf = %v", err)
	}
	output, err := engine.ExecutorFunc(nodes.ExecuteExtractFromFileForTest).Execute(context.Background(), workflow.IRNode{
		ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "pdf"},
	}, workflow.NodeInput{"main": {{Binary: map[string]workflow.BinaryRef{"data": ref}}}}, engine.Request{Binaries: store})
	if err != nil {
		t.Fatalf("pdf extract = %v", err)
	}
	text, _ := output[0][0].JSON["text"].(string)
	if !strings.Contains(text, "HelloPDF") {
		t.Fatalf("pdf text = %q, want HelloPDF", text)
	}
}

func TestExtractFromFileRefusesWithoutBinaries(t *testing.T) {
	t.Parallel()

	_, err := engine.ExecutorFunc(nodes.ExecuteExtractFromFileForTest).Execute(context.Background(), workflow.IRNode{
		ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "text"},
	}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "binary storage") {
		t.Fatalf("err = %v, want binary storage", err)
	}
}

func minimalPDF(text string) []byte { return paddedPDF(text, 0) }

// paddedPDF has an object of that many bytes besides, which nothing refers to.
func paddedPDF(text string, padding int) []byte {
	stream := "BT /F1 12 Tf 72 720 Td (" + text + ") Tj ET"
	objects := []string{
		"1 0 obj<< /Type /Catalog /Pages 2 0 R >>endobj\n",
		"2 0 obj<< /Type /Pages /Kids [3 0 R] /Count 1 >>endobj\n",
		"3 0 obj<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources<< /Font<< /F1 5 0 R >> >> >>endobj\n",
		"4 0 obj<< /Length " + itoa(len(stream)) + " >>stream\n" + stream + "\nendstream\nendobj\n",
		"5 0 obj<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>endobj\n",
	}
	if padding > 0 {
		objects = append(objects, "6 0 obj<< /Length "+itoa(padding)+" >>stream\n"+strings.Repeat("x", padding)+"\nendstream\nendobj\n")
	}
	header := "%PDF-1.4\n"
	offsets := make([]int, len(objects))
	cursor := len(header)
	body := header
	for index, object := range objects {
		offsets[index] = cursor
		body += object
		cursor += len(object)
	}
	xrefPos := cursor
	xref := "xref\n0 " + itoa(len(objects)+1) + "\n0000000000 65535 f \n"
	for _, offset := range offsets {
		padded := fmt.Sprintf("%010d 00000 n \n", offset)
		xref += padded
	}
	xref += "trailer<< /Size " + itoa(len(objects)+1) + " /Root 1 0 R >>\nstartxref\n" + itoa(xrefPos) + "\n%%EOF\n"
	return []byte(body + xref)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func TestExtractFromFileReadsCSVAndXLSXAndBinary(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	csvRef, err := store.Put("rows.csv", "text/csv", strings.NewReader("name,role\nAda,engineer\nGrace,admiral\n"))
	if err != nil {
		t.Fatalf("Put csv = %v", err)
	}
	var workbook bytes.Buffer
	if err := writeXLSXFixture(&workbook); err != nil {
		t.Fatalf("build xlsx fixture = %v", err)
	}
	xlsxRef, err := store.Put("rows.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", &workbook)
	if err != nil {
		t.Fatalf("Put xlsx = %v", err)
	}
	pdfishRef, err := store.Put("blob.bin", "application/octet-stream", strings.NewReader("raw bytes"))
	if err != nil {
		t.Fatalf("Put bin = %v", err)
	}

	executor := engine.ExecutorFunc(nodes.ExecuteExtractFromFileForTest)

	csvOut, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "csv", "destinationKey": "text"},
	}, workflow.NodeInput{"main": {{Binary: map[string]workflow.BinaryRef{"data": csvRef}}}}, engine.Request{Binaries: store})
	if err != nil {
		t.Fatalf("csv extract = %v", err)
	}
	if len(csvOut[0]) != 2 {
		t.Fatalf("csv rows = %d items, want 2 (one per row, as n8n emits)", len(csvOut[0]))
	}
	if csvOut[0][0].JSON["name"] != "Ada" || csvOut[0][1].JSON["role"] != "admiral" {
		t.Fatalf("csv rows = %#v", csvOut[0])
	}

	xlsxOut, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "xlsx"},
	}, workflow.NodeInput{"main": {{Binary: map[string]workflow.BinaryRef{"data": xlsxRef}}}}, engine.Request{Binaries: store})
	if err != nil {
		t.Fatalf("xlsx extract = %v", err)
	}
	if len(xlsxOut[0]) != 1 || xlsxOut[0][0].JSON["name"] != "Ada" {
		t.Fatalf("xlsx rows = %#v", xlsxOut[0])
	}

	binaryOut, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "binaryToProperty", "destinationKey": "payload"},
	}, workflow.NodeInput{"main": {{Binary: map[string]workflow.BinaryRef{"data": pdfishRef}}}}, engine.Request{Binaries: store})
	if err != nil {
		t.Fatalf("binaryToProperty extract = %v", err)
	}
	payload, _ := binaryOut[0][0].JSON["payload"].(map[string]any)
	if payload == nil || payload["dataBase64"] != "cmF3IGJ5dGVz" {
		t.Fatalf("binaryToProperty = %#v", binaryOut[0][0].JSON["payload"])
	}
}

// writeXLSXFixture builds a minimal two-row workbook the way every producer
// this node has to read lays one out: a zip holding a shared string table and
// a first worksheet.
func writeXLSXFixture(buffer *bytes.Buffer) error {
	archive := zip.NewWriter(buffer)
	write := func(name, body string) error {
		entry, err := archive.Create(name)
		if err != nil {
			return err
		}
		_, err = entry.Write([]byte(body))
		return err
	}
	if err := write("[Content_Types].xml", `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`); err != nil {
		return err
	}
	if err := write("xl/sharedStrings.xml", `<?xml version="1.0"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><si><t>name</t></si><si><t>role</t></si><si><t>Ada</t></si><si><t>engineer</t></si></sst>`); err != nil {
		return err
	}
	if err := write("xl/worksheets/sheet1.xml", `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`+
		`<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>`+
		`<row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2" t="s"><v>3</v></c></row>`+
		`</sheetData></worksheet>`); err != nil {
		return err
	}
	return archive.Close()
}

// A file past the limit was cut there, and the rest was missing without a word.
func TestExtractFromFileRefusesAFilePastItsLimit(t *testing.T) {
	t.Parallel()

	const limit = 32 << 20
	files, err := binary.NewFileStore(t.TempDir(), 2*limit)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	store := binary.For(files, "tenant-a", "exec-1")
	read := func(size int) (workflow.NodeOutput, error) {
		ref, err := store.Put("log.txt", "text/plain", bytes.NewReader(bytes.Repeat([]byte("x"), size)))
		if err != nil {
			t.Fatalf("Put() error = %v", err)
		}
		return engine.ExecutorFunc(nodes.ExecuteExtractFromFileForTest).Execute(context.Background(), workflow.IRNode{
			ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"operation": "text"},
		}, workflow.NodeInput{"main": {{Binary: map[string]workflow.BinaryRef{"data": ref}}}}, engine.Request{Binaries: store})
	}
	output, err := read(limit)
	if err != nil {
		t.Fatalf("a file of exactly the limit: %v", err)
	}
	if text, _ := output[0][0].JSON["text"].(string); len(text) != limit {
		t.Errorf("a file of exactly the limit gave %d bytes, want %d", len(text), limit)
	}
	if _, err := read(limit + 1); err == nil || !strings.Contains(err.Error(), "larger than 32 MiB") {
		t.Errorf("a file past the limit: error = %v, want it refused with the limit", err)
	}
}

// Runs whose files do not fit beside each other take turns: none holds a part of what it
// reads while it waits for one that does the same.
func TestExtractFromFileTakesTurnsForMemory(t *testing.T) {
	const room = 24 << 20
	files, err := binary.NewFileStore(t.TempDir(), 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	store := binary.For(files, "tenant-1", "exec-1")
	put := func(mediaType string, contents []byte) workflow.BinaryRef {
		file, err := store.Put("a", mediaType, bytes.NewReader(contents))
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	rows := func(count int, row func(index int) string) string {
		var text strings.Builder
		for index := range count {
			text.WriteString(row(index))
		}
		return text.String()
	}
	xlsx := func(parts map[string]string) []byte {
		var packed bytes.Buffer
		archive := zip.NewWriter(&packed)
		for name, contents := range parts {
			part, err := archive.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = part.Write([]byte(contents))
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		return packed.Bytes()
	}
	pages := func(lines int) workflow.BinaryRef {
		return put("application/pdf", nodes.PackedPDF("BT /F 1 Tf "+strings.Repeat("(this is a line of much text) Tj ", lines)))
	}
	slides := pages(100_000)
	for name, test := range map[string]struct {
		operation string
		file      workflow.BinaryRef
		items     int
		first     *workflow.BinaryRef // a file that the step reads before
	}{
		"text": {"text", put("text/plain", bytes.Repeat([]byte("hello "), 14<<20/6)), 1, nil},
		"CSV":  {"csv", put("text/csv", []byte("a,b\n"+rows(20000, func(index int) string { return fmt.Sprintf("%d,x\n", index) }))), 20000, nil},
		"XLSX": {"xlsx", put("", xlsx(map[string]string{"xl/worksheets/sheet1.xml": "<worksheet><sheetData><row><c><v>1</v></c><c><v>2</v></c></row>" +
			rows(16000, func(index int) string { return fmt.Sprintf("<row><c><v>%d</v></c><c><v>5</v></c></row>", index) }) + "</sheetData></worksheet>"})), 16000, nil},
		"two PDFs": {"pdf", pages(150_000), 2, &slides},
	} {
		t.Run(name, func(t *testing.T) {
			pool, done := runmemory.New(room, false), make(chan error)
			const runs = 8
			items := []workflow.Item{{Binary: map[string]workflow.BinaryRef{"data": test.file}}}
			if test.first != nil {
				items = append([]workflow.Item{{Binary: map[string]workflow.BinaryRef{"data": *test.first}}}, items...)
			}
			for range runs {
				go func() {
					account := pool.Account()
					defer account.Close()
					ctx, _ := runmemory.Begin(t.Context(), account)
					out, err := nodes.ExecuteExtractFromFileForTest(ctx, workflow.IRNode{Name: "Extract", Parameters: map[string]any{"operation": test.operation}},
						workflow.NodeInput{"main": items}, engine.Request{Binaries: store})
					if err == nil && len(out[0]) != test.items {
						err = fmt.Errorf("%d items, want %d", len(out[0]), test.items)
					}
					done <- err
				}()
			}
			for range runs {
				if err := <-done; err != nil {
					t.Error(err)
				}
			}
		})
	}
}
