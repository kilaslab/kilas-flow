package nodes

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// plainNumber is a text that can only be a number: 12500, -3.25 or 1e6. Not 0812, which is
// the start of a phone number.
var plainNumber = regexp.MustCompile(`^[+-]?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]{1,3})?$`)

// plainNumberText reads such a text. 1.500 is not one: it can be 1.5 or 1500.
func plainNumberText(value any) (float64, bool) {
	text, isText := value.(string)
	if text = strings.TrimSpace(text); !isText || !plainNumber.MatchString(text) || thousandsOrNot.MatchString(text) {
		return 0, false
	}
	number, err := strconv.ParseFloat(text, 64)
	return number, err == nil && !math.IsInf(number, 0)
}

// summaryTexts is what a summary does with numbers that are text, as every value in a CSV
// file is.
type summaryTexts struct {
	// old leaves them out of a sum, as up to 0.1.0.
	old bool
	// left are the columns that left a text out, in their order.
	left []*leftOut
}

type leftOut struct {
	column  summarizeColumn
	count   int
	example string
	// compared is set where the texts are in the result, in the order of texts.
	compared bool
}

func (texts *summaryTexts) number(value any) (float64, bool) {
	if number, ok := numericValue(value); ok || texts.old {
		return number, ok
	}
	return plainNumberText(value)
}

// skips reports an empty cell of a CSV file, which was the Min of its column.
func (texts *summaryTexts) skips(value any) bool {
	text, isText := value.(string)
	return !texts.old && isText && strings.TrimSpace(text) == ""
}

// compare orders two values for Min and Max.
func (texts *summaryTexts) compare(left, right any) int {
	leftNumber, leftIsNumber := texts.number(left)
	rightNumber, rightIsNumber := texts.number(right)
	if leftIsNumber && rightIsNumber {
		return compareValues(leftNumber, rightNumber)
	}
	return compareValues(left, right)
}

// leaveOut counts a text that a sum did not take. An empty one is no value.
func (texts *summaryTexts) leaveOut(column summarizeColumn, value any) {
	text, isText := value.(string)
	if !isText || strings.TrimSpace(text) == "" {
		return
	}
	for _, left := range texts.left {
		if left.column == column {
			left.count++
			return
		}
	}
	texts.left = append(texts.left, &leftOut{column: column, count: 1, example: text})
}

// unclear counts a Min or Max of texts such as 1.500, which as text comes after 12.500.
func (texts *summaryTexts) unclear(column summarizeColumn, value any) {
	if text, isText := value.(string); isText && !texts.old && thousandsOrNot.MatchString(strings.TrimSpace(text)) {
		texts.left = append(texts.left, &leftOut{column: column, example: text, compared: true})
	}
}

// warn says on the run what is not in a sum. Without it the sum is 0, or too small, and
// looks like an answer.
func (texts *summaryTexts) warn(ir workflow.IRNode, request engine.Request) {
	for _, left := range texts.left {
		if left.compared {
			warnOnRun(ir, request, fmt.Sprintf("The %s of %q compares texts such as %s as texts: it can be a decimal or a thousand. Make them numbers in an Edit Fields step before this one.",
				left.column.aggregation, left.column.field, shownValue(left.example)))
			continue
		}
		advice := "Make them numbers in an Edit Fields step before this one."
		if _, plain := plainNumberText(left.example); plain {
			advice = `Switch off "Results as before 0.2.0" in this step's Settings to count them.`
		} else if thousandsOrNot.MatchString(strings.TrimSpace(left.example)) {
			advice = "It can be a decimal or a thousand. " + advice
		}
		values := "1 value that is text"
		if left.count > 1 {
			values = fmt.Sprintf("%d values that are text", left.count)
		}
		warnOnRun(ir, request, fmt.Sprintf("The %s of %q leaves out %s, such as %s. %s",
			left.column.aggregation, left.column.field, values, shownValue(left.example), advice))
	}
}
