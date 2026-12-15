package credentials_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

// A name is capped at 120 characters, counted as a person counts them: in
// runes, after the surrounding whitespace the store trims anyway.
func TestACredentialNameIsCappedAtOneHundredTwentyCharacters(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		value  string
		stored string
		refuse string
	}{
		{"120 ASCII characters", strings.Repeat("a", 120), "", ""},
		{"121 ASCII characters", strings.Repeat("a", 121), "", "at most 120 characters; this one has 121"},
		// 120 three-byte runes are 360 bytes: a byte count would refuse it.
		{"120 multibyte characters", strings.Repeat("界", 120), "", ""},
		{"121 multibyte characters", strings.Repeat("界", 121), "", "this one has 121"},
		{"120 characters inside surrounding spaces", "  \t" + strings.Repeat("a", 120) + " \n", "", ""},
		{"spaces only", "   ", "", "Name is required."},
		// A row saved before the cap keeps its name through an update that
		// does not change it, with or without the spaces a form may add back.
		{"an unchanged over-long name", strings.Repeat("b", 300), strings.Repeat("b", 300), ""},
		{"an unchanged over-long name, padded", " " + strings.Repeat("b", 300) + " ", strings.Repeat("b", 300), ""},
		{"a new over-long name on an over-long row", strings.Repeat("c", 300), strings.Repeat("b", 300), "this one has 300"},
	} {
		err := credentials.ValidateName(testCase.value, testCase.stored)
		if testCase.refuse == "" {
			if err != nil {
				t.Errorf("%s: ValidateName() error = %v, want accepted", testCase.name, err)
			}
			continue
		}
		var failure *fielderr.Error
		if !errors.As(err, &failure) || failure.Field != "name" || !strings.Contains(failure.Message, testCase.refuse) {
			t.Errorf("%s: ValidateName() error = %v, want a name field error saying %q", testCase.name, err, testCase.refuse)
		}
	}
}
