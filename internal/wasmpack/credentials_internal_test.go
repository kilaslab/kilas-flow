package wasmpack

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// A pack can name a credential the host signs its requests with, and nothing
// else: neither one that signs nothing (a database) nor a Google service
// account, whose token is minted only for the scopes of the built-in node
// using it.
func TestAPackCanDeclareOnlyACredentialThatSignsItsRequests(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		credential string
		refused    bool
	}{
		{"httpBearerAuth", false},
		{"postgres", true},
		{"googleApi", true},
		{"aws", true},
	} {
		err := Capabilities{Credentials: []string{test.credential}}.validate(credentials.Default())
		if test.refused && (err == nil || !strings.Contains(err.Error(), "cannot authenticate an HTTP request")) {
			t.Errorf("%s: validate() = %v, want it refused", test.credential, err)
		}
		if !test.refused && err != nil {
			t.Errorf("%s: validate() = %v, want it accepted", test.credential, err)
		}
	}
}
