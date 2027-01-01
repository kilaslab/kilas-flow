package nodes

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// ExtractOperationDOCX reads the text of a Word document (.docx).
const ExtractOperationDOCX = "docx"

const docxMediaType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

// docxMediaTypes are those of a document, a template, and the two with macros, which
// are never read. Programs also give the old type to a new file.
var docxMediaTypes = map[string]bool{
	docxMediaType: true,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.template": true,
	"application/vnd.ms-word.document.macroenabled.12":                        true,
	"application/vnd.ms-word.template.macroenabled.12":                        true,
	"application/msword": true,
}

var docxExtensions = map[string]bool{".docx": true, ".docm": true, ".dotx": true, ".dotm": true, ".doc": true, ".dot": true}

// isWordFile tells a Word document by its media type, or by its name and its contents
// where the type says nothing.
func isWordFile(mediaType, name string, payload []byte) bool {
	switch mediaType {
	case "", "application/octet-stream", "application/zip", "application/x-zip-compressed":
		return docxExtensions[path.Ext(name)] ||
			bytes.HasPrefix(payload, []byte("PK\x03\x04")) && bytes.Contains(payload, []byte("word/document"))
	}
	return docxMediaTypes[mediaType]
}

const (
	docxNS       = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	docxStrictNS = "http://purl.oclc.org/ooxml/wordprocessingml/main"
	docxMathNS   = "http://schemas.openxmlformats.org/officeDocument/2006/math"
	docxCompatNS = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	docxWord14NS = "http://schemas.microsoft.com/office/word/2010/wordml"
	docxSymbolNS = "http://schemas.microsoft.com/office/word/2015/wordml/symex"

	// docxTextBytes is what a letter takes: in its paragraph, and in the text that grows.
	docxTextBytes = 3
)

// docxMainPart is where the text is. Word on the web numbers it.
var docxMainPart = regexp.MustCompile(`^word/document\d*\.xml$`)

// readDOCXText is the text of a Word document in reading order: paragraphs with an empty
// line between them, the entries of a list and the rows of a table each on a line of their
// own, and a tab between the cells of a row. Footnotes and endnotes are numbered and come
// last. What a tracked change deleted is left out, as are headers, footers and comments.
// Only the parts with that text are opened, so no macro and no linked file is.
func readDOCXText(memory *stepMemory, payload []byte) (string, error) {
	if bytes.HasPrefix(payload, []byte("\xd0\xcf\x11\xe0")) || bytes.HasPrefix(payload, []byte("{\\rtf")) {
		// A password puts a .docx into the container that a .doc is.
		return "", fmt.Errorf("the file is an older Word document (.doc), or it has a password: open it in Word and save it as .docx, without a password")
	}
	archive, err := openZip(memory, payload)
	if err != nil {
		return "", fmt.Errorf("the file is not a valid Word document (.docx): %w", err)
	}
	var main *zip.File
	for _, file := range archive.File {
		if docxMainPart.MatchString(file.Name) {
			main = file
			break
		}
	}
	if main == nil {
		return "", fmt.Errorf("the file is not a Word document (.docx): it has no word/document.xml")
	}
	reader := &docxReader{pieces: inPieces{memory: memory}}
	if err := reader.read(main); err != nil {
		return "", err
	}
	text := &reader.out
	if reader.embeds && text.Len() == 0 {
		return "", fmt.Errorf("the file's text is in a part that the program that made it embedded (altChunk), and only Word can read that: open the file in Word, save it again, and use that copy")
	}
	if reader.embeds && memory.warn != nil {
		memory.warn("A part of a Word document is not in its text: the program that made the file embedded it (altChunk). Open the file in Word, save it again, and use that copy.")
	}
	for _, kind := range []struct{ element, part string }{{"footnote", "word/footnotes.xml"}, {"endnote", "word/endnotes.xml"}} {
		part, found := findZipFile(archive, kind.part)
		if !found || !reader.cites(kind.element) {
			continue
		}
		notes := &docxReader{pieces: inPieces{memory: memory}, noteElement: kind.element, noteTexts: map[string]string{}}
		if err := notes.read(part); err != nil {
			return "", err
		}
		for index, note := range reader.notes {
			if written := notes.noteTexts[note.id]; note.kind == kind.element && written != "" {
				if err := reader.pieces.take(docxTextBytes * int64(len(written))); err != nil {
					return "", err
				}
				if text.Len() > 0 {
					text.WriteString("\n\n")
				}
				fmt.Fprintf(text, "[%d] %s", index+1, written)
			}
		}
	}
	return text.String(), nil
}

// docxReader writes the text of one part as it reads its elements. Nothing is copied from
// a table into the one around it, so that tables in tables take no more time than others.
type docxReader struct {
	pieces inPieces
	out    strings.Builder

	paragraphs []*docxParagraph // the open ones: a text box is a paragraph inside of one
	rows       []docxRow        // the open ones, of a table and those around it
	// gap and tabs go before the next text: what parts it from the last, and a tab for
	// each cell since.
	gap  string
	tabs int
	// carried is a paragraph whose end a tracked change deleted: the next goes on with it.
	carried  *docxParagraph
	lastList bool

	skipped    int // depth inside an element that is left out
	properties int // depth inside the properties of a paragraph
	inText     bool

	// embeds is set where a part of the text is a whole file of its own, mostly HTML, that
	// Word takes in when it opens the document.
	embeds bool
	// box is the state of a checkbox control for as long as nothing in it shows it.
	box string
	// field is set inside of a checkbox of an old form, and ticked is its state.
	field, ticked bool

	notes  []docxNote // in the order of their first mention
	number map[docxNote]int

	// For a part with notes: each is kept by its id, and not in out.
	noteElement, noteID string
	noteTexts           map[string]string
}

type docxParagraph struct {
	text             strings.Builder
	list, endDeleted bool
}

// docxRow is an open row: what was there when it began, and when its cell did.
type docxRow struct {
	gap               string
	tabs, start, cell int
	cells             int
}

type docxNote struct{ kind, id string }

func (reader *docxReader) cites(kind string) bool {
	for _, note := range reader.notes {
		if note.kind == kind {
			return true
		}
	}
	return false
}

func (reader *docxReader) read(part *zip.File) error {
	data, err := readZipFile(reader.pieces.memory, part)
	if err != nil {
		return err
	}
	decoder := newPartReader(reader.pieces.memory, data)
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("the document's text is not readable: %w", err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			err = reader.start(element)
		case xml.EndElement:
			err = reader.end(element.Name)
		case xml.CharData:
			if reader.inText && reader.skipped == 0 {
				err = reader.write(string(element))
			}
		}
		if err != nil {
			return err
		}
	}
	reader.emitCarried()
	return nil
}

func docxAttribute(element xml.StartElement, local string) string {
	return odsAttribute(element, "", local)
}

func (reader *docxReader) start(element xml.StartElement) error {
	name := element.Name
	switch {
	case reader.skipped > 0:
		reader.skipped++
		return nil
	case name.Space == docxCompatNS && name.Local == "Fallback":
		// The same once more, for programs that do not know the first.
		reader.skipped++
		return nil
	case name.Space == docxMathNS && name.Local == "t":
		reader.inText = true
		return nil
	case name.Space == docxSymbolNS && name.Local == "symEx":
		return reader.write(docxSymbol(docxAttribute(element, "font"), docxAttribute(element, "char")))
	case name.Space == docxWord14NS:
		switch name.Local {
		case "checkbox":
			reader.box = boxEmpty
		case "checked":
			if reader.box != "" && !docxOff(docxAttribute(element, "val")) {
				reader.box = boxTicked
			}
		}
		return nil
	case name.Space != docxNS && name.Space != docxStrictNS:
		return nil
	}
	current := len(reader.paragraphs) - 1
	if reader.properties > 0 {
		reader.properties++
		switch name.Local {
		case "pPrChange", "rPrChange":
			// As it was before a tracked change.
			reader.properties--
			reader.skipped++
		case "pStyle":
			if strings.HasPrefix(docxAttribute(element, "val"), "List") {
				reader.paragraphs[current].list = true
			}
		case "numId":
			reader.paragraphs[current].list = docxAttribute(element, "val") != "0"
		case "del", "moveFrom":
			reader.paragraphs[current].endDeleted = true
		}
		return nil
	}
	switch name.Local {
	case "del", "moveFrom", "rt":
		// rt is how the characters beside it are read aloud.
		reader.skipped++
		reader.box = ""
	case "p":
		paragraph := reader.carried
		if reader.carried = nil; paragraph == nil {
			paragraph = &docxParagraph{}
		}
		paragraph.endDeleted = false
		reader.paragraphs = append(reader.paragraphs, paragraph)
	case "pPr":
		if current >= 0 {
			reader.properties++
		}
	case "t":
		reader.inText = true
	case "tab", "ptab":
		return reader.write("\t")
	case "br", "cr":
		return reader.write("\n")
	case "altChunk":
		reader.embeds = true
	case "sym":
		return reader.write(docxSymbol(docxAttribute(element, "font"), docxAttribute(element, "char")))
	case "checkBox":
		reader.field, reader.ticked = true, false
	case "default", "checked":
		// checked comes second, and is there where somebody answered.
		if reader.field {
			reader.ticked = !docxOff(docxAttribute(element, "val"))
		}
	case "noBreakHyphen":
		return reader.write("-")
	case "footnoteReference", "endnoteReference":
		return reader.cite(docxNote{strings.TrimSuffix(name.Local, "Reference"), docxAttribute(element, "id")})
	case "tr":
		reader.emitCarried()
		reader.rows = append(reader.rows, docxRow{gap: reader.gap, tabs: reader.tabs, start: reader.out.Len()})
	case "tc":
		if len(reader.rows) > 0 {
			row := &reader.rows[len(reader.rows)-1]
			if row.cells > 0 {
				reader.tabs++
			}
			row.cells++
			row.cell = reader.out.Len()
		}
	case reader.noteElement:
		reader.noteID = docxAttribute(element, "id")
		return reader.pieces.take(4 * sharedStringBytes)
	}
	return nil
}

func (reader *docxReader) end(name xml.Name) error {
	if reader.skipped > 0 {
		reader.skipped--
		return nil
	}
	if name.Local == "t" {
		reader.inText = false
		return nil
	}
	if name.Space != docxNS && name.Space != docxStrictNS {
		return nil
	}
	if reader.properties > 0 {
		reader.properties--
		return nil
	}
	switch name.Local {
	case "checkBox":
		reader.field = false
		if reader.ticked {
			return reader.write(boxTicked)
		}
		return reader.write(boxEmpty)
	case "sdt":
		return reader.showBox()
	case "p":
		last := len(reader.paragraphs) - 1
		if last < 0 {
			return nil
		}
		if err := reader.showBox(); err != nil {
			return err
		}
		if paragraph := reader.paragraphs[last]; paragraph.endDeleted {
			reader.carried = paragraph
		} else {
			reader.emit(paragraph)
		}
		reader.paragraphs = reader.paragraphs[:last]
	case "txbxContent":
		reader.emitCarried()
	case "tc":
		reader.emitCarried()
		if len(reader.rows) > 0 && reader.out.Len() > reader.rows[len(reader.rows)-1].cell {
			reader.gap, reader.tabs = "", 0
		}
	case "tr":
		if last := len(reader.rows) - 1; last >= 0 {
			row := reader.rows[last]
			if reader.out.Len() > row.start {
				reader.gap, reader.tabs = "\n", 0
			} else {
				reader.gap, reader.tabs = row.gap, row.tabs
			}
			reader.rows = reader.rows[:last]
		}
	case "tbl":
		if len(reader.rows) == 0 && reader.gap == "\n" {
			reader.gap = "\n\n"
		}
		reader.lastList = false
	case reader.noteElement:
		reader.emitCarried()
		reader.noteTexts[reader.noteID] = strings.TrimSpace(reader.out.String())
		reader.out.Reset()
		reader.gap, reader.tabs = "", 0
	}
	return nil
}

// showBox writes the state of a checkbox control that has no character for it.
func (reader *docxReader) showBox() error {
	if reader.box == "" {
		return nil
	}
	return reader.write(reader.box)
}

// write puts text into the paragraph that is open.
func (reader *docxReader) write(text string) error {
	if strings.TrimSpace(text) != "" {
		reader.box = ""
	}
	if len(reader.paragraphs) == 0 {
		return nil
	}
	if err := reader.pieces.take(docxTextBytes * int64(len(text))); err != nil {
		return err
	}
	reader.paragraphs[len(reader.paragraphs)-1].text.WriteString(text)
	return nil
}

// cite numbers a note where the text mentions it.
func (reader *docxReader) cite(note docxNote) error {
	number, found := reader.number[note]
	if !found {
		if err := reader.pieces.take(4*sharedStringBytes + int64(len(note.id))); err != nil {
			return err
		}
		if reader.number == nil {
			reader.number = map[docxNote]int{}
		}
		reader.notes = append(reader.notes, note)
		number = len(reader.notes)
		reader.number[note] = number
	}
	return reader.write("[" + strconv.Itoa(number) + "]")
}

func (reader *docxReader) emitCarried() {
	if reader.carried != nil {
		reader.emit(reader.carried)
		reader.carried = nil
	}
}

// emit writes a paragraph that is whole. One without text leaves no trace.
func (reader *docxReader) emit(paragraph *docxParagraph) {
	text := paragraph.text.String()
	if strings.TrimSpace(text) == "" {
		return
	}
	gap := reader.gap
	if gap == "\n\n" && paragraph.list && reader.lastList {
		gap = "\n"
	}
	if reader.out.Len() > 0 {
		reader.out.WriteString(gap)
	}
	for ; reader.tabs > 0; reader.tabs-- {
		reader.out.WriteByte('\t')
	}
	reader.out.WriteString(strings.TrimRight(text, " \t\n"))
	reader.gap, reader.lastList = "\n\n", paragraph.list
	if len(reader.rows) > 0 {
		reader.gap = "\n"
	}
}
