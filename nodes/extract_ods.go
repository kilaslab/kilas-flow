package nodes

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ExtractOperationODS reads the first table of an OpenDocument spreadsheet
// (.ods) into one item per row, as XLSX does.
const ExtractOperationODS = "ods"

// odsMaxCells caps the cells one ODS file may expand to. A producer writes a
// run of equal cells or rows once with a repeat count, so a few bytes can
// stand for millions of cells; a file that would expand past this many is
// refused rather than unpacked.
const odsMaxCells = 5_000_000

// extractODSRows reads the first table of an .ods file into the same
// one-item-per-row shape as XLSX: the first row that has a value names the
// columns, every later row that has one becomes a record. A cell's value is
// the one ODS stores for its type (the number for a number, a percentage or
// an amount of money, the ISO date or duration for a date or a time, true or
// false for a boolean), not the text the sheet shows, so a formatted
// "1.234,50 €" comes out as 1234.5, as XLSX's raw cell values do. A text cell
// comes out as its paragraphs, joined by line breaks.
func extractODSRows(payload []byte) (any, error) {
	archive, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return nil, fmt.Errorf("the file is not a valid ODS spreadsheet: %w", err)
	}
	if mimetype, found := findZipFile(archive, "mimetype"); found {
		data, err := readZipFile(mimetype)
		if err == nil && strings.TrimSpace(string(data)) != "application/vnd.oasis.opendocument.spreadsheet" {
			return nil, fmt.Errorf("the file is an OpenDocument file of type %q, not a spreadsheet", strings.TrimSpace(string(data)))
		}
	}
	content, found := findZipFile(archive, "content.xml")
	if !found {
		return nil, fmt.Errorf("the file is not a valid ODS spreadsheet: it has no content.xml")
	}
	data, err := readZipFile(content)
	if err != nil {
		return nil, err
	}
	rows, err := odsFirstTable(data)
	if err != nil {
		return nil, err
	}
	return spreadsheetRecords(rows), nil
}

// odsFirstTable reads the rows of the document's first table:table, with
// each row's trailing empty cells dropped and empty rows left out.
func odsFirstTable(data []byte) ([][]string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	reader := odsReader{}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the spreadsheet's content is not readable: %w", err)
		}
		done, err := reader.read(token)
		if err != nil {
			return nil, err
		}
		if done {
			break
		}
	}
	if !reader.seenTable {
		return nil, fmt.Errorf("the spreadsheet has no table")
	}
	return reader.rows, nil
}

// odsReader follows the elements of content.xml that make up the first table.
//
// LibreOffice pads every row to the sheet's last column with one empty cell
// repeated a thousand times or more, and pads the sheet with empty rows the
// same way. Those runs carry nothing, so an empty run is held as a count and
// written out only when a value follows it in the same row, and an empty row
// is never copied at all.
type odsReader struct {
	rows       [][]string
	seenTable  bool
	tableDepth int // nesting of table:table, so a table inside a cell does not end the read
	cells      int // cells expanded so far, against odsMaxCells

	inRow      bool
	rowRepeat  int
	row        []string
	rowPending int // empty cells seen since the last value in this row

	inCell      bool
	cellRepeat  int
	cellValue   string
	typedValue  bool // the cell's value came from its office:*-value attribute
	paragraphs  []string
	paragraph   strings.Builder
	inParagraph int // depth of text:p / text:h
	inNote      int // depth of office:annotation, whose text is not the cell's
}

func (reader *odsReader) read(token xml.Token) (bool, error) {
	switch element := token.(type) {
	case xml.StartElement:
		switch element.Name.Local {
		case "table":
			if element.Name.Space != odsTableNS {
				return false, nil
			}
			if reader.inCell {
				reader.tableDepth++
				return false, nil
			}
			reader.seenTable = true
		case "table-row":
			if element.Name.Space == odsTableNS && !reader.inCell {
				reader.inRow = true
				reader.row = nil
				reader.rowPending = 0
				reader.rowRepeat = odsRepeat(element, "number-rows-repeated")
			}
		case "table-cell", "covered-table-cell":
			if element.Name.Space == odsTableNS && reader.inRow && !reader.inCell {
				reader.startCell(element)
			}
		case "annotation":
			if reader.inCell {
				reader.inNote++
			}
		case "p", "h":
			if reader.inCell && reader.inNote == 0 && element.Name.Space == odsTextNS {
				if reader.inParagraph == 0 {
					reader.paragraph.Reset()
				}
				reader.inParagraph++
			}
		case "s":
			if reader.inParagraph > 0 && reader.inNote == 0 && element.Name.Space == odsTextNS {
				count := odsRepeat(element, "c")
				reader.paragraph.WriteString(strings.Repeat(" ", min(count, 1024)))
			}
		case "tab":
			if reader.inParagraph > 0 && reader.inNote == 0 && element.Name.Space == odsTextNS {
				reader.paragraph.WriteByte('\t')
			}
		case "line-break":
			if reader.inParagraph > 0 && reader.inNote == 0 && element.Name.Space == odsTextNS {
				reader.paragraph.WriteByte('\n')
			}
		}
	case xml.EndElement:
		switch element.Name.Local {
		case "table":
			if element.Name.Space != odsTableNS {
				return false, nil
			}
			if reader.tableDepth > 0 {
				reader.tableDepth--
				return false, nil
			}
			// The first table is the whole read.
			return reader.seenTable, nil
		case "annotation":
			if reader.inNote > 0 {
				reader.inNote--
			}
		case "p", "h":
			if reader.inCell && reader.inNote == 0 && reader.inParagraph > 0 && element.Name.Space == odsTextNS {
				reader.inParagraph--
				if reader.inParagraph == 0 {
					reader.paragraphs = append(reader.paragraphs, reader.paragraph.String())
				}
			}
		case "table-cell", "covered-table-cell":
			if element.Name.Space == odsTableNS && reader.inCell && reader.tableDepth == 0 {
				return false, reader.endCell()
			}
		case "table-row":
			if element.Name.Space == odsTableNS && reader.inRow && !reader.inCell {
				return false, reader.endRow()
			}
		}
	case xml.CharData:
		if reader.inParagraph > 0 && reader.inNote == 0 {
			reader.paragraph.Write(element)
		}
	}
	return false, nil
}

func (reader *odsReader) startCell(element xml.StartElement) {
	reader.inCell = true
	reader.cellRepeat = odsRepeat(element, "number-columns-repeated")
	reader.cellValue = ""
	reader.typedValue = false
	reader.paragraphs = nil
	reader.inParagraph = 0
	reader.inNote = 0
	valueType := odsAttribute(element, odsOfficeNS, "value-type")
	if valueType == "" {
		// ODF 1.1 and some producers put the type in the calcext namespace
		// only; the office attributes below still carry the value.
		valueType = odsAttribute(element, "", "value-type")
	}
	var attribute string
	switch valueType {
	case "float", "percentage", "currency":
		attribute = "value"
	case "date":
		attribute = "date-value"
	case "time":
		attribute = "time-value"
	case "boolean":
		attribute = "boolean-value"
	}
	if attribute != "" {
		if value := odsAttribute(element, odsOfficeNS, attribute); value != "" {
			reader.cellValue = value
			reader.typedValue = true
		}
	}
}

func (reader *odsReader) endCell() error {
	reader.inCell = false
	value := reader.cellValue
	if !reader.typedValue {
		value = strings.Join(reader.paragraphs, "\n")
	}
	repeat := reader.cellRepeat
	if value == "" {
		// An empty run is only worth keeping if a value follows it.
		reader.rowPending += min(repeat, odsMaxCells)
		return nil
	}
	if reader.rowPending > 0 {
		if err := reader.count(reader.rowPending); err != nil {
			return err
		}
		for ; reader.rowPending > 0; reader.rowPending-- {
			reader.row = append(reader.row, "")
		}
	}
	if err := reader.count(repeat); err != nil {
		return err
	}
	for index := 0; index < repeat; index++ {
		reader.row = append(reader.row, value)
	}
	return nil
}

func (reader *odsReader) endRow() error {
	reader.inRow = false
	if len(reader.row) == 0 {
		// An empty row, or a run of them, is left out, as XLSX leaves
		// empty rows out of its file.
		return nil
	}
	for copies := 1; copies < reader.rowRepeat; copies++ {
		if err := reader.count(len(reader.row)); err != nil {
			return err
		}
		reader.rows = append(reader.rows, append([]string(nil), reader.row...))
	}
	reader.rows = append(reader.rows, reader.row)
	return nil
}

func (reader *odsReader) count(cells int) error {
	reader.cells += cells
	if reader.cells > odsMaxCells {
		return fmt.Errorf("the spreadsheet's first table expands to more than %d cells, more than Extract From File reads", odsMaxCells)
	}
	return nil
}

const (
	odsTableNS  = "urn:oasis:names:tc:opendocument:xmlns:table:1.0"
	odsTextNS   = "urn:oasis:names:tc:opendocument:xmlns:text:1.0"
	odsOfficeNS = "urn:oasis:names:tc:opendocument:xmlns:office:1.0"
)

// odsAttribute is an attribute's value by namespace and local name. An empty
// namespace matches the local name in any namespace.
func odsAttribute(element xml.StartElement, space, local string) string {
	for _, attribute := range element.Attr {
		if attribute.Name.Local == local && (space == "" || attribute.Name.Space == space) {
			return attribute.Value
		}
	}
	return ""
}

// odsRepeat is a repeat count attribute, 1 when absent or not a positive
// whole number.
func odsRepeat(element xml.StartElement, local string) int {
	value := odsAttribute(element, "", local)
	if value == "" {
		return 1
	}
	count, err := strconv.Atoi(value)
	if err != nil || count < 1 {
		return 1
	}
	return count
}

// spreadsheetRecords turns rows into records keyed by the first row, the
// shape every native spreadsheet reader emits.
func spreadsheetRecords(rows [][]string) []any {
	if len(rows) == 0 {
		return []any{}
	}
	headers := rows[0]
	items := make([]any, 0, len(rows)-1)
	for _, row := range rows[1:] {
		record := make(map[string]any, len(headers))
		for index, header := range headers {
			value := ""
			if index < len(row) {
				value = row[index]
			}
			record[strings.TrimSpace(header)] = value
		}
		items = append(items, record)
	}
	return items
}
