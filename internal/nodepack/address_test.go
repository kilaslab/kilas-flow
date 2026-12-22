package nodepack_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/nodepack"
)

// A name that cannot be a header, and an address taken from a field that is
// secret or not there, are the pack's mistakes: the pack is refused, not the
// run or the picker a month later.
func TestAPacksHeaderNameAndPickerAddressAreChecked(t *testing.T) {
	manifest := func(header, field string) []byte {
		return fmt.Appendf(nil, `{
			"type": "pack.crm", "version": 1, "displayName": "CRM", "category": "Apps",
			"credentialType": "pack.crm.api",
			"credentialTypes": [{"id": "pack.crm.api", "displayName": "CRM", "fields": [
				{"key": "baseUrl", "label": "Address", "kind": "string", "required": true},
				{"key": "apiKey", "label": "Key", "kind": "string", "required": true, "secret": true}
			], "authenticate": {"placement": "bearer", "value": "{{ apiKey }}"}}],
			"requestDefaults": {"baseURL": "{{ $credentials.baseUrl }}", "idempotencyHeader": %q},
			"resources": [{"name": "agent", "operations": [{"name": "ask", "method": "POST", "url": "/ask"}]}],
			"parameters": [{"key": "agent", "label": "Agent", "kind": "options", "loadOptions": {
				"source": "http", "endpoint": "/agents", "valueField": "id", "credentialType": "pack.crm.api", "baseUrlCredentialField": %q}}]
		}`, header, field)
	}
	if issues := nodepack.ValidateBytes(manifest("Idempotency-Key", "baseUrl"), "pack.json"); len(issues) != 0 {
		t.Fatalf("a well-formed pack was refused: %v", issues)
	}
	for _, bad := range []struct{ header, field, says string }{
		{"Bad Header", "baseUrl", "is not a header name"},
		{"X-Key\r\nX-Evil", "baseUrl", "is not a header name"},
		{"Idempotency-Key", "apiKey", "not a readable field"},
		{"Idempotency-Key", "address", "not a readable field"},
	} {
		if issues := fmt.Sprint(nodepack.ValidateBytes(manifest(bad.header, bad.field), "pack.json")); !strings.Contains(issues, bad.says) {
			t.Errorf("header %q, field %q: %s, want it to say %q", bad.header, bad.field, issues, bad.says)
		}
	}
}
