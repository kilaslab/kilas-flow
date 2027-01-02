package cli

import (
	"encoding/json"
	"testing"
)

// An agent that looks for a step learns from the search which ones this server does not
// run, and is offered the one that runs first.
func TestNodeSearchSaysWhatDoesNotRun(t *testing.T) {
	catalogue := []json.RawMessage{
		json.RawMessage(`{"type":"kilasflow.aCode","version":1,"displayName":"Code (Python)","category":"Core","trial":true,"unavailable":"switched off"}`),
		json.RawMessage(`{"type":"kilasflow.zCode","version":1,"displayName":"Code (JavaScript)","category":"Core"}`),
	}
	matches := searchNodes(catalogue, "code", "")
	if len(matches) != 2 || matches[0].Type != "kilasflow.zCode" || matches[0].Unavailable != "" || matches[0].Trial {
		t.Fatalf("matches = %+v", matches)
	}
	if off := matches[1]; off.Unavailable != "switched off" || !off.Trial {
		t.Errorf("the one that is off: %+v", off)
	}
	slim := agentNode(map[string]any{"type": "kilasflow.aCode", "unavailable": "switched off", "trial": true})
	if slim["unavailable"] != "switched off" || slim["trial"] != true {
		t.Errorf("described as %v", slim)
	}
}
