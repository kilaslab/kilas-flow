package nodes

import (
	"archive/zip"
	"encoding/xml"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// A workbook stores a date as a number, the days since 1900, and only the format of its
// cell tells it from any other number.

// xlsxDateKind is what the format of a cell shows.
type xlsxDateKind uint8

const (
	xlsxNoDate xlsxDateKind = iota
	xlsxDay
	xlsxDayAndTime
	xlsxTime
)

// xlsxDates tells the cells of a workbook that are dates by the index of their style.
type xlsxDates struct {
	kinds []xlsxDateKind
	// from1904 is set in a workbook that counts its days from 1904, as Excel for the Mac did.
	from1904 bool
}

// xlsxReadDates reads which of a workbook's styles show a date. A workbook whose styles
// can't be read has none, and its dates stay numbers.
func xlsxReadDates(memory *stepMemory, archive *zip.Reader) (xlsxDates, error) {
	var dates xlsxDates
	formats := map[string]string{}
	inCells := false
	err := xlsxElements(memory, archive, "xl/styles.xml", func(element xml.Token) {
		switch typed := element.(type) {
		case xml.StartElement:
			switch typed.Name.Local {
			case "numFmt":
				// Excel has no more than these.
				if len(formats) < 65536 {
					formats[xlsxAttribute(typed, "numFmtId")] = xlsxAttribute(typed, "formatCode")
				}
			case "cellXfs":
				inCells = true
			case "xf":
				if inCells {
					id := xlsxAttribute(typed, "numFmtId")
					kind := xlsxBuiltInDate(id)
					if code, own := formats[id]; own {
						kind = xlsxFormatKind(code)
					}
					dates.kinds = append(dates.kinds, kind)
				}
			}
		case xml.EndElement:
			if typed.Name.Local == "cellXfs" {
				inCells = false
			}
		}
	})
	if err != nil {
		return xlsxDates{}, err
	}
	err = xlsxElements(memory, archive, "xl/workbook.xml", func(element xml.Token) {
		if start, isStart := element.(xml.StartElement); isStart && start.Name.Local == "workbookPr" {
			value := xlsxAttribute(start, "date1904")
			dates.from1904 = value == "1" || value == "true"
		}
	})
	return dates, err
}

// xlsxElements hands the elements of one part over, up to one that can't be read.
func xlsxElements(memory *stepMemory, archive *zip.Reader, name string, take func(xml.Token)) error {
	file, found := findZipFile(archive, name)
	if !found {
		return nil
	}
	refused := func(err error) error {
		if runmemory.Refused(err) {
			return err
		}
		return nil
	}
	data, err := readZipFile(memory, file)
	if err != nil {
		return refused(err)
	}
	decoder := newPartReader(memory, data)
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return refused(err)
		}
		take(token)
	}
}

func xlsxAttribute(element xml.StartElement, name string) string {
	for _, attribute := range element.Attr {
		if attribute.Name.Local == name {
			return attribute.Value
		}
	}
	return ""
}

// xlsxBuiltInDate reads the formats that a workbook names by number alone.
func xlsxBuiltInDate(id string) xlsxDateKind {
	number, err := strconv.Atoi(id)
	switch {
	case err != nil:
		return xlsxNoDate
	case number >= 14 && number <= 17, number >= 27 && number <= 31, number == 36, number >= 50 && number <= 58:
		return xlsxDay
	case number >= 18 && number <= 21, number >= 32 && number <= 35, number == 45, number == 47:
		return xlsxTime
	case number == 22:
		return xlsxDayAndTime
	}
	// 46 is [h]:mm:ss, a length of time.
	return xlsxNoDate
}

// xlsxFormatKind reads a format such as dd/mm/yyyy hh:mm. The text in it, its colour and its
// language say nothing, and [h] counts hours on past a day: that is a length of time.
func xlsxFormatKind(code string) xlsxDateKind {
	var day, hour, month bool
	for at := 0; at < len(code); at++ {
		switch letter := code[at]; letter {
		case ';':
			// What follows is for numbers below zero, zeros and texts.
			at = len(code)
		case '"':
			end := strings.IndexByte(code[at+1:], '"')
			if end < 0 {
				return xlsxNoDate
			}
			at += end + 1
		case '\\', '_', '*':
			at++
		case '[':
			end := strings.IndexByte(code[at:], ']')
			if end < 0 {
				return xlsxNoDate
			}
			if inside := strings.ToLower(code[at+1 : at+end]); inside != "" && strings.Trim(inside, inside[:1]) == "" && strings.Contains("hms", inside[:1]) {
				return xlsxNoDate
			}
			at += end
		case 'd', 'D', 'y', 'Y':
			day = true
		case 'h', 'H', 's', 'S':
			hour = true
		case 'm', 'M':
			// A month, or minutes beside hours and seconds.
			month = true
		case '0', '#', '?', '@':
			if letter != '0' || !hour {
				return xlsxNoDate
			}
		case 'E', 'e', 'G', 'g':
			// General, or the year of another calendar.
			return xlsxNoDate
		}
	}
	switch {
	case day && hour:
		return xlsxDayAndTime
	case day, month && !hour:
		return xlsxDay
	case hour:
		return xlsxTime
	}
	return xlsxNoDate
}

// text is the date of a cell in ISO form, without an offset since a workbook knows none:
// 2026-02-01, 2026-02-01T13:45:00 or, for a time of the day alone, 13:45:00. It answers
// false for a number that is no date.
func (dates xlsxDates) text(style string, number float64) (string, bool) {
	kind := xlsxNoDate
	if index, err := strconv.Atoi(style); err == nil && index >= 0 && index < len(dates.kinds) {
		kind = dates.kinds[index]
	}
	// 2958465 is the last day of the year 9999.
	if kind == xlsxNoDate || number < 0 || number >= 2958466 || number < 1 && kind != xlsxTime && !dates.from1904 {
		return "", false
	}
	// To the millisecond, which is what such a number holds.
	moment := time.Duration(math.Round(number*86_400_000)) % 86_400_000 * time.Millisecond
	day := int(math.Round(number*86_400_000) / 86_400_000)
	if kind == xlsxTime && day == 0 {
		return time.Time{}.Add(moment).Format("15:04:05.999"), true
	}
	switch {
	case dates.from1904:
		day += 1462
	case day < 60:
		// Excel has a 29 February 1900 that never was, and is a day ahead until then.
		day++
	}
	at := spreadsheetEpoch.AddDate(0, 0, day).Add(moment)
	if kind == xlsxDay && moment == 0 {
		return at.Format(time.DateOnly), true
	}
	return at.Format("2006-01-02T15:04:05.999"), true
}
