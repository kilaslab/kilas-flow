package workflow_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func TestStagingIDs(t *testing.T) {
	staged := workflow.StagingID("wf_1")
	if staged == "wf_1" {
		t.Fatal("staging shares the workflow's id")
	}
	if id, staging := workflow.ProductionID(staged); id != "wf_1" || !staging {
		t.Errorf("ProductionID(%q) = %q, %v", staged, id, staging)
	}
	if id, staging := workflow.ProductionID("wf_1"); id != "wf_1" || staging {
		t.Errorf("ProductionID(wf_1) = %q, %v", id, staging)
	}
}

func TestAStagingScopeGivesTheStandInOrRefuses(t *testing.T) {
	pairs := map[string]string{"live": "test", "shared": "shared"}
	scope := &workflow.StagingScope{Credentials: pairs, DataTables: pairs, Workflows: pairs, Collections: pairs, Allow: []string{workflow.StagingSharesFiles}}
	var production *workflow.StagingScope
	for kind, ask := range map[string]func(*workflow.StagingScope, string) (string, error){
		workflow.StagingCredential: (*workflow.StagingScope).Credential, workflow.StagingDataTable: (*workflow.StagingScope).DataTable,
		workflow.StagingWorkflow: (*workflow.StagingScope).Workflow, workflow.StagingCollection: (*workflow.StagingScope).Collection,
	} {
		// "test" is what a tool was handed and asks with again.
		for id, want := range map[string]string{"live": "test", "shared": "shared", "test": "test"} {
			if got, err := ask(scope, id); got != want || err != nil {
				t.Errorf("%s %q = %q, %v; want %q", kind, id, got, err, want)
			}
		}
		for _, id := range []string{"other", "", "LIVE"} {
			got, err := ask(scope, id)
			var refusal *workflow.StagingRefusal
			if got != "" || !errors.Is(err, workflow.ErrStagingRefused) || !errors.As(err, &refusal) || refusal.Kind != kind || refusal.ID != id {
				t.Errorf("%s %q = %q, %v; want it refused", kind, id, got, err)
			} else if !strings.Contains(err.Error(), "staging") {
				t.Errorf("the refusal does not say why: %v", err)
			}
			// Staging that has chosen nothing reaches nothing.
			if got, err := ask(&workflow.StagingScope{}, "live"); err == nil {
				t.Errorf("an empty scope gives %s %q", kind, got)
			}
			if got, err := ask(production, id); got != id || err != nil {
				t.Errorf("production: %s %q = %q, %v", kind, id, got, err)
			}
		}
	}
	for shared, want := range map[string]bool{workflow.StagingSharesFiles: true, workflow.StagingSharesCommands: false, workflow.StagingSharesWorkspace: false} {
		if scope.Allows(shared) != want || !production.Allows(shared) {
			t.Errorf("Allows(%s) = %v on staging, %v in production", shared, scope.Allows(shared), production.Allows(shared))
		}
	}
}

func TestAStagingScopeThatReadsTwoWaysIsRefused(t *testing.T) {
	for name, scope := range map[string]workflow.StagingScope{
		"credentials": {Credentials: map[string]string{"a": "b", "b": "c"}},
		"dataTables":  {DataTables: map[string]string{"a": " "}},
		"workflows":   {Workflows: map[string]string{"": "b"}},
		// Two swapped: neither name says which is meant.
		"collections": {Collections: map[string]string{"a": "b", "b": "a"}},
		"allow":       {Allow: []string{"everything"}},
	} {
		var refused *workflow.StagingScopeError
		if err := scope.Validate(); !errors.As(err, &refused) || refused.Field != name {
			t.Errorf("%s: %v", name, err)
		}
	}
	fine := workflow.StagingScope{Credentials: map[string]string{"a": "b", "b": "b", "c": "b"}, Allow: workflow.StagingSharedKinds()}
	if err := fine.Validate(); err != nil {
		t.Errorf("a scope that reads one way: %v", err)
	}
}

func TestTheDocumentStagingRuns(t *testing.T) {
	document := workflow.Document{
		ID: "wf_1", Name: "Orders", Settings: map[string]any{"errorWorkflow": "wf_alert", "timezone": "Asia/Jakarta"},
		PinData: map[string][]workflow.Item{"in": nil},
		Nodes: []workflow.Node{
			{ID: "in", Credentials: map[string]string{"httpHeaderAuth": "live", "jwt": ""}},
			{ID: "off", Disabled: true, Credentials: map[string]string{"httpHeaderAuth": "unknown"}},
		},
	}
	scope := workflow.StagingScope{VersionID: "wfv_2", Revision: 2, Credentials: map[string]string{"live": "test"}}
	staged, err := document.ForStaging(scope)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"httpHeaderAuth": "test"}; !reflect.DeepEqual(staged.Nodes[0].Credentials, want) {
		t.Errorf("credentials = %v, want %v", staged.Nodes[0].Credentials, want)
	}
	if len(staged.Nodes[1].Credentials) != 0 {
		t.Errorf("a node that is off keeps %v", staged.Nodes[1].Credentials)
	}
	if want := map[string]any{"timezone": "Asia/Jakarta"}; !reflect.DeepEqual(staged.Settings, want) || staged.PinData != nil {
		t.Errorf("settings = %v, pinned %v", staged.Settings, staged.PinData)
	}
	if staged.Staging == nil || staged.Staging.VersionID != "wfv_2" {
		t.Errorf("the document does not say what it is: %+v", staged.Staging)
	}
	if document.Nodes[0].Credentials["httpHeaderAuth"] != "live" || document.Settings["errorWorkflow"] != "wf_alert" || document.Staging != nil {
		t.Errorf("the workflow's own document was changed: %+v", document)
	}
	document.Nodes[1].Disabled = false
	if _, err := document.ForStaging(scope); !errors.Is(err, workflow.ErrStagingRefused) {
		t.Errorf("a node that runs with a credential nobody chose for: %v", err)
	}
}

func TestOnlyWhatIsNamedStaysOn(t *testing.T) {
	document := workflow.Document{Nodes: []workflow.Node{{ID: "a"}, {ID: "b"}, {ID: "c", Disabled: true}}}
	only := document.OnlyRunning(map[string]struct{}{"a": {}, "c": {}})
	if only.Nodes[0].Disabled || !only.Nodes[1].Disabled || !only.Nodes[2].Disabled || document.Nodes[1].Disabled {
		t.Errorf("only %+v of %+v", only.Nodes, document.Nodes)
	}
}
