package nodes

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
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
// comes out as its paragraphs, joined by line breaks. With raw on, a typed
// cell comes out as its value rather than as text: a number as a number, a
// boolean as true or false, a date as its spreadsheet serial number and a
// time as a fraction of a day, which is what n8n's RAW Data option gives.
func extractODSRows(memory *stepMemory, payload []byte, raw, old bool) (any, error) {
	archive, err := openZip(memory, payload)
	if err != nil {
		return nil, fmt.Errorf("the file is not a valid ODS spreadsheet: %w", err)
	}
	if mimetype, found := findZipFile(archive, "mimetype"); found {
		data, err := readZipFile(memory, mimetype)
		if err == nil && strings.TrimSpace(string(data)) != "application/vnd.oasis.opendocument.spreadsheet" {
			return nil, fmt.Errorf("the file is an OpenDocument file of type %q, not a spreadsheet", strings.TrimSpace(string(data)))
		}
	}
	content, found := findZipFile(archive, "content.xml")
	if !found {
		return nil, fmt.Errorf("the file is not a valid ODS spreadsheet: it has no content.xml")
	}
	data, err := readZipFile(memory, content)
	if err != nil {
		return nil, err
	}
	rows, err := odsFirstTable(memory, data)
	if err != nil {
		return nil, err
	}
	// Every record has a field for every column the header spans, so a
	// header far to the right over many one-cell rows expands to far more
	// than the table holds.
	if spreadsheetRecordCells(rows) > odsMaxCells {
		return nil, errODSTooManyCells()
	}
	if err := gatherRecords(memory, rows); err != nil {
		return nil, err
	}
	return spreadsheetRecords(rows, raw, old), nil
}

// odsFirstTable reads the rows of the document's first table:table, with
// each row's trailing empty cells dropped and empty rows left out.
func odsFirstTable(memory *stepMemory, data []byte) ([][]sheetCell, error) {
	decoder := newPartReader(memory, data)
	reader := odsReader{pieces: inPieces{memory: memory}}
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
	rows       [][]sheetCell
	seenTable  bool
	pieces     inPieces
	tableDepth int // nesting of table:table, so a table inside a cell does not end the read
	cells      int // cells expanded so far, against odsMaxCells

	inRow      bool
	rowRepeat  int
	row        []sheetCell
	rowPending int // empty cells seen since the last value in this row

	inCell      bool
	cellRepeat  int
	cellValue   string
	cellType    string // the cell's office:value-type
	typedValue  bool   // the cell's value came from its office:*-value attribute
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
				count = min(count, 1024)
				if err := reader.pieces.take(int64(count) * textBytes); err != nil {
					return false, err
				}
				reader.paragraph.WriteString(strings.Repeat(" ", count))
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
					if len(reader.paragraphs) > 0 {
						if err := reader.pieces.take(sharedStringBytes); err != nil {
							return false, err
						}
					}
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
	reader.cellType = ""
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
			reader.cellType = valueType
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
			reader.row = append(reader.row, sheetCell{})
		}
	}
	if err := reader.count(repeat); err != nil {
		return err
	}
	cell := sheetCell{text: value}
	if reader.typedValue {
		cell.value, cell.typed = odsTypedValue(reader.cellType, value), true
	}
	for index := 0; index < repeat; index++ {
		reader.row = append(reader.row, cell)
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
		reader.rows = append(reader.rows, append([]sheetCell(nil), reader.row...))
	}
	reader.rows = append(reader.rows, reader.row)
	return nil
}

func (reader *odsReader) count(cells int) error {
	reader.cells += cells
	if reader.cells > odsMaxCells {
		return errODSTooManyCells()
	}
	return reader.pieces.take(int64(cells) * spreadsheetCellBytes)
}

func errODSTooManyCells() error {
	return fmt.Errorf("the spreadsheet's first table expands to more than %d cells, more than Extract From File reads", odsMaxCells)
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

// sheetCell is one cell a spreadsheet reader read: text is the value as the
// reader writes it by default, and value, when not nil, is the typed value
// the RAW Data option asks for (a number, a boolean, or nil for a cell that
// holds no value).
type sheetCell struct {
	text  string
	value any
	typed bool // value holds the typed value, even when it is nil
	// gap marks an empty cell an XLSX file left out before a cell placed
	// further right, which the reader filled in; a header cell so filled
	// names its column as SheetJS does.
	gap bool
}

// rawValue is the cell as RAW Data reads it.
func (cell sheetCell) rawValue() any {
	if cell.typed {
		return cell.value
	}
	return cell.text
}

// textCells wraps rows of text, which CSV reads, as cells with no typed
// value: a CSV file has no types, so RAW Data reads its text as it is.
func textCells(rows [][]string) [][]sheetCell {
	cells := make([][]sheetCell, len(rows))
	for index, row := range rows {
		cells[index] = make([]sheetCell, len(row))
		for column, text := range row {
			cells[index][column] = sheetCell{text: text}
		}
	}
	return cells
}

// odsTypedValue is an ODS cell's stored value as RAW Data reads it: a number
// for a number, a percentage or an amount of money, true or false for a
// boolean, the spreadsheet serial number (days since 30 December 1899) for a
// date, and the fraction of a day for a time. A value that does not parse
// stays text.
func odsTypedValue(valueType, value string) any {
	switch valueType {
	case "float", "percentage", "currency":
		if number, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
			return number
		}
	case "boolean":
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true":
			return true
		case "false":
			return false
		}
	case "date":
		if serial, ok := spreadsheetDateSerial(value); ok {
			return serial
		}
	case "time":
		if seconds, ok := isoDurationSeconds(value); ok {
			return seconds / 86400
		}
	}
	return value
}

// spreadsheetEpoch is day 0 of a spreadsheet's date serial numbers, in the
// 1900 date system both Excel and LibreOffice write by default. Counting from
// 30 December 1899 gives the serial numbers Excel shows for every date after
// February 1900.
var spreadsheetEpoch = time.Date(1899, time.December, 30, 0, 0, 0, 0, time.UTC)

// spreadsheetDateSerial turns an ISO date or date-time into its serial
// number: whole days since the epoch plus the time as a fraction of a day. A
// spreadsheet date has no time zone, so the date and clock time are read as
// written and an offset after them is left aside, as a sheet shows the time
// it was given. The days are counted in seconds rather than as a
// time.Duration, which stops at about 292 years and so cannot reach 9999 or
// the 1600s.
func spreadsheetDateSerial(value string) (float64, bool) {
	text := strings.TrimSpace(value)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04", "2006-01-02"} {
		parsed, err := time.Parse(layout, text)
		if err != nil {
			continue
		}
		year, month, day := parsed.Date()
		hour, minute, second := parsed.Clock()
		wall := time.Date(year, month, day, hour, minute, second, parsed.Nanosecond(), time.UTC)
		seconds := wall.Unix() - spreadsheetEpoch.Unix()
		return (float64(seconds) + float64(wall.Nanosecond())/1e9) / 86400, true
	}
	return 0, false
}

// isoDurationSeconds reads the ISO 8601 durations ODS stores times as, such
// as PT12H30M00S or P1DT2H, into seconds.
func isoDurationSeconds(value string) (float64, bool) {
	text := strings.ToUpper(strings.TrimSpace(value))
	negative := strings.HasPrefix(text, "-")
	text = strings.TrimPrefix(text, "-")
	if !strings.HasPrefix(text, "P") || len(text) < 2 {
		return 0, false
	}
	text = text[1:]
	total := 0.0
	inTime := false
	number := strings.Builder{}
	for _, character := range text {
		switch {
		case character == 'T':
			if inTime || number.Len() > 0 {
				return 0, false
			}
			inTime = true
		case (character >= '0' && character <= '9') || character == '.' || character == ',':
			if character == ',' {
				character = '.'
			}
			number.WriteRune(character)
		default:
			amount, err := strconv.ParseFloat(number.String(), 64)
			if err != nil {
				return 0, false
			}
			number.Reset()
			var unit float64
			switch {
			case character == 'D' && !inTime:
				unit = 86400
			case character == 'W' && !inTime:
				unit = 7 * 86400
			case character == 'H' && inTime:
				unit = 3600
			case character == 'M' && inTime:
				unit = 60
			case character == 'S' && inTime:
				unit = 1
			default:
				// Years and months have no fixed length, and a time cell
				// never stores them.
				return 0, false
			}
			total += amount * unit
		}
	}
	if number.Len() > 0 {
		return 0, false
	}
	if negative {
		total = -total
	}
	return total, true
}

// spreadsheetRecordCells is how many fields the records of rows hold in all:
// one for each column of the header in every row after it. It stops at
// math.MaxInt rather than overflowing.
func spreadsheetRecordCells(rows [][]sheetCell) int {
	if len(rows) < 2 || len(rows[0]) == 0 {
		return 0
	}
	records, columns := len(rows)-1, len(rows[0])
	if records > math.MaxInt/columns {
		return math.MaxInt
	}
	return records * columns
}

// What a sheet takes while it is read: its cells, those of a CSV file twice, and
// the row that holds them.
const (
	spreadsheetCellBytes = int64(unsafe.Sizeof(sheetCell{}))
	spreadsheetRowBytes  = 48
	csvCellBytes         = 16
	// csvFieldBytes is for a field of the row that is read, with its place in the row.
	csvFieldBytes = 48
	// sharedStringBytes is for an entry of a list of texts, with room to grow.
	sharedStringBytes = 40

	// What reading an element takes for each byte of its tag and of its text, and as
	// long as it is open.
	tagBytes         = 16
	textBytes        = 4
	openElementBytes = 160
	// askedAtOnce is how much is asked for at a time. Less is not asked for.
	askedAtOnce = 256 << 10
)

// gatherRecords asks for what spreadsheetRecords makes of rows.
func gatherRecords(memory *stepMemory, rows [][]sheetCell) error {
	if len(rows) < 2 {
		return nil
	}
	return memory.take(int64(len(rows)-1) * runmemory.ItemOf(len(rows[0])))
}

// spreadsheetRecords turns rows into records keyed by the first row, the
// shape every native spreadsheet reader emits. A column is named by its
// header cell's text; with raw on, a cell's value is its typed value. A
// header cell an XLSX file left out, before a header further right, names its
// column __EMPTY, then __EMPTY_1, __EMPTY_2 and on, as SheetJS (n8n's reader)
// does, skipping any name another header already has; a header cell the file
// holds with no text names its column "" as it always has. Of two columns with
// one name the second is a_1, unless old is on: then only the later comes out, as
// up to 0.1.0. Callers cap the fields first with spreadsheetRecordCells.
func spreadsheetRecords(rows [][]sheetCell, raw, old bool) []any {
	if len(rows) == 0 {
		return []any{}
	}
	headers := rows[0]
	keys := spreadsheetHeaderKeys(headers, old)
	items := make([]any, 0, len(rows)-1)
	for _, row := range rows[1:] {
		record := make(map[string]any, min(len(keys), 64))
		for index, key := range keys {
			var value any = ""
			if index < len(row) {
				value = row[index].text
				if raw {
					value = row[index].rawValue()
				}
			}
			record[key] = value
		}
		items = append(items, record)
	}
	return items
}

// spreadsheetHeaderKeys names each column by its header cell. Columns without a name
// stay "" together: a header often ends in empty cells that nobody reads.
func spreadsheetHeaderKeys(headers []sheetCell, old bool) []string {
	keys := make([]string, len(headers))
	taken := map[string]bool{}
	for index, header := range headers {
		if !header.gap {
			keys[index] = strings.TrimSpace(header.text)
			taken[keys[index]] = true
		}
	}
	if !old {
		seen := map[string]int{}
		for index, key := range keys {
			if key == "" {
				continue
			}
			repeat := seen[key]
			seen[key]++
			for ; repeat > 0; repeat++ {
				if name := fmt.Sprintf("%s_%d", key, repeat); !taken[name] {
					keys[index], taken[name], seen[key] = name, true, repeat+1
					break
				}
			}
		}
	}
	next := 0
	for index, header := range headers {
		if !header.gap {
			continue
		}
		for {
			name := "__EMPTY"
			if next > 0 {
				name = fmt.Sprintf("__EMPTY_%d", next)
			}
			next++
			if !taken[name] {
				keys[index] = name
				taken[name] = true
				break
			}
		}
	}
	return keys
}
