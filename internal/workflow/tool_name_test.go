package workflow_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A provider that refuses one tool's name refuses the whole request, so no canvas
// name may become one that it refuses.
func TestAToolsNameIsOneThatProvidersTake(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"Check order":            "Check_order",
		"1. Check order":         "_1__Check_order",
		"":                       "http_request",
		strings.Repeat("ab", 40): strings.Repeat("ab", 32),
	} {
		if got := workflow.NormalizeToolName(name); got != want {
			t.Errorf("NormalizeToolName(%q) = %q, want %q", name, got, want)
		}
	}
}
