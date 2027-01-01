package main

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

type oneVersion workflow.Document

func (version oneVersion) GetVersionByID(context.Context, repository.TenantScope, string, string) (workflow.Version, error) {
	return workflow.Version{Document: workflow.Document(version)}, nil
}

// A trigger is read from the stored document, where nobody has read its texts.
func TestATriggerReadsASwitchWrittenAsText(t *testing.T) {
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	document := workflow.Document{Nodes: []workflow.Node{{ID: "mail", Type: "kilasflow.gmailTrigger", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"simple": "false", "pollTimes": map[string]any{"item": []any{map[string]any{"value": "2"}}}}}}}
	check := func(from string, parameters map[string]any) {
		t.Helper()
		row := parameters["pollTimes"].(map[string]any)["item"].([]any)[0].(map[string]any)
		if parameters["simple"] != false || row["value"] != 2.0 {
			t.Errorf("%s reads %v", from, parameters)
		}
	}
	check("an extractor", readingTexts(registry, func(document workflow.Document) map[string]any { return document.Nodes[0].Parameters })(document))
	version, err := versionsReadingTexts{oneVersion(document), registry}.GetVersionByID(t.Context(), repository.TenantScope{}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	check("a poll", version.Document.Nodes[0].Parameters)
}
