package nodes

import "strings"

// SetGoogleCalendarAPIRootForTest aims the Google Calendar node at a stub and
// returns the function that puts the real address back.
func SetGoogleCalendarAPIRootForTest(root string) func() {
	previous := calendarAPIRoot
	if root != "" {
		calendarAPIRoot = strings.TrimRight(root, "/")
	}
	return func() { calendarAPIRoot = previous }
}
