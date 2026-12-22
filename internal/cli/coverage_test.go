package cli

import (
	"io"
	"net/http"
	"sort"
	"testing"
)

// operationsWithoutAVerb are the operations this server serves that have no
// verb on purpose, with the reason. `kilasflow api <operation-id>` still reaches
// each one.
//
// A new operation fails TestEveryOperationHasAVerbOrAReason until it has a verb
// or an entry here, so an agent never finds a feature only the escape hatch
// reaches without someone having decided that.
var operationsWithoutAVerb = map[string]string{
	"login":  "signs a browser in with a cookie; the CLI authenticates with a key, which `auth login` stores",
	"logout": "clears that cookie; `auth logout` removes the stored key",
	"create-stream-ticket": "a credential for a browser's EventSource, which cannot send a header; " +
		"`exec trace` and `exec tail` stream with the caller's own credential",
}

// TEMPORARY, DELETE AT MERGE: operations whose verbs are being added on the two
// sibling branches (groups A and B) and are not in this tree yet.
var operationsBeingAdded = map[string]bool{
	// group A
	"update-workflow": true, "restore-workflow-version": true, "publish-workflow-version": true,
	"list-workflow-webhooks": true, "insert-datastore-row": true, "update-datastore-rows": true,
	"upsert-datastore-row": true, "increment-datastore-rows": true, "delete-datastore-rows": true,
	"count-datastore-rows": true, "get-datastore-row": true, "import-datastore-rows": true,
	"get-datastore-import": true, "create-schedule": true, "update-schedule": true,
	"delete-schedule": true, "preview-schedule": true, "list-schedule-timezones": true,
	// group B
	"run-workflow-draft": true, "set-workflow-metadata": true, "get-workflow-contract": true,
	"convert-workflow-fragment": true, "get-execution-document": true, "get-execution-binary": true,
	"reply-to-execution-chat": true, "publish-event": true, "load-node-property-schema": true,
	"get-node-icon": true, "get-expression-grammar": true, "list-credential-types": true,
	"test-credential-payload": true, "start-credential-oauth": true, "list-variables": true,
	"create-variable": true, "update-variable": true, "delete-variable": true,
	"set-datastore-column-unique": true, "get-datastore-endpoint-workflow": true,
	"upload-datastore-file": true, "download-datastore-file": true, "clear-datastore-file": true,
}

// TestEveryOperationHasAVerbOrAReason walks the document a real server
// publishes, rather than a list kept here, so a route added to the API is seen
// the day it is added.
func TestEveryOperationHasAVerbOrAReason(t *testing.T) {
	srv := bootContractServer(t)
	response, err := http.Get(srv.URL + operationsPath)
	if err != nil {
		t.Fatalf("read the served document: %v", err)
	}
	defer response.Body.Close()
	document, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read the served document: %v", err)
	}
	served, _, err := indexOperations(document)
	if err != nil {
		t.Fatalf("index the served document: %v", err)
	}

	driven := map[string]bool{}
	for _, verb := range registry() {
		driven[verb.Operation] = true
	}

	var missing []string
	for id := range served {
		_, excused := operationsWithoutAVerb[id]
		switch {
		case driven[id] && excused:
			t.Errorf("%q has a verb, so operationsWithoutAVerb should not excuse it", id)
		case !driven[id] && !excused && !operationsBeingAdded[id]:
			missing = append(missing, id)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("no verb drives %v: add one, or say why not in operationsWithoutAVerb", missing)
	}
	for id := range operationsWithoutAVerb {
		if _, exists := served[id]; !exists {
			t.Errorf("operationsWithoutAVerb excuses %q, which the server does not serve", id)
		}
	}
}
