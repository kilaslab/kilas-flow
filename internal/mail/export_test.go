package mail

import "time"

// SetSilenceLimitForTest shortens how long a silent server is waited for, and
// returns what puts it back.
func SetSilenceLimitForTest(limit time.Duration) func() {
	before := silenceLimit
	silenceLimit = limit
	return func() { silenceLimit = before }
}
