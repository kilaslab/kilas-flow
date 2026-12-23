package credentials_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

func TestNewHMACFields(t *testing.T) {
	t.Parallel()

	defaults := map[string]string{
		"secret": "s", "signatureHeader": "X-Signature", "algorithm": "sha256",
		"timestampHeader": "X-Signature-Timestamp", "tolerance": "300", "signedContent": "body",
	}
	given := map[string]string{"secret": "s"}
	got, err := credentials.NewHMACFields("hmacAuth", given)
	if err != nil || !maps.Equal(got, defaults) {
		t.Errorf("only a secret = %v, %v, want the form's defaults %v", got, err, defaults)
	}
	if len(given) != 1 {
		t.Error("it wrote into the caller's map")
	}

	// Asked for with an empty value: a sender that signs the body alone.
	got, err = credentials.NewHMACFields("hmacAuth", map[string]string{"secret": "s", "timestampHeader": ""})
	if value, kept := got["timestampHeader"]; err != nil || !kept || value != "" {
		t.Errorf("an empty timestampHeader = %q, %v, want it kept", value, err)
	}

	for key, value := range map[string]string{"algorithm": "md5", "signedContent": "headers"} {
		if _, err := credentials.NewHMACFields("hmacAuth", map[string]string{"secret": "s", key: value}); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s %q: error = %v, want it named", key, value, err)
		}
	}
	if got, err := credentials.NewHMACFields("hmacAuth", map[string]string{"secret": "s", "algorithm": "SHA512"}); err != nil || got["algorithm"] != "SHA512" {
		t.Errorf("SHA512 = %v, %v, want it accepted as the endpoint reads it", got, err)
	}

	other := map[string]string{"name": "X", "value": "y"}
	if got, err := credentials.NewHMACFields("headerAuth", other); err != nil || !maps.Equal(got, other) {
		t.Errorf("another type = %v, %v, want it untouched", got, err)
	}
}
