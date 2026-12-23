package credentials

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
)

const hmacAuthTypeID = "hmacAuth"

// NewHMACFields completes the fields of a new hmacAuth credential, the way the
// credential form does, and refuses a choice the type does not have. Another
// type's fields come back as they are.
//
// A field that is left out takes its declared default. The one that matters is
// timestampHeader: without it a signature covers the body alone and a captured
// request can be sent again for as long as the secret lasts. That is right for
// senders which sign the body alone, so it stays possible, but it has to be
// asked for with an empty value; leaving the field out of an API call is not
// asking. A choice such as an unknown algorithm used to be stored, and then
// every request to the endpoint failed.
func NewHMACFields(typeID string, fields map[string]string) (map[string]string, error) {
	if typeID != hmacAuthTypeID {
		return fields, nil
	}
	credentialType, _ := Default().Get(hmacAuthTypeID)
	completed := make(map[string]string, len(fields)+len(credentialType.Properties))
	for key, value := range fields {
		completed[key] = value
	}
	for _, declared := range credentialType.Properties {
		value, given := completed[declared.Key]
		if !given {
			if fallback, ok := declared.Default.(string); ok {
				completed[declared.Key] = fallback
			}
			continue
		}
		if declared.Kind != property.KindOptions || strings.TrimSpace(value) == "" {
			continue
		}
		choices := make([]string, 0, len(declared.Options))
		for _, option := range declared.Options {
			choices = append(choices, fmt.Sprint(option.Value))
		}
		if !slices.Contains(choices, strings.ToLower(strings.TrimSpace(value))) {
			return nil, fmt.Errorf("%s must be %s, not %q", declared.Key, strings.Join(choices, " or "), value)
		}
	}
	return completed, nil
}
