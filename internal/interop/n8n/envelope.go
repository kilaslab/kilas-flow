package n8n

import (
	"encoding/json"
	"strings"
)

// maxEnvelopes is how many records are taken off: a template inside a response
// inside a file. More is not an envelope.
const maxEnvelopes = 3

// unwrapTemplate is the workflow inside a template download, or the payload as
// it was. n8n's template site and its API hand a workflow back inside the
// template's own record, {id, name, workflow: {nodes, connections}}, and
// sometimes that inside one more. The template's name is returned for a
// workflow that has none of its own.
func unwrapTemplate(payload []byte) (workflow []byte, name string) {
	for range maxEnvelopes {
		var record map[string]json.RawMessage
		if json.Unmarshal(payload, &record) != nil {
			break
		}
		if _, whole := record["nodes"]; whole {
			break
		}
		var inside map[string]json.RawMessage
		if json.Unmarshal(record["workflow"], &inside) != nil || inside == nil {
			break
		}
		var title string
		if json.Unmarshal(record["name"], &title) == nil && strings.TrimSpace(title) != "" {
			name = strings.TrimSpace(title)
		}
		payload = record["workflow"]
	}

	return payload, name
}
