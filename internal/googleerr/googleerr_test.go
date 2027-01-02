package googleerr_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/googleerr"
)

// Google names a kind of refusal in two ways, by the age of the API.
func TestTheKindOfARefusalIsReadFromEitherForm(t *testing.T) {
	for body, want := range map[string]googleerr.Reason{
		`{"error":{"errors":[{"reason":"accessNotConfigured"}]}}`:                              googleerr.APIOff,
		`{"error":{"details":[{"reason":"SERVICE_DISABLED"}]}}`:                                googleerr.APIOff,
		`{"error":{"message":"Request had insufficient authentication scopes."}}`:              googleerr.MissingScope,
		`{"error":{"details":[{"reason":"ACCESS_TOKEN_SCOPE_INSUFFICIENT"}]}}`:                 googleerr.MissingScope,
		`{"error":{"errors":[{"reason":"storageQuotaExceeded"}]}}`:                             googleerr.NoStorage,
		`{"error":{"message":"The user's Drive storage quota has been exceeded."}}`:            googleerr.NoStorage,
		`{"error":{"errors":[{"reason":"userRateLimitExceeded"}]}}`:                            googleerr.TooOften,
		`{"error":{"errors":[{"reason":"quotaExceeded"}]}}`:                                    googleerr.QuotaUsed,
		`{"error":{"errors":[{"reason":"insufficientFilePermissions"}],"message":"No."}}`:      googleerr.Other,
		`{"error":{"details":[{"@type":"x","metadata":{}},{"reason":"RATE_LIMIT_EXCEEDED"}]}}`: googleerr.TooOften,
	} {
		refused := googleerr.Call{Service: "Google Drive", Action: "a call", Scope: "the-scope"}.Refused(403, []byte(body))
		if refused.Reason != want || want != googleerr.Other && strings.Contains(refused.Hint, "signed-in account") {
			t.Errorf("%s: reason = %v, hint = %q, want %v", body, refused.Reason, refused.Hint, want)
		}
	}
}

// What Google sends is cut to a line a person reads, in whole letters.
func TestALongMessageIsCut(t *testing.T) {
	message := googleerr.Call{}.Refused(400, []byte(`{"error":{"message":"`+strings.Repeat("é\n", 2000)+`"}}`)).Message
	if len(message) > 610 || strings.Contains(message, "\n") || !utf8.ValidString(message) {
		t.Errorf("message = %q", message)
	}
}
