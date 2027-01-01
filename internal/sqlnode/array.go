package sqlnode

import (
	"github.com/jackc/pgx/v5/pgtype"
)

// ArrayValues reads the text of a PostgreSQL array as a list, nested as the
// array is, with each element given by element and a NULL as nil. It answers
// false for a text that is no array.
func ArrayValues(text string, element func(string) any) ([]any, bool) {
	var array pgtype.Array[*string]
	// Every array is written alike, so one of text reads them all.
	if err := pgtype.NewMap().Scan(pgtype.TextArrayOID, pgtype.TextFormatCode, []byte(text), &array); err != nil || !array.Valid {
		return nil, false
	}
	if len(array.Dims) == 0 {
		return []any{}, true
	}
	return nestedArray(array.Elements, array.Dims, element), true
}

func nestedArray(elements []*string, dimensions []pgtype.ArrayDimension, element func(string) any) []any {
	length := int(dimensions[0].Length)
	list := make([]any, length)
	for index := range list {
		if len(dimensions) > 1 {
			size := len(elements) / length
			list[index] = nestedArray(elements[index*size:(index+1)*size], dimensions[1:], element)
		} else if elements[index] != nil {
			list[index] = element(*elements[index])
		}
	}
	return list
}
