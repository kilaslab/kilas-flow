package nodes

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

const docxDeclared = `xmlns:w="` + docxNS + `" xmlns:mc="` + docxCompatNS + `" xmlns:m="` + docxMathNS + `" xmlns:wps="urn:shape" xmlns:v="urn:vml"`

func docxPart(element, body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><w:` + element + ` ` + docxDeclared + `>` + body + `</w:` + element + `>`
}

func docxFile(body string) []byte {
	return workbook(map[string]string{"word/document.xml": docxPart("document", "<w:body>"+body+"</w:body>")})
}

func docxParagraphOf(text string) string { return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>` }

func docxCells(cells ...string) string {
	row := "<w:tr>"
	for _, cell := range cells {
		row += "<w:tc><w:tcPr/>" + cell + "</w:tc>"
	}
	return row + "</w:tr>"
}

func TestAWordDocumentIsReadInItsOrder(t *testing.T) {
	t.Parallel()
	p := docxParagraphOf
	item := func(text string) string {
		return `<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="3"/></w:numPr></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	run := func(text string) string { return `<w:r><w:t xml:space="preserve">` + text + `</w:t></w:r>` }
	sym := func(font, code string) string {
		return `<w:r><w:sym w:font="` + font + `" w:char="` + code + `"/></w:r>`
	}
	control := func(state, content string) string {
		return `<w:sdt><w:sdtPr><w:id w:val="1"/><w14:checkbox xmlns:w14="` + docxWord14NS + `">` + state +
			`<w14:checkedState w14:val="2612" w14:font="MS Gothic"/></w14:checkbox></w:sdtPr><w:sdtContent>` + content + `</w:sdtContent></w:sdt>`
	}
	field := func(state string) string {
		return `<w:r><w:fldChar w:fldCharType="begin"><w:ffData><w:name w:val="c"/><w:enabled/><w:checkBox>` + state + `</w:checkBox></w:ffData></w:fldChar></w:r>` +
			`<w:r><w:instrText> FORMCHECKBOX </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	}
	for name, test := range map[string]struct{ body, want string }{
		"headings and paragraphs": {
			`<w:p><w:pPr><w:pStyle w:val="Heading1"/><w:tabs><w:tab w:val="left" w:pos="1"/></w:tabs></w:pPr><w:r><w:t>Jam</w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve"> buka</w:t></w:r></w:p>` +
				`<w:p/>` + p("Senin &amp; Selasa") + `<w:sectPr/>`,
			"Jam buka\n\nSenin & Selasa"},
		"tabs, breaks and hyphens": {
			`<w:p><w:r><w:t>Kopi</w:t><w:tab/><w:t>20.000</w:t><w:br/><w:t>Teh</w:t><w:noBreakHyphen/><w:t>manis</w:t><w:softHyphen/></w:r></w:p>`,
			"Kopi\t20.000\nTeh-manis"},
		"lists": {p("Menu") + item("Kopi") + item("Teh") + p("Selesai"), "Menu\n\nKopi\nTeh\n\nSelesai"},
		"a table": {
			p("Harga") + "<w:tbl><w:tblPr/>" + docxCells(p("Menu"), p("Kecil"), p("Besar")) + docxCells(p("Kopi"), "<w:p/>", p("25")) +
				docxCells("<w:p/>", "<w:p/>", "<w:p/>") + docxCells("<w:p/>", p("x")+p("y"), "<w:p/>") + "</w:tbl>" + p("Habis"),
			"Harga\n\nMenu\tKecil\tBesar\nKopi\t\t25\n\tx\ny\n\nHabis"},
		"a table in a table": {
			"<w:tbl>" + docxCells(p("a"), "<w:tbl>"+docxCells(p("b"), p("c"))+docxCells(p("d"), p("e"))+"</w:tbl><w:p/>", p("f")) + "</w:tbl>",
			"a\tb\tc\nd\te\tf"},
		"tracked changes": {
			`<w:p><w:r><w:t>Bayar </w:t></w:r><w:del w:id="1"><w:r><w:delText>tunai</w:delText><w:tab/><w:t>lama</w:t></w:r></w:del><w:ins w:id="2"><w:r><w:t>QRIS</w:t></w:r></w:ins></w:p>` +
				`<w:p><w:moveFrom w:id="3"><w:r><w:t>pindah</w:t></w:r></w:moveFrom></w:p><w:p><w:moveTo w:id="4"><w:r><w:t>pindah</w:t></w:r></w:moveTo></w:p>` +
				`<w:p><w:pPr><w:rPr><w:del w:id="5"/></w:rPr><w:pPrChange w:id="6"><w:pPr><w:numPr><w:numId w:val="1"/></w:numPr></w:pPr></w:pPrChange></w:pPr><w:r><w:t>satu </w:t></w:r></w:p>` + p("baris"),
			"Bayar QRIS\n\npindah\n\nsatu baris"},
		"fields, links and controls": {
			`<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText>INCLUDETEXT "http://example.test/x"</w:instrText></w:r><w:hyperlink w:anchor="a"><w:r><w:t>Situs</w:t></w:r></w:hyperlink></w:p>` +
				`<w:sdt><w:sdtPr><w:alias w:val="x"/></w:sdtPr><w:sdtContent>` + p("Isi") + `</w:sdtContent></w:sdt><w:altChunk w:id="r1"/>`,
			"Situs\n\nIsi"},
		"a text box once": {
			`<w:p><w:r><w:t>Luar</w:t><mc:AlternateContent><mc:Choice Requires="wps"><w:drawing><wps:txbx><w:txbxContent>` + p("Kotak") + `</w:txbxContent></wps:txbx></w:drawing></mc:Choice>` +
				`<mc:Fallback><w:pict><v:textbox><w:txbxContent>` + p("Kotak") + `</w:txbxContent></v:textbox></w:pict></mc:Fallback></mc:AlternateContent></w:r></w:p>`,
			"Kotak\n\nLuar"},
		"a formula": {`<w:p><m:oMath><m:r><m:t>x=2</m:t></m:r></m:oMath></w:p>`, "x=2"},
		"symbols": {
			`<w:p>` + sym("Wingdings", "F0FE") + run(" Setuju ") + sym("Wingdings", "F0A8") + run(" Menolak ") + sym("wingdings", "f0fd") + run(" Batal") + `</w:p>` +
				`<w:p>` + sym("Wingdings 2", "F052") + sym("Wingdings 2", "00A3") + sym("Wingdings 2", "F050") + sym("Wingdings", "F0FC") + sym("Wingdings", "F0E0") + sym("Wingdings", "F084") + sym("Wingdings 2", "F07E") + `</w:p>` +
				`<w:p>` + run("Sudut ") + sym("Symbol", "F061") + run(" = 5") + sym("Symbol", "F0B0") + sym("Symbol", "F0B3") + sym("Symbol", "F0E5") + sym("Symbol", "F057") + sym("Symbol", "F022") + sym("Symbol", "F0B7") + `</w:p>` +
				`<w:p>` + sym("Segoe UI Symbol", "2611") + sym("Arial", "0041") + sym("Webdings", "F061") + sym("Wingdings", "F0FF") + sym("Symbol", "F0FF") + sym("Custom", "F041") + sym("Arial", "E000") + sym("Arial", "x") + sym("Arial", "0007") + `</w:p>` +
				`<w:p><w:r><mc:AlternateContent><mc:Choice Requires="w16se"><w16se:symEx xmlns:w16se="` + docxSymbolNS + `" w16se:font="Segoe UI Emoji" w16se:char="1F60A"/></mc:Choice><mc:Fallback><w:t>😊</w:t></mc:Fallback></mc:AlternateContent></w:r></w:p>`,
			"☑ Setuju ☐ Menolak ☒ Batal\n\n☑☐✓✓→④❿\n\nSudut α = 5°≥∑Ω∀•\n\n☑A□□□□□□□\n\n😊"},
		"checkboxes": {
			`<w:p>` + control(`<w14:checked w14:val="1"/>`, run("☒")) + run(" a ") + control(`<w14:checked w14:val="1"/>`, `<w:r/>`) + run(" b ") + control(`<w14:checked w14:val="0"/>`, "") + run(" c ") +
				control("", sym("Wingdings 2", "F0A3")) + run(" d") + control(`<w14:checked/>`, `<w:del>`+run("☒")+`</w:del>`) + `</w:p>` +
				control(`<w14:checked w14:val="true"/>`, `<w:p/>`) +
				`<w:tbl><w:tr>` + control(`<w14:checked w14:val="0"/>`, `<w:tc><w:p/></w:tc>`) + `<w:tc>` + p("e") + `</w:tc></w:tr></w:tbl>`,
			"☒ a ☑ b ☐ c ☐ d\n\n☑\n\n☐\te"},
		"checkboxes of an old form": {
			`<w:p>` + field(`<w:default w:val="0"/><w:checked/>`) + run(" a ") + field(`<w:default w:val="1"/>`) + run(" b ") + field(`<w:default w:val="1"/><w:checked w:val="0"/>`) + run(" c ") + field(`<w:sizeAuto/>`) + `</w:p>`,
			"☑ a ☑ b ☐ c ☐"},
		"nothing": {`<w:p/>`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := extractBytes(&stepMemory{ctx: t.Context()}, ExtractOperationDOCX, docxFile(test.body), "", 0, extraction{})
			if err != nil || got != test.want {
				t.Errorf("read %q, %v, want %q", got, err, test.want)
			}
		})
	}
}

func TestAWordDocumentEndsWithTheNotesItMentions(t *testing.T) {
	t.Parallel()
	note := func(kind, id, body string) string {
		return `<w:` + kind + ` w:id="` + id + `">` + body + `</w:` + kind + `>`
	}
	file := workbook(map[string]string{
		"word/document2.xml": docxPart("document", `<w:body><w:p><w:r><w:t>Cuti</w:t><w:footnoteReference w:id="2"/><w:t> dan izin</w:t><w:endnoteReference w:id="2"/>`+
			`<w:t>, lagi</w:t><w:footnoteReference w:id="2"/></w:r><w:del w:id="9"><w:r><w:footnoteReference w:id="3"/></w:r></w:del></w:p></w:body>`),
		"word/footnotes.xml": docxPart("footnotes", note("footnote", "-1", `<w:p><w:r><w:separator/></w:r></w:p>`)+
			note("footnote", "2", `<w:p><w:r><w:footnoteRef/></w:r><w:r><w:t xml:space="preserve"> 12 hari</w:t></w:r></w:p>`+docxParagraphOf("per tahun"))+note("footnote", "3", docxParagraphOf("dihapus"))),
		"word/endnotes.xml": docxPart("endnotes", note("endnote", "2", docxParagraphOf("UU 13"))),
	})
	got, err := readDOCXText(&stepMemory{ctx: t.Context()}, file)
	if want := "Cuti[1] dan izin[2], lagi[1]\n\n[1] 12 hari\n\nper tahun\n\n[2] UU 13"; err != nil || got != want {
		t.Errorf("read %q, %v, want %q", got, err, want)
	}
}

func TestAFileThatIsNoDocxIsRefusedByName(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		file []byte
		want string
	}{
		"an old .doc":     {[]byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1 old"), "save it as .docx"},
		"a workbook":      {workbook(map[string]string{"xl/workbook.xml": "<a/>"}), "not a Word document"},
		"no zip":          {[]byte("hello"), "not a valid Word document"},
		"broken contents": {docxFile("<w:p>"), "not readable"},
	} {
		if _, err := readDOCXText(&stepMemory{ctx: context.Background()}, test.file); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q", name, err, test.want)
		}
	}
}

// A small file that unpacks to much is refused before it takes the room, and elements
// deep inside of each other take no more time than others.
func TestAWordDocumentAsksForWhatItUnpacksTo(t *testing.T) {
	const room = 48
	many := strings.Repeat
	for name, file := range map[string][]byte{
		"a long text":          docxFile(docxParagraphOf(many("a", 30<<20))),
		"many line breaks":     docxFile("<w:p><w:r>" + many("<w:br/>", 8<<20) + "</w:r></w:p>"),
		"elements in elements": docxFile(many("<w:p>", 3<<20)),
		"more than one part":   docxFile(many(" ", 129<<20)),
	} {
		account := runmemory.New(room<<20, false).Account()
		ctx, step := runmemory.Begin(t.Context(), account)
		most := highestHeap(t)
		_, err := readDOCXText(&stepMemory{ctx: ctx}, file)
		if took := most(); took > 4*room {
			t.Errorf("%s: took %d MB with room for %d", name, took, room)
		}
		if err == nil || !runmemory.Refused(err) && !strings.Contains(err.Error(), "unpacks to more than 128 MiB") {
			t.Errorf("%s: a file of %d KB ended with %v", name, len(file)>>10, err)
		}
		step.End()
		account.Close()
	}

	const deep = 20_000
	nested := many("<w:tbl><w:tr><w:tc>", deep) + docxParagraphOf(many("a", 1<<20)) + many("</w:tc></w:tr></w:tbl>", deep) +
		many(`<w:p><w:pPr><w:rPr><w:del/></w:rPr></w:pPr><w:r><w:t>abcd</w:t></w:r></w:p>`, 100_000) + docxParagraphOf("end")
	began := time.Now()
	text, err := readDOCXText(&stepMemory{ctx: t.Context()}, docxFile(nested))
	if want := 1<<20 + len("\n\n") + 400_000 + len("end"); err != nil || len(text) != want {
		t.Errorf("read %d letters, %v, want %d", len(text), err, want)
	}
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("took %s", took)
	}
}

// What is read of the file is given back, but for its text.
func TestExtractKeepsOnlyTheTextOfAWordDocument(t *testing.T) {
	account := runmemory.New(256<<20, false).Account()
	defer account.Close()
	ctx, step := runmemory.Begin(t.Context(), account)
	defer step.End()
	text, asked, err := extractText(ctx, docxFile(strings.Repeat(docxParagraphOf("a line"), 100_000)), readDocumentText, itself)
	if err != nil {
		t.Fatal(err)
	}
	if held := account.Data(); held != asked || asked != int64(len(text)) {
		t.Errorf("holds %d of %d asked for %d letters", held, asked, len(text))
	}
}

func TestDetectPerFileNamesTheOperationForAWordDocument(t *testing.T) {
	t.Parallel()
	for _, file := range [][2]string{{"a.docx", ""}, {"a", docxMediaType}} {
		if _, _, err := detectSpreadsheetFormat(file[0], file[1]); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", "Extract from Word document")) {
			t.Errorf("%v: error = %v, want the operation named", file, err)
		}
	}
}

func TestTheTablesOfSymbolsAreWhole(t *testing.T) {
	t.Parallel()
	if len(symbolFont) != 0x60 || len(symbolFontUpper) != 0x60 {
		t.Fatalf("the Symbol font has %d and %d characters, want 96 each", len(symbolFont), len(symbolFontUpper))
	}
	// One of each row, by the font's own table.
	for code, want := range map[string]string{
		"2D": "−", "3D": "=", "40": "≅", "53": "Σ", "5C": "∴", "6D": "μ", "70": "π", "7E": "∼", "A5": "∞", "AE": "→",
		"B1": "±", "B9": "≠", "C5": "⊕", "CE": "∈", "D6": "√", "DE": "⇒", "E0": "◊", "F2": "∫",
	} {
		if got := docxSymbol("Symbol", "F0"+code); got != want {
			t.Errorf("Symbol %s = %s, want %s", code, got, want)
		}
	}
	for code := range 0x10000 {
		for _, font := range []string{"Symbol", "Wingdings", "Wingdings 2", "Webdings", "Arial", ""} {
			if got := docxSymbol(font, fmt.Sprintf("%04X", code)); got == "" || got == "\uFFFD" && code != 0xFFFD {
				t.Fatalf("%s %04X = %q", font, code, got)
			}
		}
	}
}
