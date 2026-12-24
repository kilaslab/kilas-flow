package n8n

import (
	"slices"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datetime"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// This file is about the zone n8n's Date & Time writes a formatted date in,
// which is the one operation that does not simply use the workflow's.
//
// Version 2 keeps a value that is a DateTime already in the zone it has, the
// workflow's, and writes a text or a number in UTC, or in the offset the text
// names. Its switch, Use Workflow Timezone, moves those to the workflow's zone.
// Version 1 writes in the n8n process's own zone until the node names one.

// formatDateZone is the zone an imported Format a Date works in. layout is the
// format as n8n writes it.
func formatDateZone(node Node, options map[string]any, layout string) (any, []Unsupported) {
	date := node.Parameters["date"]
	var issues []Unsupported
	switch chosen := constantOrMarker(options["timezone"]).(type) {
	case bool:
		if chosen {
			return workflowZoneOf(node), nil
		}
	case string:
		switch strings.TrimSpace(chosen) {
		case "true":
			return workflowZoneOf(node), nil
		case "", "false":
		default:
			// A zone's name, from an older export of this server's.
			return chosen, nil
		}
	case map[string]any:
		if !isDateTimeExpression(date) {
			return "UTC", []Unsupported{{
				Severity: SeverityLossy, Field: "options.timezone",
				Reason: "whether this date is written in the workflow's zone comes from an expression in n8n; here it is written in UTC. " +
					"Set Timezone to the zone you need",
			}}
		}
	}
	if isDateTimeExpression(date) {
		return workflowZoneOf(node), nil
	}
	if namesAnotherOffset(date) && writesItsZone(layout) {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "options.timezone",
			Reason: "this step writes its date in UTC, as in n8n, but n8n keeps the offset of a date that has one, such as +07:00. " +
				"Set Timezone if your dates have one",
		})
	}
	return "UTC", issues
}

// processZoneIssue is about a version 1 node that names no zone, which n8n
// writes in the zone its process runs in. A workflow that names none either has
// its server's on both sides.
func processZoneIssue(node Node, layout any) []Unsupported {
	text, fixed := layout.(string)
	if node.workflowZone == "" || !namesItsInstant(node.Parameters["value"]) || fixed && !writesItsZone(text) {
		return nil
	}
	return []Unsupported{{Severity: SeverityLossy, Field: "options.toTimezone", Reason: "n8n wrote this date in the time zone its server " +
		"runs in, because the node names none; here it is written in the workflow's, " + node.workflowZone + ". Set Timezone if that server ran in another"}}
}

// namesAnotherOffset reports a date that may carry an offset other than UTC's.
func namesAnotherOffset(date any) bool {
	fixed, constant := constantValue(fromN8NValue(date))
	if !constant {
		return true
	}
	instant, err := datetime.Parse(fixed, time.UTC)
	if err != nil {
		return false
	}
	_, offset := instant.Zone()
	return offset != 0
}

// namesItsInstant reports a date that may be the same moment wherever it is
// read, which another zone then writes differently. One without an offset is
// read and written in one zone and comes out as it went in.
func namesItsInstant(date any) bool {
	fixed, constant := constantValue(fromN8NValue(date))
	if !constant {
		return true
	}
	here, err := datetime.Parse(fixed, time.UTC)
	if err != nil {
		return false
	}
	elsewhere, _ := datetime.Parse(fixed, time.FixedZone("", 3600))
	return here.Equal(elsewhere)
}

// writesItsZone reports a Luxon layout that writes one moment differently in
// two zones, which Unix seconds do not.
func writesItsZone(layout string) bool {
	if strings.HasPrefix(layout, "=") {
		return true
	}
	// The last evening of a year, and the next one's morning half an hour off.
	moment := time.Date(2026, time.December, 31, 20, 4, 0, 0, time.UTC)
	return datetime.Format(moment, layout) != datetime.Format(moment.In(time.FixedZone("", 7*3600+1800)), layout)
}

// dateTimeMakers are the DateTime functions that answer one in the workflow's
// zone, and dateTimeKeepers the methods that keep it there. The text toISO
// writes names the zone's offset.
var (
	dateTimeMakers = []string{"now", "local", "fromISO", "fromMillis", "fromSeconds", "fromFormat", "fromSQL", "fromRFC2822", "fromHTTP",
		"fromObject", "fromJSDate"}
	dateTimeKeepers = []string{"plus", "minus", "set", "startOf", "endOf", "beginningOf", "endOfMonth", "setLocale", "toISO"}
)

// isDateTimeExpression reports an n8n value that is plainly a DateTime in the
// workflow's zone: $now, $today or one DateTime makes, moved at most. Anything
// else, one that names a zone of its own included, is not plain.
func isDateTimeExpression(value any) bool {
	text, _ := value.(string)
	text, marked := strings.CutPrefix(text, "=")
	text = strings.TrimSpace(text)
	if !marked || !strings.HasPrefix(text, "{{") || !strings.HasSuffix(text, "}}") {
		return false
	}
	bodies, err := expression.Bodies(text)
	if err != nil || len(bodies) != 1 {
		return false
	}
	rest := strings.TrimSpace(bodies[0])
	if after, isNow := strings.CutPrefix(rest, "$now"); isNow {
		rest = after
	} else if after, isToday := strings.CutPrefix(rest, "$today"); isToday {
		rest = after
	} else if after, made := strings.CutPrefix(rest, "DateTime"); made {
		name, arguments, next, called := cutCall(after)
		if !called || !slices.Contains(dateTimeMakers, name) || strings.Contains(strings.ToLower(arguments), "zone") {
			return false
		}
		rest = next
	} else {
		return false
	}
	for rest = strings.TrimSpace(rest); rest != ""; rest = strings.TrimSpace(rest) {
		name, arguments, next, called := cutCall(rest)
		if !called || !slices.Contains(dateTimeKeepers, name) || strings.Contains(strings.ToLower(arguments), "zone") {
			return false
		}
		rest = next
	}
	return true
}

// cutCall takes one `.name(arguments)` off the start of an expression.
func cutCall(text string) (name, arguments, rest string, called bool) {
	text, dotted := strings.CutPrefix(strings.TrimSpace(text), ".")
	open := strings.IndexByte(text, '(')
	if !dotted || open < 0 {
		return "", "", "", false
	}
	depth, quote := 0, byte(0)
	for index := open; index < len(text); index++ {
		character := text[index]
		switch {
		case quote != 0:
			if character == '\\' {
				index++
			} else if character == quote {
				quote = 0
			}
		case character == '\'' || character == '"' || character == '`':
			quote = character
		case character == '(':
			depth++
		case character == ')':
			if depth--; depth == 0 {
				return strings.TrimSpace(text[:open]), text[open+1 : index], text[index+1:], true
			}
		}
	}
	return "", "", "", false
}

// writesUTCInN8N reports a Format a Date step in UTC, which n8n's node writes in
// when nothing is said.
func writesUTCInN8N(parameters map[string]any) bool {
	zone := strings.TrimSpace(stringParameter(parameters, "timezone"))
	return stringParameter(parameters, "operation") == "formatDate" && (zone == "" || strings.EqualFold(zone, "UTC")) &&
		!isDateTimeExpression(toN8NValue(parameters["date"]))
}

// dateZoneToN8N writes the zone a Date & Time step works in. n8n's node names
// one for the current date alone and works in the workflow's otherwise, which
// Format a Date asks for with a switch.
func dateZoneToN8N(node workflow.Node, operation string, parameters map[string]any) []Lossy {
	zone := defaultString(strings.TrimSpace(stringParameter(node.Parameters, "timezone")), "UTC")
	ofTheWorkflow := zone == "="+workflowZoneExpression
	switch {
	case writesUTCInN8N(node.Parameters):
		return nil
	case operation == "getCurrentDate":
		if !ofTheWorkflow {
			parameters["options"] = map[string]any{"timezone": zone}
		}
		return nil
	case operation == "formatDate" && !strings.EqualFold(zone, "UTC"):
		parameters["options"] = map[string]any{"timezone": true}
	}
	if ofTheWorkflow {
		return nil
	}
	return []Lossy{{Severity: SeverityLossy, NodeName: node.Name, Field: "timezone", Reason: "this step works in the time zone " + shownText(zone) +
		", and in n8n it works in the workflow's; set that one in the workflow's settings there"}}
}
