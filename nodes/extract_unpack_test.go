package nodes

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

func workbook(parts map[string]string) []byte {
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for name, content := range parts {
		part, _ := archive.Create(name)
		_, _ = part.Write([]byte(content))
	}
	_ = archive.Close()
	return out.Bytes()
}

func ods(table string) []byte {
	return workbook(map[string]string{"content.xml": `<office:document-content xmlns:office="` + odsOfficeNS +
		`" xmlns:table="` + odsTableNS + `" xmlns:text="` + odsTextNS + `"><table:table>` + table + `</table:table></office:document-content>`})
}

// PackedPDF is a PDF of one page with the given contents, which take little room in it.
func PackedPDF(contents string) []byte {
	var packed, out bytes.Buffer
	into := zlib.NewWriter(&packed)
	_, _ = into.Write([]byte(contents))
	_ = into.Close()
	out.WriteString("%PDF-1.4\n")
	var at []int
	for number, object := range []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /F 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", packed.Len(), packed.String()),
		"<< /Type /Font /Encoding /WinAnsiEncoding >>",
	} {
		at = append(at, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", number+1, object)
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(at)+1)
	for _, offset := range at {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(at)+1, start)
	return out.Bytes()
}

// A small file that unpacks to much asks the run for the memory before it takes it.
func TestExtractAsksForWhatAFileUnpacksTo(t *testing.T) {
	const room = 48
	many := strings.Repeat
	sheet := func(rows string) string { return "<worksheet><sheetData>" + rows + "</sheetData></worksheet>" }
	parts := map[string]string{}
	for number := range 60_000 {
		parts[fmt.Sprintf("part-%d-%s", number, many("a", 200))] = ""
	}
	cell := `<table:table-row><table:table-cell office:value-type="string"><text:p>`
	end := `</text:p></table:table-cell></table:table-row>`
	for name, tried := range map[string]struct {
		operation string
		file      []byte
	}{
		"text of a PDF":             {ExtractOperationPDF, PackedPDF("BT /F 1 Tf " + many("(this is a line of much text) Tj ", 1_200_000))},
		"shared strings":            {ExtractOperationXLSX, workbook(map[string]string{"xl/sharedStrings.xml": "<sst>" + many("<si/>", 4<<20) + "</sst>", "xl/worksheets/sheet1.xml": sheet("<row><c><v>1</v></c></row>")})},
		"a long row":                {ExtractOperationXLSX, workbook(map[string]string{"xl/worksheets/sheet1.xml": sheet("<row>" + many("<c/>", 3<<20) + "</row>")})},
		"elements in elements":      {ExtractOperationXLSX, workbook(map[string]string{"xl/worksheets/sheet1.xml": many("<a>", 4<<20)})},
		"attributes":                {ExtractOperationXLSX, workbook(map[string]string{"xl/worksheets/sheet1.xml": "<a " + many(`a="" `, 4<<20) + "/>"})},
		"a long text":               {ExtractOperationXLSX, workbook(map[string]string{"xl/worksheets/sheet1.xml": sheet("<row><c><v>" + many("a", 30<<20) + "</v></c></row>")})},
		"many parts":                {ExtractOperationXLSX, workbook(parts)},
		"many parts of an ODS file": {ExtractOperationODS, workbook(parts)},
		"spaces in an ODS file":     {ExtractOperationODS, ods(cell + many(`<text:s text:c="1024"/>`, 200_000) + end)},
		"paragraphs in an ODS cell": {ExtractOperationODS, ods(cell + many(`</text:p><text:p>`, 1<<20) + end)},
		"cells of an ODS file":      {ExtractOperationODS, ods(`<table:table-row><table:table-cell table:number-columns-repeated="4000000" office:value-type="string"><text:p>a` + end)},
		"a long row of a CSV file":  {ExtractOperationCSV, []byte(many(",", 4<<20))},
	} {
		t.Run(name, func(t *testing.T) {
			account := runmemory.New(room<<20, false).Account()
			defer account.Close()
			ctx, step := runmemory.Begin(t.Context(), account)
			defer step.End()
			most := highestHeap(t)
			_, err := extractBytes(&stepMemory{ctx: ctx}, tried.operation, tried.file, "", 0, extraction{})
			if took := most(); took > 4*room {
				t.Errorf("took %d MB with room for %d", took, room)
			}
			if !runmemory.Refused(err) {
				t.Errorf("a file of %d KB ended with %v, not with a refusal", len(tried.file)>>10, err)
			}
		})
	}
}

// highestHeap tells how many megabytes the heap grew at the most until it is called.
func highestHeap(t *testing.T) func() int64 {
	t.Helper()
	read := func() int64 {
		var now runtime.MemStats
		runtime.ReadMemStats(&now)
		return int64(now.HeapAlloc)
	}
	runtime.GC()
	before, done, most := read(), make(chan struct{}), make(chan int64)
	go func() {
		var highest int64
		for {
			highest = max(highest, read())
			select {
			case <-done:
				most <- highest
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	return func() int64 {
		close(done)
		return (<-most - before) >> 20
	}
}

// What is read of a PDF is given back, but for its text.
func TestExtractKeepsOnlyTheTextOfAPDF(t *testing.T) {
	account := runmemory.New(256<<20, false).Account()
	defer account.Close()
	ctx, step := runmemory.Begin(t.Context(), account)
	defer step.End()
	text, asked, err := extractPDFText(ctx, PackedPDF("BT /F 1 Tf "+strings.Repeat("(this is a line of much text) Tj ", 300_000)), itself)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Repeat("this is a line of much text", 300_000); text != want {
		t.Errorf("read %d letters, not %d", len(text), len(want))
	}
	if held := account.Data(); held != asked || asked != int64(len(text)) {
		t.Errorf("holds %d of %d asked for %d letters", held, asked, len(text))
	}
}

func TestExtractNamesAPDFThatUnpacksToTooMuch(t *testing.T) {
	line := "(" + strings.Repeat("a", 32<<10) + ") Tj "
	_, _, err := extractPDFText(t.Context(), PackedPDF("BT /F 1 Tf "+strings.Repeat(line, 5000)), itself)
	if err == nil || !strings.HasPrefix(err.Error(), "the PDF unpacks to more text than") {
		t.Errorf("ended with %v", err)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, _, err := extractPDFText(ctx, PackedPDF("BT /F 1 Tf "+strings.Repeat(line, 500)), itself); !errors.Is(err, context.Canceled) {
		t.Errorf("ended with %v", err)
	}
}

// Runs that read a PDF at the same time wait for each other, and none is refused.
func TestExtractWaitsForOthersThatReadAPDF(t *testing.T) {
	const letters = 27 * 200_000
	file := PackedPDF("BT /F 1 Tf " + strings.Repeat("(this is a line of much text) Tj ", letters/27))
	pool := runmemory.New(20<<20, false) // Room for one, and not for two.
	var runs sync.WaitGroup
	for range 6 {
		runs.Go(func() {
			account := pool.Account()
			defer account.Close()
			ctx, step := runmemory.Begin(t.Context(), account)
			defer step.End()
			if text, _, err := extractPDFText(ctx, file, itself); err != nil || len(text) != letters {
				t.Errorf("read %d letters: %v", len(text), err)
			}
		})
	}
	runs.Wait()
}

func itself(letters int64) int64 { return letters }
