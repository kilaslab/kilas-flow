package nodes

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// TestAStoredTurnHoldsNoNULCharacter: PostgreSQL refuses a jsonb value with
// one, and the run failed after its model had answered.
func TestAStoredTurnHoldsNoNULCharacter(t *testing.T) {
	t.Parallel()
	stored, ok := toStoredChatMessage(ai.Message{Role: ai.RoleUser, Content: "a\x00b"})
	if !ok || strings.Contains(stored, `\u0000`) {
		t.Fatalf("stored = %s, want no NUL character", stored)
	}
	if message, ok := fromStoredChatMessage(stored); !ok || message.Content != "ab" {
		t.Errorf("read back %q, want ab", message.Content)
	}
}
