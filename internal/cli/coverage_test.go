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
	"login":     "signs a browser in with a cookie; the CLI authenticates with a key, which `auth login` stores",
	"logout":    "clears that cookie; `auth logout` removes the stored key",
	"get-setup": "asks whether a person at a browser should be shown the page that creates the owner",
	"create-owner": "signs that person in with a cookie; on the server's own machine " +
		"`kilasflow -create-owner` does it without one",
	"start-credential-oauth": "answers an address and a cookie, and the provider's answer is accepted only from the " +
		"browser holding the cookie, so an address obtained here fails for whoever opens it",
	"create-stream-ticket": "a credential for a browser's EventSource, which cannot send a header; " +
		"`exec trace` and `exec tail` stream with the caller's own credential",
	"get-app-request":     "shows a person at a browser which app wants in; a key gets no answer",
	"answer-app-request":  "is that person's answer, taken from this server's own page alone",
	"list-connected-apps": "is the list in Settings of the apps somebody let in at a browser, and that is where they are looked after",
	"disconnect-app":      "is the button beside each of them",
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
		case !driven[id] && !excused:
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
