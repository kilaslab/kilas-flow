package nodes

import "strings"

func SetGoogleAPIRootsForTest(drive, gmail string) func() {
	previousDrive, previousGmail := driveAPIRoot, gmailAPIRoot
	if drive != "" {
		driveAPIRoot = strings.TrimRight(drive, "/")
	}
	if gmail != "" {
		gmailAPIRoot = strings.TrimRight(gmail, "/")
	}
	return func() {
		driveAPIRoot, gmailAPIRoot = previousDrive, previousGmail
	}
}

// SetGmailListCapForTest lowers the most a Gmail list returns, so a test can
// reach the cap with a few fake entries.
func SetGmailListCapForTest(limit int) func() {
	previous := gmailListCap
	gmailListCap = limit
	return func() { gmailListCap = previous }
}
