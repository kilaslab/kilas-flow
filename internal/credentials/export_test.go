package credentials

import "time"

// SetServiceAccountClockForTest replaces the clock a token source reads a
// cached token's expiry against.
func SetServiceAccountClockForTest(source *ServiceAccountTokens, now func() time.Time) {
	source.setClock(now)
}

// SetServiceAccountProbeTokenURLForTest aims the googleApi Test button's token
// exchange at a stub and returns the restore.
func SetServiceAccountProbeTokenURLForTest(tokenURL string) func() {
	previous := serviceAccountProbeTokenURL
	serviceAccountProbeTokenURL = tokenURL
	return func() { serviceAccountProbeTokenURL = previous }
}
