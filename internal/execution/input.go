package execution

import (
	"bytes"
	"encoding/json"
)

// NoInput reports a run queued without an input of its own. Such a run of one
// step asks for the step, not for a new start, so what the trigger produced last
// time still holds for it: "Execute step" after a chat message or a test webhook
// call works on that message, as it does in n8n's editor. A run that names an
// input is a new start, and its trigger runs unless the input is the same.
func NoInput(input json.RawMessage) bool {
	trimmed := bytes.TrimSpace(input)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("{}"))
}
