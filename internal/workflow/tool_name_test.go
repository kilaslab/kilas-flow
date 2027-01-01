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
		strings.Repeat("ab", 32): strings.Repeat("ab", 32),
	} {
		if got := workflow.NormalizeToolName(name); got != want {
			t.Errorf("NormalizeToolName(%q) = %q, want %q", name, got, want)
		}
	}
}

// Anthropic takes names of up to 128 characters, so an agent may be saved with two
// tools that differ only after the 64th. One name for both would stop it.
func TestLongToolNamesThatBeginAlikeStayApart(t *testing.T) {
	t.Parallel()
	shared := strings.Repeat("Look up the customer ", 4)
	first, second := workflow.NormalizeToolName(shared+"by phone"), workflow.NormalizeToolName(shared+"by email")
	if first == second || len(first) != 64 || len(second) != 64 || !strings.HasPrefix(first, "Look_up_the_customer_") {
		t.Errorf("the tools are called %q and %q, want two names of 64 characters", first, second)
	}
}
