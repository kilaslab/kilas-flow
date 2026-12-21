package nodes

import "strings"

// SetGoogleWorkspaceAPIRootsForTest aims the Calendar and Docs nodes at a stub
// and returns the function that puts the real addresses back. Drive's root,
// which the Docs node creates a document in a folder through, is set with
// SetGoogleAPIRootsForTest.
func SetGoogleWorkspaceAPIRootsForTest(calendar, docs string) func() {
	previousCalendar, previousDocs := calendarAPIRoot, docsAPIRoot
	if calendar != "" {
		calendarAPIRoot = strings.TrimRight(calendar, "/")
	}
	if docs != "" {
		docsAPIRoot = strings.TrimRight(docs, "/")
	}
	return func() { calendarAPIRoot, docsAPIRoot = previousCalendar, previousDocs }
}

// SetGoogleTasksAPIRootForTest aims the Google Tasks node at a stub and returns
// the function that puts the real address back.
func SetGoogleTasksAPIRootForTest(root string) func() {
	previous := tasksAPIRoot
	tasksAPIRoot = strings.TrimRight(root, "/")
	return func() { tasksAPIRoot = previous }
}
