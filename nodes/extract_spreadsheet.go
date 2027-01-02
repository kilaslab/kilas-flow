package nodes

import (
	"fmt"
	"mime"
	"path"
	"strings"
	"unicode/utf8"
)

// The automatic spreadsheet choice reads each item's file as CSV or XLSX,
// decided from what the file says it is: its media type and the extension
// on its name. It never guesses from a file that says neither, and it never
// picks one of two signals that disagree, because a wrong guess yields rows
// that look plausible and are wrong — a workbook read as CSV is a handful of
// garbage columns, not an error.

// spreadsheetKind is what one signal (a media type or an extension) says a
// file is.
type spreadsheetKind struct {
	// format is ExtractOperationCSV or ExtractOperationXLSX for a file this
	// node reads, or a human name ("an ODS spreadsheet") for one it does not.
	format string
	// tabs marks a tab-separated text file.
	tabs bool
	// readable is true when format is one of the two operations.
	readable bool
	// reader is the label of the operation that reads a file the automatic
	// choice does not.
	reader string
}

var (
	kindCSV  = spreadsheetKind{format: ExtractOperationCSV, readable: true}
	kindTSV  = spreadsheetKind{format: ExtractOperationCSV, tabs: true, readable: true}
	kindXLSX = spreadsheetKind{format: ExtractOperationXLSX, readable: true}
	// These have an operation of their own.
	kindODS  = spreadsheetKind{format: "an ODS spreadsheet", reader: "Extract from ODS"}
	kindJSON = spreadsheetKind{format: "JSON", reader: "Extract from JSON file"}
	kindPDF  = spreadsheetKind{format: "a PDF", reader: "Extract from PDF"}
	kindDOCX = spreadsheetKind{format: "a Word document", reader: "Extract from Word document"}
	kindHTML = spreadsheetKind{format: "an HTML page", reader: "Extract from text file"}
)

func unreadableKind(name string) spreadsheetKind { return spreadsheetKind{format: name} }

// spreadsheetMediaTypes are the media types that settle the format alone.
var spreadsheetMediaTypes = map[string]spreadsheetKind{
	"text/csv":                    kindCSV,
	"text/x-csv":                  kindCSV,
	"application/csv":             kindCSV,
	"application/x-csv":           kindCSV,
	"text/comma-separated-values": kindCSV,
	"text/tab-separated-values":   kindTSV,
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": kindXLSX,
	"application/vnd.oasis.opendocument.spreadsheet":                    kindODS,
	"application/vnd.ms-excel.sheet.macroenabled.12":                    unreadableKind("a macro-enabled XLSM workbook"),
	"application/vnd.ms-excel.sheet.binary.macroenabled.12":             unreadableKind("a binary XLSB workbook"),
	"application/vnd.apple.numbers":                                     unreadableKind("a Numbers spreadsheet"),
	"application/json":                                                  kindJSON,
	"application/pdf":                                                   kindPDF,
	docxMediaType:                                                       kindDOCX,
	"text/html":                                                         kindHTML,
	"application/rtf":                                                   unreadableKind("an RTF document"),
	"text/rtf":                                                          unreadableKind("an RTF document"),
}

// Weak media types are ones that producers put on files of more than one
// format, so they yield to the name's extension when it has one: text/plain
// is any text, and Windows labels a .csv upload application/vnd.ms-excel when
// Excel is installed.
const (
	mediaTypePlainText   = "text/plain"
	mediaTypeLegacyExcel = "application/vnd.ms-excel"
)

// spreadsheetExtensions are the extensions the automatic choice knows.
var spreadsheetExtensions = map[string]spreadsheetKind{
	".csv":     kindCSV,
	".txt":     kindCSV,
	".tsv":     kindTSV,
	".tab":     kindTSV,
	".xlsx":    kindXLSX,
	".xls":     unreadableKind("an Excel 97-2003 workbook (.xls)"),
	".xlsm":    unreadableKind("a macro-enabled XLSM workbook"),
	".xlsb":    unreadableKind("a binary XLSB workbook"),
	".ods":     kindODS,
	".numbers": unreadableKind("a Numbers spreadsheet"),
	".json":    kindJSON,
	".pdf":     kindPDF,
	".docx":    kindDOCX,
	".html":    kindHTML,
	".htm":     kindHTML,
	".rtf":     unreadableKind("an RTF document"),
}

const spreadsheetAutoAdvice = "choose the CSV or XLSX operation if you know the format, or set the file's name or media type where it is made"

// detectSpreadsheetFormat decides how the automatic choice reads one file.
// It returns the operation (csv or xlsx) and whether a CSV file is
// tab-separated, or an error that names what the file looked like.
func detectSpreadsheetFormat(fileName, mediaType string) (string, bool, error) {
	media := strings.ToLower(strings.TrimSpace(mediaType))
	if parsed, _, err := mime.ParseMediaType(media); err == nil {
		media = parsed
	}
	extension := spreadsheetExtension(fileName)
	fromName, nameKnown := spreadsheetExtensions[extension]
	fromMedia, mediaKnown := spreadsheetMediaTypes[media]
	describe := fmt.Sprintf("%q (media type %q)", fileName, mediaType)
	if fileName == "" {
		describe = fmt.Sprintf("with no name (media type %q)", mediaType)
	}
	if mediaType == "" {
		describe = fmt.Sprintf("%q (no media type)", fileName)
		if fileName == "" {
			describe = "with no name and no media type"
		}
	}

	var chosen spreadsheetKind
	switch {
	case mediaKnown && nameKnown:
		if fromMedia.format != fromName.format {
			return "", false, fmt.Errorf("the file %s is ambiguous: its media type says %s and its name says %s; %s",
				describe, kindName(fromMedia), kindName(fromName), spreadsheetAutoAdvice)
		}
		chosen = fromMedia
		// The name says which separator: a .tsv labelled text/csv is still
		// tab-separated, and a .csv labelled as tab-separated is not.
		if extension != ".txt" {
			chosen.tabs = fromName.tabs
		}
	case mediaKnown:
		chosen = fromMedia
	case nameKnown:
		// A weak or generic media type, or none, yields to the extension.
		chosen = fromName
	case media == mediaTypePlainText:
		chosen = kindCSV
	case media == mediaTypeLegacyExcel:
		return "", false, fmt.Errorf("the file %s may be CSV or an Excel 97-2003 workbook, which this media type is used for, and its name does not say which; %s",
			describe, spreadsheetAutoAdvice)
	default:
		return "", false, fmt.Errorf("cannot tell whether the file %s is CSV or XLSX: neither its media type nor its name (.csv, .tsv, .txt or .xlsx) says; %s",
			describe, spreadsheetAutoAdvice)
	}
	if !chosen.readable {
		if chosen.reader != "" {
			return "", false, fmt.Errorf("the file %s is %s, which detect per file does not read: it reads CSV and XLSX; choose the operation %q",
				describe, chosen.format, chosen.reader)
		}
		return "", false, fmt.Errorf("the file %s is %s, which Extract From File does not read: it reads CSV and XLSX; save the file as one of those", describe, chosen.format)
	}
	return chosen.format, chosen.tabs, nil
}

// spreadsheetExtension reads the extension on a file's name. A name taken
// from a URL can still carry its query or fragment ("report.csv?v=2",
// "book.xlsx#Sheet1"), so the extension is read from the name without them
// first; the whole name is the last resort, so a name that only happens to
// hold a "?" or "#" ("what?.csv") still reads by its own extension.
func spreadsheetExtension(fileName string) string {
	name := strings.TrimSpace(fileName)
	withoutQuery, _, _ := strings.Cut(name, "?")
	withoutFragment, _, _ := strings.Cut(withoutQuery, "#")
	for _, candidate := range []string{withoutQuery, withoutFragment, name} {
		extension := strings.ToLower(path.Ext(candidate))
		if _, known := spreadsheetExtensions[extension]; known {
			return extension
		}
	}
	return strings.ToLower(path.Ext(withoutFragment))
}

func kindName(kind spreadsheetKind) string {
	switch {
	case kind.tabs:
		return "tab-separated text"
	case kind.format == ExtractOperationCSV:
		return "CSV"
	case kind.format == ExtractOperationXLSX:
		return "XLSX"
	}
	return kind.format
}

// ParseCSVDelimiter reads the delimiter parameter: one character, or the two
// characters \t for a tab, since a tab is hard to type into a field. Empty
// means the default. A quote or a line break cannot separate columns.
func ParseCSVDelimiter(text string) (rune, error) {
	if text == "" {
		return 0, nil
	}
	if text == `\t` {
		return '\t', nil
	}
	separator, size := utf8.DecodeRuneInString(text)
	if size != len(text) || separator == utf8.RuneError || separator == '"' || separator == '\r' || separator == '\n' {
		return 0, fmt.Errorf("the delimiter must be one character (or \\t for a tab), and not a quote or a line break; got %q", text)
	}
	return separator, nil
}
