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
//
// A date inside an object that an expression made, `{{ {"at": $now} }}`, is the same
// in the next step. There it is a dateValue that says it is in an item.

// storedText is a value, or the text that an item's date has as JSON.
func storedText(value any) any {
	switch typed := value.(type) {
	case time.Time:
		return typed.Format(time.RFC3339Nano)
	case dateValue:
		if typed.inItem {
			return typed.String()
		}
	}
	return value
}

// isItemDate reports whether a value is a date that an item holds.
func isItemDate(value any) bool {
	switch typed := value.(type) {
	case time.Time:
		return true
	case dateValue:
		return typed.inItem
	default:
		return false
	}
}

// partOfText reports whether a key reads from a text and never from a date: its length,
// or the character at a place.
func partOfText(key any) bool {
	if name, ok := key.(string); ok && name == "length" {
		return true
	}
	_, isPlace := indexOf(key)
	return isPlace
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
	leftIsDate, rightIsDate := isItemDate(left), isItemDate(right)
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
