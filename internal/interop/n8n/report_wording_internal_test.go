package n8n

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// The import report's reason for a placeholder is read by more than people.
// The library sample report (e2e/fixtures/library-import.ts classifyIssue)
// sorts issues into gap classes by what their reason says, checking for
// "credential" before it checks for "has no equivalent of the n8n node" or
// "unsupported placeholder". A suggestion such as "use the HTTP Request node
// with an OAuth2 credential" inside the reason turned an unsupported Outlook
// node into a credential gap. These pin the reason's wording, and that the
// advice stays out of it, so that cannot come back unnoticed.

// libraryGapClass is classifyIssue's precedence for the two classes a
// placeholder can fall into, kept in step with the e2e fixture by hand.
func libraryGapClass(issue ImportIssue) string {
	reason := strings.ToLower(issue.Reason)
	switch {
	case strings.ToLower(issue.Field) == "credentials" || strings.Contains(reason, "credential"):
		return "credential-gap"
	case strings.Contains(reason, "has no equivalent of the n8n node") || strings.Contains(reason, "unsupported placeholder"):
		return "unsupported-node"
	}
	return "other"
}

func importOneNode(t *testing.T, nodeType string, parameters map[string]any) ImportIssue {
	t.Helper()
	source := map[string]any{
		"name": "Report wording",
		"nodes": []map[string]any{
			{"id": "a", "name": "Manual", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": []int{0, 0}, "parameters": map[string]any{}},
			{"id": "b", "name": "Subject", "type": nodeType, "typeVersion": 1, "position": []int{220, 0}, "parameters": parameters},
		},
		"connections": map[string]any{"Manual": map[string]any{"main": [][]map[string]any{{{"node": "Subject", "type": "main", "index": 0}}}}},
	}
	payload, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Import(payload, shippedNodes(t))
	if err != nil {
		t.Fatalf("Import(%s) error = %v", nodeType, err)
	}
	var found []ImportIssue
	for _, issue := range result.Unsupported {
		if issue.Severity == SeverityBlocking && issue.NodeName == "Subject" {
			found = append(found, issue)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s: blocking issues = %#v, want exactly one", nodeType, found)
	}
	return found[0]
}

func TestThePlaceholderReportReasonIsPinned(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, nodeType string
		wantReason     string
		wantType       string
	}{
		{
			// A plain gap whose suggestion mentions a credential, the case the
			// e2e library report's classifier reads first.
			name: "a node with no equivalent", nodeType: "n8n-nodes-base.twilio",
			wantReason: `KilasFlow has no equivalent of the n8n node "n8n-nodes-base.twilio". ` +
				"It was imported as an unsupported placeholder: the workflow can be edited, but it cannot run until this node is replaced.",
			wantType: "kilasflow.httpRequest",
		},
		{
			name: "a gap with nothing to suggest", nodeType: "n8n-nodes-base.noSuchNode",
			wantReason: `KilasFlow has no equivalent of the n8n node "n8n-nodes-base.noSuchNode". ` +
				"It was imported as an unsupported placeholder: the workflow can be edited, but it cannot run until this node is replaced.",
		},
		{
			name: "a node absent on purpose", nodeType: "n8n-nodes-base.ssh",
			wantReason: `KilasFlow deliberately does not offer the n8n node "n8n-nodes-base.ssh". ` +
				"It opens an SSH session from the engine's host to another machine and runs commands there, and a workflow here runs inside a shared, multi-tenant engine " +
				"that must not hand its host's network position and keys to any one workflow. " +
				"It was imported as an unsupported placeholder: the workflow can be edited, but it cannot run until this node is replaced.",
			wantType: "kilasflow.httpRequest",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			issue := importOneNode(t, test.nodeType, map[string]any{})
			if issue.Reason != test.wantReason {
				t.Errorf("reason =\n  %q\nwant\n  %q", issue.Reason, test.wantReason)
			}
			if issue.ReplacementType != test.wantType {
				t.Errorf("replacementType = %q, want %q", issue.ReplacementType, test.wantType)
			}
			if (test.wantType != "") != (issue.Replacement != "") {
				t.Errorf("replacement = %q, want one exactly when a type is suggested", issue.Replacement)
			}
			if got := libraryGapClass(issue); got != "unsupported-node" {
				t.Errorf("the library report classes this %q, want unsupported-node", got)
			}
		})
	}
}

// Every placeholder the tables can produce reads as an unsupported node, and
// carries its advice beside the reason rather than in it, whatever that
// advice mentions.
func TestEveryTablePlaceholderReadsAsAnUnsupportedNode(t *testing.T) {
	t.Parallel()

	types := make([]string, 0, len(replacements)+len(deliberatelyUnavailable))
	for nodeType := range replacements {
		types = append(types, nodeType)
	}
	for nodeType := range deliberatelyUnavailable {
		if _, listed := replacements[nodeType]; !listed {
			types = append(types, nodeType)
		}
	}
	slices.Sort(types)
	mentionsCredential := 0
	for _, nodeType := range types {
		issue := importOneNode(t, nodeType, map[string]any{})
		if got := libraryGapClass(issue); got != "unsupported-node" {
			t.Errorf("%s: the library report classes %q as %q, want unsupported-node", nodeType, issue.Reason, got)
		}
		if issue.Replacement == "" {
			t.Errorf("%s: the issue carries no replacement", nodeType)
		} else if strings.Contains(issue.Reason, issue.Replacement) {
			t.Errorf("%s: reason %q repeats the replacement", nodeType, issue.Reason)
		}
		if strings.Contains(strings.ToLower(issue.Replacement), "credential") {
			mentionsCredential++
		}
	}
	// The case this guards: advice that names a credential.
	if mentionsCredential == 0 {
		t.Fatal("no replacement mentions a credential, so this test no longer covers the case it was written for")
	}
}

// The e2e library sample itself, imported here because browsers cannot run
// in every environment that runs the Go suite.
func TestTheLibraryUnsupportedSampleCountsOneUnsupportedNode(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("../../../e2e/fixtures/library-import-exports/unsupported-node.json")
	if err != nil {
		t.Fatalf("read the e2e sample: %v", err)
	}
	var sample map[string]any
	if err := json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	delete(sample, "_provenance")
	payload, err := json.Marshal(sample)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Import(payload, shippedNodes(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	counts := map[string]int{}
	for _, issue := range result.Unsupported {
		counts[libraryGapClass(issue)]++
	}
	if counts["unsupported-node"] != 1 || counts["credential-gap"] != 0 {
		t.Fatalf("gap classes = %v from %#v, want one unsupported node and no credential gap", counts, result.Unsupported)
	}
}
