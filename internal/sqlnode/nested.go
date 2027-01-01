package sqlnode

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/kilaslab/kilas-flow/internal/plainjson"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// nested reads the columns of a result that hold JSON or a list, for a caller
// that asked for what is in them (Limits.Nested). It has one reader for the name
// of each such column, and goes over a row that is otherwise ready, so that a
// query answers the same whichever way it was sent.
type nested map[string]func(text string) (any, error)

// nestedColumns is nil for a result without such a column.
func nestedColumns(driver Driver, columnTypes map[string]string) nested {
	var columns nested
	var types *pgtype.Map
	for column, name := range columnTypes {
		var read func(string) (any, error)
		switch {
		case name == "JSON" || name == "JSONB":
			read = jsonReader()
		case driver == DriverPostgres && strings.HasPrefix(name, "_"):
			if types == nil {
				types = pgtype.NewMap()
			}
			read = listReader(types, strings.ToLower(name))
		}
		if read == nil {
			continue
		}
		if columns == nil {
			columns = nested{}
		}
		columns[column] = read
	}
	return columns
}

func (columns nested) unpack(ctx context.Context, row map[string]any) error {
	for column, read := range columns {
		text, ok := row[column].(string)
		if !ok {
			continue
		}
		// Read, a text can take thirty times its length. That is asked for before.
		back, err := runmemory.Borrow(ctx, unpackedLarge(text))
		if err != nil {
			return err
		}
		if value, err := read(text); err == nil {
			row[column] = value
		}
		back()
	}
	return nil
}

// unpackedLarge is 0 for a small text, which Gatherer counts once it is read.
func unpackedLarge(text string) int64 {
	if len(text) < 64<<10 {
		return 0
	}
	return runmemory.Unpacked(text)
}

func jsonReader() func(string) (any, error) {
	var texts plainjson.Texts
	return func(text string) (any, error) { return texts.UnmarshalExact([]byte(text)) }
}

// listReader reads the array type of this name. Its elements are what a column of
// their type gives. The arrays of an enum or another type that somebody defined have
// no name that the driver knows, and stay text.
func listReader(types *pgtype.Map, name string) func(string) (any, error) {
	list, known := types.TypeForName(name)
	if !known {
		return nil
	}
	codec, ok := list.Codec.(*pgtype.ArrayCodec)
	if !ok {
		return nil
	}
	element := codec.ElementType
	between := codec.Delimiter
	if between == 0 {
		between = ','
	}
	read, unpack := readerFor(types, pgconn.FieldDescription{DataTypeOID: element.OID, Format: pgtype.TextFormatCode}), jsonReader()
	return func(text string) (any, error) {
		return readList(text, between, func(text string) (any, error) {
			value, err := read([]byte(text))
			if err != nil {
				return nil, err
			}
			value = normalize(DriverPostgres, value)
			if json, ok := value.(string); ok && (element.OID == pgtype.JSONOID || element.OID == pgtype.JSONBOID) {
				return unpack(json)
			}
			return value, nil
		})
	}
}

var errNoList = errors.New("not the text of an array")

// readList reads PostgreSQL's text for an array: {1,NULL,3}, {{"a b","c,d"},{e,f}},
// and [0:1]={1,2} where it doesn't begin at 1.
func readList(text string, between byte, element func(string) (any, error)) (any, error) {
	if strings.HasPrefix(text, "[") {
		_, text, _ = strings.Cut(text, "=")
	}
	list, rest, err := readLevel(text, between, element)
	if err != nil {
		return nil, err
	}
	if rest != "" {
		return nil, errNoList
	}
	return list, nil
}

// readLevel reads one pair of braces and answers what comes after it. The server
// nests no deeper than six.
func readLevel(text string, between byte, element func(string) (any, error)) (list []any, rest string, err error) {
	if !strings.HasPrefix(text, "{") {
		return nil, "", errNoList
	}
	list, text = []any{}, text[1:]
	if strings.HasPrefix(text, "}") {
		return list, text[1:], nil
	}
	for {
		var value any
		switch {
		case text == "":
			return nil, "", errNoList
		case text[0] == '{':
			value, text, err = readLevel(text, between, element)
		case text[0] == '"':
			var quoted string
			if quoted, text, err = readQuoted(text[1:]); err == nil {
				value, err = element(quoted)
			}
		default:
			end := 0
			for end < len(text) && text[end] != between && text[end] != '}' {
				end++
			}
			if plain := text[:end]; plain != "NULL" {
				value, err = element(plain)
			}
			text = text[end:]
		}
		if err != nil {
			return nil, "", err
		}
		list = append(list, value)
		switch {
		case text == "":
			return nil, "", errNoList
		case text[0] == '}':
			return list, text[1:], nil
		case text[0] != between:
			return nil, "", errNoList
		}
		text = text[1:]
	}
}

// readQuoted reads up to the closing quote. A backslash stands before a quote or
// another backslash.
func readQuoted(text string) (content, rest string, err error) {
	end := strings.IndexAny(text, `"\`)
	if end >= 0 && text[end] == '"' {
		return text[:end], text[end+1:], nil
	}
	var made strings.Builder
	for at := 0; at < len(text); at++ {
		switch text[at] {
		case '"':
			return made.String(), text[at+1:], nil
		case '\\':
			if at++; at == len(text) {
				return "", "", errNoList
			}
		}
		made.WriteByte(text[at])
	}
	return "", "", errNoList
}
