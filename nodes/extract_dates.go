package nodes

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// How Extract From File writes a workbook's dates.
const (
	// ExtractDatesSerial is the number the workbook stores, which is what a
	// step without the setting has always given.
	ExtractDatesSerial = "serial"
	// ExtractDatesISO is 2026-02-01, 2026-02-01T09:30:00 or 09:30:00.
	ExtractDatesISO = "iso"
)

// xlsxDates tells which cells of an XLSX workbook are dates. The workbook
// stores a date as a number, and only the cell's format says what it is.
type xlsxDates struct {
	// formats are the cell formats a cell names by its index.
	formats []dateFormat
	// from1904 is the calendar of an old Excel for Mac, 1,462 days later.
	from1904 bool
}

// dateFormat is what a number format shows of a date.
type dateFormat struct {
	day, clock, elapsed bool
}

// xlsxDateFormats reads the workbook's cell formats and its calendar.
func xlsxDateFormats(memory *stepMemory, archive *zip.Reader) (*xlsxDates, error) {
	dates := &xlsxDates{}
	custom := map[string]dateFormat{}
	inCells := false
	pieces := inPieces{memory: memory}
	err := eachElement(memory, archive, "xl/styles.xml", func(element xml.StartElement) error {
		switch element.Name.Local {
		case "numFmt":
			if err := pieces.take(sharedStringBytes); err != nil {
				return err
			}
			custom[xmlAttribute(element, "numFmtId")] = readDateFormat(xmlAttribute(element, "formatCode"))
		case "cellStyleXfs", "cellStyles", "dxfs":
			inCells = false
		case "cellXfs":
			inCells = true
		case "xf":
			if !inCells {
				return nil
			}
			if err := pieces.take(sharedStringBytes); err != nil {
				return err
			}
			id := xmlAttribute(element, "numFmtId")
			format, isCustom := custom[id]
			if !isCustom {
				format = builtInDateFormat(id)
			}
			dates.formats = append(dates.formats, format)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = eachElement(memory, archive, "xl/workbook.xml", func(element xml.StartElement) error {
		if element.Name.Local == "workbookPr" {
			flag := xmlAttribute(element, "date1904")
			dates.from1904 = flag == "1" || flag == "true"
		}
		return nil
	})
	return dates, err
}

// eachElement calls use with every element a workbook's part opens. A part the
// file does not have has none.
func eachElement(memory *stepMemory, archive *zip.Reader, name string, use func(xml.StartElement) error) error {
	file, found := findZipFile(archive, name)
	if !found {
		return nil
	}
	data, err := readZipFile(memory, file)
	if err != nil {
		return fmt.Errorf("the workbook's %s is not readable: %w", name, err)
	}
	decoder := newPartReader(memory, data)
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the workbook's %s is not readable: %w", name, err)
		}
		if element, opens := token.(xml.StartElement); opens {
			if err := use(element); err != nil {
				return err
			}
		}
	}
}

func xmlAttribute(element xml.StartElement, name string) string {
	return odsAttribute(element, "", name)
}

// builtInDateFormat is a number format a workbook names without writing it
// down. 27 to 36 and 50 to 58 are dates in East Asian Excel and unused elsewhere.
func builtInDateFormat(id string) dateFormat {
	number, err := strconv.Atoi(id)
	if err != nil {
		return dateFormat{}
	}
	switch {
	case number >= 14 && number <= 17, number >= 27 && number <= 31, number == 36, number >= 50 && number <= 58:
		return dateFormat{day: true}
	case number == 22:
		return dateFormat{day: true, clock: true}
	case number >= 18 && number <= 21, number >= 32 && number <= 35, number == 45, number == 47:
		return dateFormat{clock: true}
	case number == 46:
		return dateFormat{clock: true, elapsed: true}
	}
	return dateFormat{}
}

// readDateFormat reads what a custom number format shows. Text in quotes, the
// letter after a backslash, an underscore or an asterisk, and a colour, a
// currency or a condition in brackets are no part of a date. Only the first
// section counts: the others are for negative numbers, zero and text.
func readDateFormat(code string) dateFormat {
	var shows dateFormat
	month := false
	for at := 0; at < len(code); at++ {
		switch letter := code[at] | 0x20; {
		case code[at] == ';':
			at = len(code)
		case code[at] == '"':
			end := strings.IndexByte(code[at+1:], '"')
			if end < 0 {
				return shows
			}
			at += end + 1
		case code[at] == '\\', code[at] == '_', code[at] == '*':
			at++
		case code[at] == '[':
			end := strings.IndexByte(code[at:], ']')
			if end < 0 {
				return dateFormat{}
			}
			if inside := strings.ToLower(code[at+1 : at+end]); inside != "" && (strings.Trim(inside, "h") == "" || strings.Trim(inside, "m") == "" || strings.Trim(inside, "s") == "") {
				shows.clock, shows.elapsed = true, true
			}
			at += end
		case letter == 'y', letter == 'd':
			shows.day = true
		case letter == 'h', letter == 's':
			shows.clock = true
		case letter == 'm':
			month = true
		}
	}
	// m alone is a month; beside hours or seconds it is minutes.
	shows.day = shows.day || month && !shows.clock
	return shows
}

// read is a number cell as a date, or false when its format shows none.
func (dates *xlsxDates) read(style, text string) (string, bool) {
	index := 0
	if style != "" {
		parsed, err := strconv.Atoi(style)
		if err != nil {
			return "", false
		}
		index = parsed
	}
	if index < 0 || index >= len(dates.formats) {
		return "", false
	}
	serial, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return "", false
	}
	return isoOfSerial(serial, dates.formats[index], dates.from1904)
}

// isoOfSerial writes a spreadsheet's serial number the way its format shows it:
// a day, a day with its time, or a time alone. A time that the format hides is
// written too. What is no day of the calendar, such as the 0 an empty formula
// gives, and a duration of a day or more stay numbers.
func isoOfSerial(serial float64, format dateFormat, from1904 bool) (string, bool) {
	// The last day is 31 December 9999.
	const lastDay = 2958465
	if !format.day && !format.clock || math.IsNaN(serial) || serial < 0 {
		return "", false
	}
	// Three places behind the second: more is the noise of the fraction.
	day := math.Floor(serial)
	clock := math.Round((serial-day)*86400*1000) / 1000
	if clock >= 86400 {
		day, clock = day+1, 0
	}
	if day == 0 && !from1904 {
		if format.day && clock == 0 {
			return "", false
		}
		return clockText(clock), true
	}
	if !format.day && (format.elapsed || day == 0) {
		if day > 0 {
			return "", false
		}
		return clockText(clock), true
	}
	switch {
	case from1904:
		day += 1462
	case day < 60:
		// Excel counts a 29 February 1900, which never was.
		day++
	}
	if day > lastDay {
		return "", false
	}
	date := spreadsheetEpoch.AddDate(0, 0, int(day)).Format("2006-01-02")
	if clock == 0 && !format.clock {
		return date, true
	}
	return date + "T" + clockText(clock), true
}

// clockText is the seconds since midnight as 09:30:00.
func clockText(seconds float64) string {
	return time.Time{}.Add(time.Duration(math.Round(seconds*1000)) * time.Millisecond).Format("15:04:05.999")
}
