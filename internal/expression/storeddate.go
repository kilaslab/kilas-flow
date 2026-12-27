package expression

import (
	"math"
	"time"
)

// A row of a data table holds its dates, createdAt among them, as times. They
// are text from the moment the item is stored, waits or goes through a Code
// step, and in the editor's preview, so the same expression could work there and
// fail in the run. Where an expression asks such a date for a text, it is that
// text. As a date it goes on to be one: `$json.createdAt.toFormat('dd MMM')`.

// storedText is a value, or the text that an item's date has as JSON.
func storedText(value any) any {
	if at, ok := value.(time.Time); ok {
		return at.Format(time.RFC3339Nano)
	}
	return value
}

// isStoredText reports whether one side is an item's date and the other is its
// text.
func isStoredText(left, right any) bool {
	left, right = storedBesideText(left, right)
	leftText, leftIsText := left.(string)
	rightText, rightIsText := right.(string)
	return leftIsText && rightIsText && leftText == rightText
}

// storedBesideText makes a text of an item's date that stands beside one, such
// as `$json.createdAt > '2026-02-01'`. Beside a number, or a text that is one,
// a date stays its milliseconds.
func storedBesideText(left, right any) (any, any) {
	_, leftIsDate := left.(time.Time)
	_, rightIsDate := right.(time.Time)
	if leftIsDate == rightIsDate {
		return left, right
	}
	other := right
	if rightIsDate {
		other = left
	}
	if text, ok := other.(string); !ok || !math.IsNaN(textNumber(text)) {
		return left, right
	}
	return storedText(left), storedText(right)
}

func textNumber(text string) float64 {
	number, _ := toNumber(text)
	return number
}
