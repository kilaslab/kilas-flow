package nodes

import (
	"strings"
	"time"
)

// SetGoogleSheetsAPIRootForTest aims the Sheets node at a stub and returns the
// function that puts the real address back. It lives in its own file, beside
// SetGoogleAPIRootsForTest, so the two can change independently.
func SetGoogleSheetsAPIRootForTest(sheets string) func() {
	previous := sheetsAPIRoot
	if sheets != "" {
		sheetsAPIRoot = strings.TrimRight(sheets, "/")
	}
	// A limit the stand-in never lifts is not waited on for a minute.
	waits := googleRateLimitWaits
	googleRateLimitWaits = []time.Duration{time.Millisecond}
	return func() { sheetsAPIRoot, googleRateLimitWaits = previous, waits }
}

// SetGoogleServiceAccountTokenURLForTest aims the service-account token
// exchange of every Google client built afterwards at a stub, and returns the
// function that puts Google's own endpoint back.
func SetGoogleServiceAccountTokenURLForTest(tokenURL string) func() {
	previous := googleServiceAccountTokenURL
	googleServiceAccountTokenURL = tokenURL
	return func() { googleServiceAccountTokenURL = previous }
}
