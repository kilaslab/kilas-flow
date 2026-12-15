package webhook

import "testing"

func TestCallerNetwork(t *testing.T) {
	for peer, want := range map[string]string{
		"203.0.113.7":          "203.0.113.7",
		"::ffff:203.0.113.7":   "203.0.113.7",
		"2001:db8:1:2:3:4:5:6": "2001:db8:1:2::/64",
		"2001:db8:1:2::":       "2001:db8:1:2::/64",
		"fe80::1%eth0":         "fe80::/64",
		"::1":                  "::/64",
		"not an address":       "not an address",
		"":                     "",
	} {
		if got := callerNetwork(peer); got != want {
			t.Errorf("callerNetwork(%q) = %q, want %q", peer, got, want)
		}
	}
}
