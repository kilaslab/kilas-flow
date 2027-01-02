package nodes

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/pdf"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

const (
	ExtractFromFileExecutorID = "core.extractFromFile"
	ExtractFromFileNodeType   = "kilasflow.extractFromFile"

	ExtractOperationPDF  = "pdf"
	ExtractOperationText = "text"
	ExtractOperationJSON = "json"
	ExtractOperationCSV  = "csv"
	ExtractOperationXLSX = "xlsx"
	// ExtractOperationAuto reads each item's file as CSV or XLSX, decided
	// from the file's media type and name.
	ExtractOperationAuto     = "auto"
	ExtractOperationToBinary = "binaryToProperty"

	// How Binary to JSON property writes the file: as the base64 text, or as
	// an object with that text and the file's type, which is what a step
	// without the setting has always given.
	ExtractBase64Text   = "text"
	ExtractBase64Object = "object"
)

// extractMaxFileBytes is the largest input file the node reads.
const extractMaxFileBytes = 32 << 20

func extractFromFileNode() node.Definition {
	return node.Definition{
		Type:        ExtractFromFileNodeType,
		Version:     workflow.V(1),
		DisplayName: "Extract From File",
		Description: "Extracts text from a PDF with a text layer, a Word document (.docx) or a UTF-8 text file, or reads a spreadsheet or JSON. Scanned PDFs need OCR, which this node does not run.",
		Category:    "Core",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:file-output"},
		IconColor:   "#f97316",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Required: true,
				Default: ExtractOperationPDF,
				Options: []node.PropertyOption{
					{Label: "Extract from PDF", Value: ExtractOperationPDF},
					{Label: "Extract from Word document", Value: ExtractOperationDOCX},
					{Label: "Extract from text file", Value: ExtractOperationText},
					{Label: "Extract from JSON file", Value: ExtractOperationJSON},
					{Label: "Extract from CSV", Value: ExtractOperationCSV},
					{Label: "Extract from XLSX", Value: ExtractOperationXLSX},
					{Label: "Extract from ODS", Value: ExtractOperationODS},
					{Label: "Extract from CSV or XLSX (detect per file)", Value: ExtractOperationAuto},
					{Label: "Binary to JSON property", Value: ExtractOperationToBinary},
				},
				Description: "PDF extraction reads the text layer only. Image-only scans yield empty text; this node does not OCR. Word reads a .docx file: its paragraphs, lists, tables and footnotes as text, without headers, footers and comments. CSV, XLSX and ODS produce one item per row with the columns as fields, from the first sheet of a workbook. Detect per file reads each item's file as CSV or XLSX from its media type and the extension on its name (.csv, .tsv, .txt or .xlsx), and fails on a file that says neither, whose media type and name disagree, or that is another format such as .xls or .ods.",
			},
			{
				Key: "binaryPropertyName", Label: "Input binary field", Kind: node.PropertyString, Default: "data",
				Description: "The binary property on the incoming item that holds the file.",
			},
			{
				Key: "destinationKey", Label: "Destination key", Kind: node.PropertyString, Default: "text",
				Description: "JSON field the extracted text is written to.",
			},
			{
				Key: "delimiter", Label: "Delimiter", Kind: node.PropertyString,
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: ExtractOperationCSV}, {Key: "operation", Equals: ExtractOperationAuto}},
				Description: "The character that separates a CSV file's columns: one character, or \\t for a tab. Empty takes it from the first row: a comma, or a semicolon or a tab where that row has no comma. CSV and detect-per-file operations only.",
			},
			{
				Key: "rawData", Label: "RAW data", Kind: node.PropertyBoolean, Default: false,
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: ExtractOperationXLSX}, {Key: "operation", Equals: ExtractOperationODS}, {Key: "operation", Equals: ExtractOperationAuto}, {Key: "operation", Equals: ExtractOperationCSV}},
				Description: "Return each workbook cell's stored value typed, instead of as text: a number as a number, a boolean as true or false, and a date as its spreadsheet serial number (days since 30 December 1899, the time as a fraction). Without it a date is text such as 2026-02-01 or 2026-02-01T13:45:00. A CSV file has no types, so its text is read as it is either way. XLSX, ODS, detect-per-file and CSV operations only.",
			},
			{
				// Without a value the step gives what it always gave: the object.
				Key: "base64As", Label: "Write the file as", Kind: node.PropertyOptions, Default: ExtractBase64Object, Initial: ExtractBase64Text,
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: ExtractOperationToBinary}},
				Options: []node.PropertyOption{
					{Label: "Base64 text", Value: ExtractBase64Text},
					{Label: "Object with the text and the file's type", Value: ExtractBase64Object},
				},
				Description: "What the destination key holds. Base64 text: the file's content as one base64 text, which is what an AI model's or another service's API usually asks for. Object: that text in dataBase64 and the file's type in mimeType. Binary to JSON property only.",
			},
			{
				Key: "replaceJson", Label: "Replace item data", Kind: node.PropertyBoolean, Default: false,
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: ExtractOperationJSON}},
				Description: "Make the JSON object in the file the item's whole data, in place of the data the item had, instead of writing it to the destination key. The file must hold a JSON object: an array, a string, a number, true, false or null fails the node, because an item's data is an object. A byte order mark at the start of the file is skipped. JSON operation only.",
			},
		},
		SharedSettings: settingsSince020("A date in an XLSX workbook comes as its serial number, such as 46054. Of two columns with the same name only the later one comes out."),
		ExecutorID:     ExtractFromFileExecutorID,
		Validate:       validateExtractFromFile,
	}
}

// extractBase64Text reads the setting Write the file as.
func extractBase64Text(raw any) (bool, error) {
	switch strings.TrimSpace(textValue(raw, ExtractBase64Object)) {
	case "", ExtractBase64Object:
		return false, nil
	case ExtractBase64Text:
		return true, nil
	}
	return false, fmt.Errorf("base64As must be %s or %s", ExtractBase64Text, ExtractBase64Object)
}

func validateExtractFromFile(n workflow.Node) error {
	operation := strings.ToLower(strings.TrimSpace(textValue(n.Parameters["operation"], ExtractOperationPDF)))
	switch operation {
	case ExtractOperationPDF, ExtractOperationDOCX, ExtractOperationText, ExtractOperationJSON, ExtractOperationCSV, ExtractOperationXLSX, ExtractOperationODS, ExtractOperationAuto, strings.ToLower(ExtractOperationToBinary),
		"extractfrompdf", "extractfromfile", "extractfromjson":
	default:
		return fmt.Errorf("operation must be pdf, docx, text, json, csv, xlsx, ods, auto or binaryToProperty")
	}
	if raw, set := n.Parameters["delimiter"]; set && raw != nil && !expression.IsExpression(raw) {
		text, isText := raw.(string)
		if !isText {
			return fmt.Errorf("delimiter must be text")
		}
		if text != "" {
			if _, err := ParseCSVDelimiter(text); err != nil {
				return err
			}
			if op := extractOperation(n.Parameters["operation"]); op != ExtractOperationCSV && op != ExtractOperationAuto {
				return fmt.Errorf("delimiter needs the csv or auto operation: only a CSV file has columns separated by a character")
			}
		}
	}
	if rawData, set := n.Parameters["rawData"]; set {
		enabled, isBool := rawData.(bool)
		if !isBool {
			return fmt.Errorf("rawData must be true or false")
		}
		if enabled && !extractReadsSpreadsheets(extractOperation(n.Parameters["operation"])) {
			return fmt.Errorf("rawData needs the csv, xlsx, ods or auto operation: only a spreadsheet has cell values to read raw")
		}
	}
	if raw, set := n.Parameters["base64As"]; set && raw != nil && !expression.IsExpression(raw) {
		if _, err := extractBase64Text(raw); err != nil {
			return err
		}
	}
	if replace, set := n.Parameters["replaceJson"]; set {
		enabled, isBool := replace.(bool)
		if !isBool {
			return fmt.Errorf("replaceJson must be true or false")
		}
		if enabled && extractOperation(n.Parameters["operation"]) != ExtractOperationJSON {
			return fmt.Errorf("replaceJson needs the json operation: only a JSON object can become an item's data")
		}
	}
	return nil
}

// extractReadsSpreadsheets reports whether an operation reads a table of
// cells, the only reads RAW Data changes.
func extractReadsSpreadsheets(operation string) bool {
	switch operation {
	case ExtractOperationCSV, ExtractOperationXLSX, ExtractOperationODS, ExtractOperationAuto:
		return true
	}
	return false
}

// jsonKindName names what a decoded JSON document is, for an error a person
// reads.
func jsonKindName(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case []any:
		return "a JSON array"
	case string:
		return "a JSON string"
	case bool:
		return "true or false"
	default:
		return "a JSON number"
	}
}

func executeExtractFromFile(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		return workflow.NodeOutput{[]workflow.Item{}}, nil
	}
	if request.Binaries == nil {
		return nil, fmt.Errorf("node %q: binary storage is not configured on this install", ir.Name)
	}
	operation := extractOperation(ir.Parameters["operation"])
	propertyName := strings.TrimSpace(textValue(ir.Parameters["binaryPropertyName"], "data"))
	if propertyName == "" {
		propertyName = "data"
	}
	destination := strings.TrimSpace(textValue(ir.Parameters["destinationKey"], "text"))
	if destination == "" {
		destination = "text"
	}
	// Replacing the item's data is opt-in and for the JSON operation only.
	replace := boolValue(ir.Parameters["replaceJson"])
	if replace && operation != ExtractOperationJSON {
		return nil, fmt.Errorf("node %q: replaceJson needs the json operation: only a JSON object can become an item's data", ir.Name)
	}
	raw := boolValue(ir.Parameters["rawData"])
	if raw && !extractReadsSpreadsheets(operation) {
		return nil, fmt.Errorf("node %q: rawData needs the csv, xlsx, ods or auto operation: only a spreadsheet has cell values to read raw", ir.Name)
	}
	base64Text, err := extractBase64Text(ir.Parameters["base64As"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	var output []workflow.Item
	// What was read of the files is let go of where there is no room for the rest, so
	// that runs with large files take turns, and none waits for another that waits for it.
	memory := &stepMemory{ctx: ctx, unknown: true, warn: func(text string) { warnOnRun(ir, request, text) }}
	err = memory.holding(func() (err error) {
		output, err = extractItems(memory, ir, input, request, extraction{
			operation: operation, propertyName: propertyName, destination: destination, replace: replace, raw: raw, base64Text: base64Text,
			old: workflow.KeepsOldResults(ir.Settings),
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return workflow.NodeOutput{output}, nil
}

// extraction is what an Extract From File step does with each file.
type extraction struct {
	operation, propertyName, destination string
	replace, raw, base64Text             bool
	// old reads as up to 0.1.0: a workbook's dates as the numbers that they are in the file,
	// and of two columns with one name only the later.
	old bool
}

func extractItems(memory *stepMemory, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, wanted extraction) ([]workflow.Item, error) {
	items := input["main"]
	output := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		// Only a CSV read has a delimiter, so another operation never resolves
		// one, and an expression left over from a CSV read cannot fail it.
		var delimiter rune
		if wanted.operation == ExtractOperationCSV || wanted.operation == ExtractOperationAuto {
			var resolveErr error
			delimiter, resolveErr = extractDelimiter(ir.Parameters["delimiter"], expressionContext(item, input, request, index))
			if resolveErr != nil {
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, resolveErr)
			}
		}
		ref, err := firstBinary(item, wanted.propertyName)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d %w", ir.Name, request.ItemOffset+index+1, err)
		}
		body, meta, err := request.Binaries.Get(ref.ID)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		// The automatic choice settles each item's reader before its bytes
		// are read, so a file it cannot place costs nothing to refuse.
		itemOperation := wanted.operation
		if wanted.operation == ExtractOperationAuto {
			format, tabs, detectErr := detectSpreadsheetFormat(firstNonEmpty(meta.FileName, ref.FileName), firstNonEmpty(meta.MediaType, ref.MediaType))
			if detectErr != nil {
				_ = body.Close()
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, detectErr)
			}
			itemOperation = format
			if tabs && delimiter == 0 {
				delimiter = '\t'
			}
		}
		readErr := memory.take(min(meta.Size, extractMaxFileBytes))
		var payload []byte
		if readErr == nil {
			payload, readErr = readWhole(body, meta.Size, extractMaxFileBytes)
		}
		_ = body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("node %q: item %d could not be read: %w", ir.Name, request.ItemOffset+index+1, readErr)
		}
		if len(payload) > extractMaxFileBytes {
			return nil, fmt.Errorf("node %q: item %d: the file is larger than %d MiB, the most Extract From File reads; split it into smaller files", ir.Name, request.ItemOffset+index+1, extractMaxFileBytes>>20)
		}
		if wanted.replace {
			// A byte order mark is not part of the document.
			payload = bytes.TrimPrefix(payload, []byte{0xEF, 0xBB, 0xBF})
		}
		extracted, err := extractBytes(memory, itemOperation, payload, meta.MediaType, delimiter, wanted)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		if wanted.replace {
			object, isObject := extracted.(map[string]any)
			if !isObject {
				return nil, fmt.Errorf("node %q: item %d: the file holds %s, not a JSON object, so it cannot become the item's data; turn replaceJson off to write it to a field", ir.Name, request.ItemOffset+index+1, jsonKindName(extracted))
			}
			output = append(output, workflow.Item{JSON: object, Binary: item.Binary, Paired: item.Paired})
			continue
		}
		// CSV, XLSX and ODS read tables, and n8n emits one item per row with
		// the columns as the item's fields — not a single item holding an array
		// of rows, which would make every downstream field reference wrong.
		if rows, ok := extracted.([]any); ok && (itemOperation == ExtractOperationCSV || itemOperation == ExtractOperationXLSX || itemOperation == ExtractOperationODS) {
			for _, row := range rows {
				fields, ok := row.(map[string]any)
				if !ok {
					continue
				}
				output = append(output, workflow.Item{JSON: fields, Binary: item.Binary, Paired: item.Paired})
			}
			continue
		}
		fields, err := cloneItemJSON(item.JSON)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d is not JSON-serialisable: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		destination := wanted.destination
		if authored := ir.Parameters["destinationKey"]; expression.IsExpression(authored) {
			resolved, err := expression.Resolve(map[string]any{"destinationKey": authored}, expressionContext(item, input, request, index))
			if err != nil {
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
			}
			if destination = strings.TrimSpace(textValue(resolved["destinationKey"], "")); destination == "" {
				return nil, fmt.Errorf("node %q: item %d: the destination key came out empty", ir.Name, request.ItemOffset+index+1)
			}
		}
		if object, isObject := extracted.(map[string]any); isObject && itemOperation == ExtractOperationToBinary {
			if wanted.base64Text {
				extracted = object["dataBase64"]
			} else {
				// The store knows the bytes and their size; the item knows the type.
				object["mimeType"] = firstNonEmpty(meta.MediaType, ref.MediaType)
			}
		}
		fields[destination] = extracted
		output = append(output, workflow.Item{JSON: fields, Binary: item.Binary, Paired: item.Paired})
	}
	return output, nil
}

func extractOperation(raw any) string {
	value := strings.ToLower(strings.TrimSpace(textValue(raw, ExtractOperationPDF)))
	switch value {
	case "extractfrompdf", ExtractOperationPDF, "application/pdf":
		return ExtractOperationPDF
	case ExtractOperationDOCX, docxMediaType:
		return ExtractOperationDOCX
	case "extractfromjson", ExtractOperationJSON:
		return ExtractOperationJSON
	case "extractfromfile", ExtractOperationText, "text/plain":
		return ExtractOperationText
	case ExtractOperationCSV:
		return ExtractOperationCSV
	case ExtractOperationXLSX:
		return ExtractOperationXLSX
	case ExtractOperationODS:
		return ExtractOperationODS
	case ExtractOperationAuto:
		return ExtractOperationAuto
	case strings.ToLower(ExtractOperationToBinary), "binarytopropery":
		// n8n spells it binaryToPropery (no r); both spellings land here.
		return ExtractOperationToBinary
	default:
		return value
	}
}

// extractDelimiter resolves the delimiter for one item, so an expression can
// pick it from the item, and checks what it resolved to.
func extractDelimiter(raw any, ctx expression.Context) (rune, error) {
	if raw == nil {
		return 0, nil
	}
	resolved, err := expression.Resolve(map[string]any{"delimiter": raw}, ctx)
	if err != nil {
		return 0, err
	}
	value := resolved["delimiter"]
	if value == nil {
		return 0, nil
	}
	text, isText := value.(string)
	if !isText {
		return 0, fmt.Errorf("the delimiter must be text, not %T", value)
	}
	return ParseCSVDelimiter(text)
}

// firstBinary is the item's file in the field of this name, or the only file it has.
// Which of several others was meant is not for this to guess.
func firstBinary(item workflow.Item, name string) (workflow.BinaryRef, error) {
	if ref, found := item.Binary[name]; found && ref.ID != "" {
		return ref, nil
	}
	fields := slices.Sorted(maps.Keys(item.Binary))
	switch len(fields) {
	case 0:
		return workflow.BinaryRef{}, fmt.Errorf("has no binary property %q", name)
	case 1:
		if ref := item.Binary[fields[0]]; ref.ID != "" {
			return ref, nil
		}
	}
	return workflow.BinaryRef{}, fmt.Errorf("has no binary property %q; it has %s", name, strings.Join(fields, ", "))
}

func extractBytes(memory *stepMemory, operation string, payload []byte, mediaType string, delimiter rune, wanted extraction) (any, error) {
	switch operation {
	case ExtractOperationCSV:
		// A CSV file has no types: RAW Data reads its text as it is, which
		// is how it is always read.
		payload, err := fileText(memory, payload)
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(payload) && !mostlyUTF8(payload) {
			// Excel's plain "CSV" is saved in the computer's code page. It is
			// Windows-1252 in most of the world; as UTF-8 every letter outside
			// ASCII would be lost.
			if payload, err = decodeFileText(memory, payload, charmap.Windows1252); err != nil {
				return nil, err
			}
		}
		return extractCSVRows(memory, payload, cmp.Or(delimiter, csvDelimiter(payload)), wanted.old)
	case ExtractOperationXLSX:
		return extractXLSXRows(memory, payload, wanted.raw, wanted.old)
	case ExtractOperationODS:
		return extractODSRows(memory, payload, wanted.raw, wanted.old)
	case ExtractOperationDOCX:
		text, _, err := readDocumentText(memory, payload, itemTextTakes(memory))
		if err != nil {
			return nil, err
		}
		return text, nil
	case ExtractOperationToBinary:
		return map[string]any{"dataBase64": base64.StdEncoding.EncodeToString(payload), "mimeType": mediaType}, nil
	}
	if operation == ExtractOperationJSON || strings.Contains(strings.ToLower(mediaType), "json") && operation != ExtractOperationPDF && operation != ExtractOperationText {
		if err := memory.take(runmemory.Unpacked(payload)); err != nil {
			return nil, err
		}
		payload, err := fileText(memory, payload)
		if err != nil {
			return nil, err
		}
		var decoded any
		if err := json.Unmarshal(payload, &decoded); err != nil {
			return nil, fmt.Errorf("the file is not valid JSON: %w", err)
		}
		return decoded, nil
	}
	if operation == ExtractOperationPDF || strings.Contains(strings.ToLower(mediaType), "pdf") {
		text, _, err := readPDFText(memory, payload, itemTextTakes(memory))
		if err != nil {
			return nil, err
		}
		return text, nil
	}
	payload, err := fileText(memory, payload)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(payload) {
		if mostlyUTF8(payload) || bytes.IndexByte(payload, 0) >= 0 {
			return nil, fmt.Errorf("the file is not valid UTF-8 text")
		}
		// An older Windows program saves text in the computer's code page, as
		// Excel does its CSV.
		if payload, err = decodeFileText(memory, payload, charmap.Windows1252); err != nil {
			return nil, err
		}
	}
	return string(payload), nil
}

// itemTextTakes is what so much text takes in an item that is stored.
func itemTextTakes(memory *stepMemory) func(letters int64) int64 {
	return func(letters int64) int64 { return letters + runmemory.Saving(memory.ctx, letters, 1, letters) }
}

// csvDelimiter is what separates the columns of a CSV file whose step does not
// say. Where the comma is the decimal separator, as in Indonesia and much of
// Europe, Excel writes semicolons. Only a first row without a comma is read
// that way, and a quoted heading may hold any of them.
func csvDelimiter(payload []byte) rune {
	quoted, semicolon, tab := false, false, false
	for _, character := range bytes.TrimLeft(payload, "\r\n") {
		switch {
		case character == '"':
			quoted = !quoted
		case quoted:
		case character == ',':
			return ','
		case character == ';':
			semicolon = true
		case character == '\t':
			tab = true
		}
		if character == '\n' && !quoted {
			break
		}
	}
	switch {
	case semicolon:
		return ';'
	case tab:
		return '\t'
	}
	return ','
}

// fileText is a text file's content without the byte order mark some programs
// put in front of it. The mark is no part of the text: left there it became
// part of the first column's name in a CSV file, and made JSON unreadable. A
// mark for UTF-16, as in Excel's "Unicode text", says how to read the rest.
func fileText(memory *stepMemory, payload []byte) ([]byte, error) {
	switch {
	case bytes.HasPrefix(payload, []byte("\xef\xbb\xbf")):
		return payload[3:], nil
	case bytes.HasPrefix(payload, []byte("\xff\xfe")), bytes.HasPrefix(payload, []byte("\xfe\xff")):
		return decodeFileText(memory, payload, unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM))
	}
	return payload, nil
}

// mostlyUTF8 tells UTF-8 with a broken letter or two, such as a file that was cut
// off, from text in a code page, which hardly ever has a whole UTF-8 letter
// outside ASCII. Read as Windows-1252, all of the first's letters would be wrong.
func mostlyUTF8(payload []byte) bool {
	whole, broken := 0, 0
	for at := 0; at < len(payload); {
		letter, size := utf8.DecodeRune(payload[at:])
		switch {
		case letter == utf8.RuneError && size == 1:
			broken++
		case size > 1:
			whole++
		}
		at += size
	}
	return whole > broken
}

// decodeFileText turns a file in another encoding into UTF-8. A byte takes up
// to three there.
func decodeFileText(memory *stepMemory, payload []byte, from encoding.Encoding) ([]byte, error) {
	if err := memory.take(3 * int64(len(payload))); err != nil {
		return nil, err
	}
	text, err := from.NewDecoder().Bytes(payload)
	if err != nil {
		return nil, fmt.Errorf("the file's text cannot be read: %w", err)
	}
	return text, nil
}

// pdfMaxMemory is what reading a PDF may take at the most, about. It holds 100 MB of text.
const pdfMaxMemory = 8 * extractMaxFileBytes

// extractPDFText is the text layer of a PDF, which says itself how far it unpacks. then is
// what so much text takes afterwards. That is asked for with it, and is what the step
// still has in the end, so that a run that has the text can go on.
func extractPDFText(ctx context.Context, payload []byte, then func(letters int64) int64) (text string, asked int64, err error) {
	return extractText(ctx, payload, readPDFText, then)
}

// extractText is the text of a file as read gives it, for a step that holds nothing else.
func extractText(ctx context.Context, payload []byte, read fileTextReader, then func(letters int64) int64) (text string, asked int64, err error) {
	memory := &stepMemory{ctx: ctx, unknown: true}
	err = memory.holding(func() (err error) {
		text, asked, err = read(memory, payload, then)
		return err
	})
	runmemory.Return(ctx, memory.asked-asked)
	return text, asked, err
}

type fileTextReader func(memory *stepMemory, payload []byte, then func(letters int64) int64) (text string, asked int64, err error)

// readDocumentText is readDOCXText with the memory of the text alone kept afterwards.
func readDocumentText(memory *stepMemory, payload []byte, then func(letters int64) int64) (text string, asked int64, err error) {
	before := memory.held
	if text, err = readDOCXText(memory, payload); err != nil {
		return "", 0, err
	}
	return keepText(memory, before, text, then)
}

// readPDFText is extractPDFText for a step that holds more than the PDF.
func readPDFText(memory *stepMemory, payload []byte, then func(letters int64) int64) (text string, asked int64, err error) {
	before := memory.held
	text, err = pdf.Text(payload, pdf.Limits{GoOn: memory.ctx.Err, Grow: func(bytes int64) error {
		if memory.held-before+bytes > pdfMaxMemory {
			return fmt.Errorf("the PDF unpacks to more text than can be read from one file; split it into smaller files")
		}
		return memory.take(bytes)
	}})
	var unreadable *pdf.OpenError
	if errors.As(err, &unreadable) {
		return "", 0, fmt.Errorf("the PDF could not be opened (text-layer PDFs only; scanned pages need OCR, which this node does not run): %w", unreadable.Unwrap())
	}
	if err != nil {
		return "", 0, err
	}
	return keepText(memory, before, text, then)
}

// keepText lets go of what was held since before but for what the text takes.
func keepText(memory *stepMemory, before int64, text string, then func(letters int64) int64) (_ string, asked int64, err error) {
	asked = then(int64(len(text)))
	err = memory.take(max(0, before+asked-memory.held))
	if tooMuch := (*runmemory.TooMuch)(nil); errors.As(err, &tooMuch) {
		// The text may fit all the same, and a later step may not need all of it.
		return text, memory.held - before, nil
	}
	if err != nil {
		return "", 0, err
	}
	memory.letGo(memory.held - before - asked)
	return text, asked, nil
}

// extractCSVRows reads a CSV file the way n8n's CSV operation does: the first
// row names the columns, every row after becomes one item with the column
// names as its fields. A ragged row pads with empty strings rather than
// failing the whole file, because a trailing separator on the header line is
// common in exported data. A zero delimiter reads commas.
func extractCSVRows(memory *stepMemory, payload []byte, delimiter rune, old bool) (any, error) {
	source := &csvSource{memory: memory, from: bytes.NewReader(payload), delimiter: string(cmp.Or(delimiter, ','))}
	reader := csv.NewReader(source)
	reader.FieldsPerRecord = -1
	if delimiter != 0 {
		reader.Comma = delimiter
	}
	// A short row takes many times its text, so the rows are counted as they
	// are read and the records before they are made.
	pieces := inPieces{memory: memory}
	var rows [][]string
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the file is not valid CSV: %w", err)
		}
		source.fields = 0
		if err := pieces.take(spreadsheetRowBytes + int64(len(row))*(spreadsheetCellBytes+csvCellBytes)); err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	memory.letGo(source.asked)
	cells := textCells(rows)
	if err := gatherRecords(memory, cells); err != nil {
		return nil, err
	}
	return spreadsheetRecords(cells, false, old), nil
}

// csvSource is a CSV file whose rows are read whole, which takes many times the length
// of one with many fields. It asks for that as such a row is read.
type csvSource struct {
	memory    *stepMemory
	from      io.Reader
	delimiter string
	// fields are those of the row that is read, and asked is what the longest took.
	fields, asked int64
}

func (source *csvSource) Read(into []byte) (int, error) {
	count, err := source.from.Read(into)
	source.fields += int64(bytes.Count(into[:count], []byte(source.delimiter)))
	if more := source.fields*csvFieldBytes - source.asked; more > askedAtOnce {
		if refused := source.memory.take(more); refused != nil {
			return 0, refused
		}
		source.asked += more
	}
	return count, err
}

// extractXLSXRows reads the first worksheet of an .xlsx file into the same
// one-item-per-row shape as CSV. The format is a zip of XML parts; only the
// shared strings and the first sheet are read, which is all a data extract
// needs. A cell is placed by its reference (A1, C2), since a workbook leaves
// empty cells out of the file. By default a cell comes out as the text of the
// value it stores, not as the sheet formats it (a percentage is its fraction),
// and a date in ISO form, or as its serial number with old on. With raw on,
// a number comes out as a number, a date as its serial number and a boolean as
// true or false, which is what n8n's RAW Data option gives.
func extractXLSXRows(memory *stepMemory, payload []byte, raw, old bool) (any, error) {
	archive, err := openZip(memory, payload)
	if err != nil {
		return nil, fmt.Errorf("the file is not a valid XLSX workbook: %w", err)
	}
	shared, err := xlsxSharedStrings(memory, archive)
	if err != nil {
		return nil, err
	}
	var dates xlsxDates
	if !raw && !old {
		if dates, err = xlsxReadDates(memory, archive); err != nil {
			return nil, err
		}
	}
	sheet, err := xlsxFirstSheet(memory, archive)
	if err != nil {
		return nil, err
	}
	decoder := newPartReader(memory, sheet)
	var rows [][]sheetCell
	var current []sheetCell
	var cellText strings.Builder
	inCell := false
	inText := false // inside the value, or a run of the text kept in the cell
	readings := 0   // depth inside rPh, as in the shared strings
	cellType, cellStyle := "", ""
	cellColumn := -1
	cells := 0
	pieces := inPieces{memory: memory}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the workbook's first sheet is not readable: %w", err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			switch element.Name.Local {
			case "row":
				current = nil
			case "c":
				inCell = true
				cellText.Reset()
				cellType, cellStyle = "", ""
				cellColumn = -1
				for _, attribute := range element.Attr {
					switch attribute.Name.Local {
					case "t":
						cellType = attribute.Value
					case "s":
						cellStyle = attribute.Value
					case "r":
						cellColumn = xlsxColumnIndex(attribute.Value)
					}
				}
			case "v", "t":
				inText = inCell && readings == 0
			case "rPh":
				readings++
			}
		case xml.EndElement:
			switch element.Name.Local {
			case "v", "t":
				inText = false
			case "rPh":
				readings--
			case "c":
				inCell = false
				text := cellText.String()
				if cellType != "inlineStr" && cellType != "str" {
					text = strings.TrimSpace(text)
				}
				cell := xlsxReadCell(cellType, text, shared)
				if number, isNumber := cell.value.(float64); isNumber && cellType != "d" {
					if date, isDate := dates.text(cellStyle, number); isDate {
						cell.text = date
					}
				}
				if (cellType == "" || cellType == "n") && !cell.typed && cell.text == "" {
					// A cell with no value, as Excel writes for a styled
					// empty cell, holds nothing SheetJS reads: it reads
					// as one the file left out.
					cell.gap = true
				}
				if cells++; cells > xlsxMaxCells {
					return nil, errXLSXTooManyCells()
				}
				before := len(current)
				switch {
				case cellColumn < 0:
					// A cell with no reference, or one past the last
					// column, follows the one before it.
					current = append(current, cell)
				case cellColumn < len(current):
					// A cell repeated or out of order takes its own
					// column, as a later write over an earlier one.
					current[cellColumn] = cell
				default:
					// A cell placed past the ones before it has empty
					// cells before it that the file left out.
					if cells += cellColumn - len(current); cells > xlsxMaxCells {
						return nil, errXLSXTooManyCells()
					}
					for len(current) < cellColumn {
						current = append(current, sheetCell{gap: true})
					}
					current = append(current, cell)
				}
				if err := pieces.take(int64(len(current)-before) * spreadsheetCellBytes); err != nil {
					return nil, err
				}
			case "row":
				// Every row counts, even an empty one, since each becomes
				// a record as wide as the header.
				if cells++; cells > xlsxMaxCells {
					return nil, errXLSXTooManyCells()
				}
				if err := pieces.take(spreadsheetRowBytes); err != nil {
					return nil, err
				}
				rows = append(rows, current)
			}
		case xml.CharData:
			if inText {
				cellText.Write(element)
			}
		}
	}
	rows = xlsxDropLeadingColumns(rows)
	// Every record has a field for every column the header spans, so a
	// header far to the right over many short rows expands to far more
	// than the file holds.
	if spreadsheetRecordCells(rows) > xlsxMaxCells {
		return nil, errXLSXTooManyCells()
	}
	if err := gatherRecords(memory, rows); err != nil {
		return nil, err
	}
	return spreadsheetRecords(rows, raw, old), nil
}

// xlsxMaxCells caps the cells a sheet may spread over, empty ones included,
// since a cell reference far to the right (XFD1) stands for every empty cell
// before it. It also caps the fields the records read from the sheet hold.
const xlsxMaxCells = 5_000_000

// xlsxMaxColumn is the zero-based index of a sheet's last column, XFD.
const xlsxMaxColumn = 16383

func errXLSXTooManyCells() error {
	return fmt.Errorf("the workbook's first sheet spreads over more than %d cells, more than Extract From File reads", xlsxMaxCells)
}

// xlsxColumnIndex reads the column of a cell reference such as C12 as a
// zero-based index, or -1 when the reference has no column letters or names a
// column past XFD, the last one a sheet has; the reader places such a cell
// after the one before it, as it does a cell with no reference.
func xlsxColumnIndex(reference string) int {
	column := 0
	letters := 0
	for _, character := range reference {
		if character >= 'a' && character <= 'z' {
			character -= 'a' - 'A'
		}
		if character < 'A' || character > 'Z' {
			break
		}
		column = column*26 + int(character-'A'+1)
		letters++
		if letters > 3 {
			// Excel's last column is XFD.
			return -1
		}
	}
	if letters == 0 || column-1 > xlsxMaxColumn {
		return -1
	}
	return column - 1
}

// xlsxReadCell reads one cell from its type attribute and the text of its value.
// The typed value is what n8n's RAW Data option gives: a number cell is a
// number (a date is a number with a date format, so it stays its serial
// number), a boolean cell true or false, an ISO date cell its serial number,
// an error cell nothing (#NULL! is null and the others empty, as n8n's reader
// drops them), and text is text.
func xlsxReadCell(cellType, text string, shared []string) sheetCell {
	switch cellType {
	case "s":
		if index, err := strconv.Atoi(text); err == nil && index >= 0 && index < len(shared) {
			text = shared[index]
		}
		return sheetCell{text: text}
	case "b":
		switch text {
		case "1":
			return sheetCell{text: text, value: true, typed: true}
		case "0":
			return sheetCell{text: text, value: false, typed: true}
		}
	case "e":
		if text == "#NULL!" {
			return sheetCell{text: text, value: nil, typed: true}
		}
		return sheetCell{text: text, value: "", typed: true}
	case "d":
		if serial, ok := spreadsheetDateSerial(text); ok {
			return sheetCell{text: text, value: serial, typed: true}
		}
	case "", "n":
		if text == "" {
			return sheetCell{}
		}
		if number, err := strconv.ParseFloat(text, 64); err == nil && !math.IsInf(number, 0) && !math.IsNaN(number) {
			return sheetCell{text: text, value: number, typed: true}
		}
	}
	return sheetCell{text: text}
}

// xlsxSharedStrings reads the workbook's shared string table, which is where
// text cells are stored.
func xlsxSharedStrings(memory *stepMemory, archive *zip.Reader) ([]string, error) {
	file, found := findZipFile(archive, "xl/sharedStrings.xml")
	if !found {
		return nil, nil
	}
	data, err := readZipFile(memory, file)
	if err != nil {
		return nil, fmt.Errorf("the workbook's shared strings are not readable: %w", err)
	}
	decoder := newPartReader(memory, data)
	pieces := inPieces{memory: memory}
	var table []string
	var builder strings.Builder
	inside := false
	readings := 0 // depth inside rPh, how a Japanese cell's text is pronounced
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the workbook's shared strings are not readable: %w", err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			switch element.Name.Local {
			case "si":
				inside = true
				builder.Reset()
			case "rPh":
				readings++
			}
		case xml.EndElement:
			switch element.Name.Local {
			case "si":
				inside = false
				if err := pieces.take(sharedStringBytes); err != nil {
					return nil, err
				}
				table = append(table, builder.String())
			case "rPh":
				readings--
			}
		case xml.CharData:
			if inside && readings == 0 {
				builder.Write(element)
			}
		}
	}
	return table, nil
}

// xlsxFirstSheet finds the first worksheet part. The workbook's own manifest
// maps sheet names to parts, and sheet1.xml is the first entry in every
// producer this import has to read; falling back to any xl/worksheets part
// covers the rest.
func xlsxFirstSheet(memory *stepMemory, archive *zip.Reader) ([]byte, error) {
	if file, found := findZipFile(archive, "xl/worksheets/sheet1.xml"); found {
		return readZipFile(memory, file)
	}
	for _, file := range archive.File {
		if strings.HasPrefix(file.Name, "xl/worksheets/") && strings.HasSuffix(file.Name, ".xml") {
			return readZipFile(memory, file)
		}
	}
	return nil, fmt.Errorf("the workbook has no worksheet")
}

// openZip opens a workbook. The list of its parts has no limit, so it is asked for.
func openZip(memory *stepMemory, payload []byte) (*zip.Reader, error) {
	directory := &zipDirectory{ReaderAt: bytes.NewReader(payload), take: memory.take}
	archive, err := zip.NewReader(directory, int64(len(payload)))
	directory.read = true
	return archive, err
}

// partReader reads the elements of a workbook's part. An element takes many times its
// length when it has many attributes or is deep inside of others, and so does a long
// text, so it asks for what such a one takes.
type partReader struct {
	memory  *stepMemory
	decoder *xml.Decoder
	part    []byte
	at      int
	inTag   bool
	// token is what the token that is read takes, open what the elements around it do,
	// and asked the most that these were together.
	token, open, asked int64
}

func newPartReader(memory *stepMemory, part []byte) *partReader {
	reader := &partReader{memory: memory, part: part}
	reader.decoder = xml.NewDecoder(reader)
	return reader
}

func (reader *partReader) Token() (xml.Token, error) {
	reader.token = 0
	token, err := reader.decoder.Token()
	switch token.(type) {
	case xml.StartElement:
		reader.open += openElementBytes
	case xml.EndElement:
		reader.open -= openElementBytes
	}
	return token, err
}

// ReadByte is what the decoder calls.
func (reader *partReader) ReadByte() (byte, error) {
	if reader.at == len(reader.part) {
		return 0, io.EOF
	}
	next := reader.part[reader.at]
	reader.at++
	switch next {
	case '<':
		reader.inTag = true
	case '>':
		reader.inTag = false
	}
	if reader.inTag {
		reader.token += tagBytes
	} else {
		reader.token += textBytes
	}
	if more := reader.token + reader.open - reader.asked; more > askedAtOnce {
		if err := reader.memory.take(more); err != nil {
			return 0, err
		}
		reader.asked += more
	}
	return next, nil
}

func (reader *partReader) Read(into []byte) (int, error) {
	for count := range into {
		next, err := reader.ReadByte()
		if err != nil {
			return count, err
		}
		into[count] = next
	}
	return len(into), nil
}

func findZipFile(archive *zip.Reader, name string) (*zip.File, bool) {
	for _, file := range archive.File {
		if file.Name == name {
			return file, true
		}
	}
	return nil, false
}

// xlsxMaxPartBytes caps what one workbook part may unpack to. A workbook's
// XML compresses well, often ten to one, but the parts this node reads are the
// shared strings and one sheet, and an input file is already capped at
// extractMaxFileBytes; four times that cap leaves room for any honest
// workbook the node can take, and stops a small file named .xlsx from
// unpacking into gigabytes of memory.
const xlsxMaxPartBytes = 4 * extractMaxFileBytes

// errZipPartTooLarge reports a workbook part that unpacks past the cap.
func errZipPartTooLarge(name string) error {
	return fmt.Errorf("the part %q of the file unpacks to more than %d MiB, the most that is read from one",
		name, xlsxMaxPartBytes>>20)
}

// readZipFile reads one part of a workbook, refusing one that says it unpacks
// past xlsxMaxPartBytes before inflating it, and one that unpacks past it
// while saying otherwise.
func readZipFile(memory *stepMemory, file *zip.File) ([]byte, error) {
	if file.UncompressedSize64 > xlsxMaxPartBytes {
		return nil, errZipPartTooLarge(file.Name)
	}
	handle, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	data, err := io.ReadAll(&inPieces{memory: memory, source: io.LimitReader(handle, xlsxMaxPartBytes+1)})
	if err != nil {
		return nil, err
	}
	if len(data) > xlsxMaxPartBytes {
		return nil, errZipPartTooLarge(file.Name)
	}
	return data, nil
}

// xlsxDropLeadingColumns drops the columns left of the first one any row
// holds a value in. SheetJS reads a sheet from its first used column, so a
// table that starts at column B has no field for column A.
func xlsxDropLeadingColumns(rows [][]sheetCell) [][]sheetCell {
	first := -1
	for _, row := range rows {
		for index, cell := range row {
			if first >= 0 && index >= first {
				break
			}
			if !cell.gap {
				first = index
				break
			}
		}
	}
	if first <= 0 {
		return rows
	}
	for index, row := range rows {
		if len(row) <= first {
			rows[index] = nil
			continue
		}
		rows[index] = row[first:]
	}
	return rows
}
