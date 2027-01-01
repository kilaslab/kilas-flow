package nodes

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/sqlbuild"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
)

// isoMoment is a date and a time with its offset, as this node reads a date and as an
// expression writes one.
var isoMoment = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,9})?(Z|[+-]\d\d:\d\d)$`)

// dates is what gives a column of the statement's table a date in the form that its
// database takes for it. That is mysqlDate on MySQL. On PostgreSQL it is only the day of a
// `new Date()` for a DATE, which as text is the day in UTC. The table's columns are only
// asked for where a value is a date.
func (columns *newColumns) dates(ctx context.Context, parameters map[string]any) func(column string, value any, compared bool) any {
	mysql := columns.executor.driver == sqlnode.DriverMySQL
	return func(name string, value any, compared bool) any {
		made, isJSDate := value.(expression.JSDate)
		if !isJSDate && !mysql {
			return value
		}
		if _, isDate := expression.DateOf(value); !isDate && !isJSDate {
			if text, isText := value.(string); !isText || !isoMoment.MatchString(text) {
				return value
			}
		}
		table := columns.must(ctx, strings.TrimSpace(locatorText(parameters["schema"])), strings.TrimSpace(locatorText(parameters["table"])))
		for _, column := range table {
			// MySQL does not tell the names of columns apart by their case.
			if column.Name != name && !(mysql && strings.EqualFold(column.Name, name)) {
				continue
			}
			isDay := strings.EqualFold(column.DataType, "date")
			switch {
			case isJSDate && isDay && mysql:
				value = made.At
			case isJSDate && isDay:
				return made.At.Format(time.DateOnly)
			case isJSDate:
				value = made.Text
			}
			if !mysql {
				return value
			}
			value = mysqlDate(column.DataType, value, compared)
			if text, isText := value.(string); isText && column.NoOffsets && isoMoment.MatchString(text) &&
				(strings.EqualFold(column.DataType, "datetime") || strings.EqualFold(column.DataType, "timestamp")) {
				// The same moment without its offset, as {{ $now }} is stored.
				if at, err := time.Parse(time.RFC3339Nano, text); err == nil && at.Year() >= 1000 {
					return at
				}
			}
			return value
		}
		return value
	}
}

// jsDateText is a `new Date()` that no column needed as a day, as the text that it is
// everywhere else, and any other value as it is.
func jsDateText(value any) any {
	if made, isJSDate := value.(expression.JSDate); isJSDate {
		return made.Text
	}
	return value
}

// mysqlDate is a date as a column of this type takes it, and any other value as it is.
//
// The driver reads a date column as UTC and writes a time in UTC. MySQL itself refuses the
// text of one, "2026-12-28T07:30:00Z", so a row that was read could not be written back.
// For a DATETIME or a TIMESTAMP that text is the time again, and so the same wall clock,
// whatever time zone the session is in.
//
// A DATE has no time and no zone. It gets the day that is written in the value: midnight in
// Jakarta is 17:00 UTC of the day before, and today was stored as yesterday. A time in UTC
// other than midnight stays as it is, and MySQL refuses it: which day it is depends on where
// one asks. A DATE that is only compared with a moment keeps the moment's time: what was due
// today is before now.
func mysqlDate(dataType string, value any, compared bool) any {
	at, isDate := expression.DateOf(value)
	utc := false
	if !isDate {
		text, isText := value.(string)
		if !isText || !isoMoment.MatchString(text) {
			return value
		}
		parsed, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			return value
		}
		at, utc = parsed, strings.HasSuffix(text, "Z")
	}
	if at.Year() < 1000 || at.Year() > 9999 {
		// Outside of what MySQL stores. The driver would write the first of them as 0000-00-00.
		return value
	}
	switch strings.ToLower(dataType) {
	case "date":
		midnight := at.Format("15:04:05.999999999") == "00:00:00"
		switch {
		case utc && !midnight:
			return value
		case compared && !midnight:
			return at.Format("2006-01-02 15:04:05.999999")
		}
		return at.Format(time.DateOnly)
	case "datetime", "timestamp":
		if utc {
			return at
		}
	}
	return value
}

// compareDates gives the conditions of a statement their dates as the columns take them.
func (options sqlOptions) compareDates(where []sqlbuild.Comparison) {
	if options.dates == nil {
		return
	}
	for index, row := range where {
		if row.Operator != "like" && row.Operator != "ilike" {
			where[index].Value = options.dates(row.Column, row.Value, true)
		}
	}
}
