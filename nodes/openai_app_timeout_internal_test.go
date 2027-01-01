package nodes

import (
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A picture takes up to two minutes, and the call says nothing until it is done.
func TestAMediaRequestMayTakeMinutes(t *testing.T) {
	t.Parallel()
	bind := func(ceiling time.Duration, options map[string]any) resolvedAppModel {
		executor := NewAppModelExecutor(openAIAppProvider(), loopbackModelPolicy(), ceiling)
		bound, err := executor.boundModel(workflow.IRNode{Name: "OpenAI", Parameters: map[string]any{"options": options}},
			engine.Credential{Type: OpenAICredentialType, Fields: map[string]string{"apiKey": "k"}})
		if err != nil {
			t.Fatal(err)
		}
		return bound
	}
	if bound := bind(0, nil); bound.mediaTimeout != 5*time.Minute || bound.timeout != time.Minute {
		t.Errorf("with no timeout named: %s for media and %s for a message, want 5m and 1m", bound.mediaTimeout, bound.timeout)
	}
	if bound := bind(0, map[string]any{"timeout": 2000.0}); bound.mediaTimeout != 2*time.Second {
		t.Errorf("the node's own timeout gives %s, want 2s", bound.mediaTimeout)
	}
	if bound := bind(30*time.Second, nil); bound.mediaTimeout != 30*time.Second || bound.timeout != 30*time.Second {
		t.Errorf("under a ceiling of 30s: %s and %s", bound.mediaTimeout, bound.timeout)
	}
}
