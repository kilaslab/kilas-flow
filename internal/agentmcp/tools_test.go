package agentmcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/cli"
	"github.com/kilaslab/kilas-flow/internal/embed"
)

// What /mcp?tools=all offers is what some scope lets a key do: a command the
// gate refuses every key is no use in the list, and one it lets through that is
// missing is a feature an agent can't reach.
func TestToolsForAKeyAreTheOnesItMayUse(t *testing.T) {
	raw, err := os.ReadFile("../../docs/public/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	requests := map[string]*http.Request{}
	for path, methods := range spec.Paths {
		for method, operation := range methods {
			requests[operation.OperationID] = httptest.NewRequest(strings.ToUpper(method), strings.NewReplacer("{", "", "}", "").Replace(path), nil)
		}
	}
	key := auth.Principal{Kind: auth.KindAPIKey, Scopes: []embed.Scope{
		embed.ScopeWrite, embed.ScopeRun, embed.ScopeActivate, embed.ScopeDatastoreWrite,
	}}
	refused := func(operation string) string {
		request, known := requests[operation]
		if !known {
			t.Fatalf("no operation %q in the API document", operation)
		}
		_, reason := middleware.KeyPermit(key, request)

		return reason
	}

	offered, withheld, err := cli.ScopedKeyVerbs()
	if err != nil {
		t.Fatal(err)
	}
	for path, operation := range offered {
		if operation == "" {
			continue
		}
		if reason := refused(operation); reason != "" {
			t.Errorf("%s is offered to a key with scopes, and the API says: %s", path, reason)
		}
	}
	for path, operation := range withheld {
		if operation != "" && refused(operation) == "" {
			t.Errorf("a key may do %s, and /mcp?tools=all doesn't offer it", path)
		}
	}
	if len(offered) < 60 {
		t.Errorf("only %d commands are offered", len(offered))
	}
}
