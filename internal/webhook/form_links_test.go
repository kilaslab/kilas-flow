package webhook_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The link of an answered page is used again after its run waits at the next one:
// by the browser that sent it, by a reload, back or a second press. What such a wait
// holds of its page has to outlast the waits after it, also where it is held as a
// timer, as an ending and a form with a time limit are. The pause between two pages
// serves none and keeps nothing.
func TestTheLinkOfAnAnsweredPageOutlastsTheWaitsAfterIt(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		site := followingSite(t, h, followSecret)
		timers(t, h)
		trigger := h.url(t, h.activate(t, pausingForm("links",
			formPageNode("one", "How old"), pauseNode(1), formPageNode("two", "How tall"), thanksNode(),
			waitForm(limited), workflow.Node{ID: "last", Name: "Last", Type: "kilasflow.wait", TypeVersion: workflow.V(1), Parameters: map[string]any{"resume": "webhook"}})))

		one := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
		if sent := site.do(t, http.MethodPost, one, url.Values{"Age": {"36"}}); sent.Code >= http.StatusBadRequest {
			t.Fatalf("page one = %d %s", sent.Code, sent.Body)
		}
		two := next(t, site.browse(t, one))
		// Page two waits, behind a pause.
		if back := next(t, site.do(t, http.MethodGet, one, nil)); back != two {
			t.Errorf("page one opened again leads to %s, want page two at %s", back, two)
		}
		if again := next(t, site.browse(t, next(t, site.do(t, http.MethodPost, one, url.Values{"Age": {"99"}})))); again != two {
			t.Errorf("page one sent again leads to %s, want page two at %s", again, two)
		}
		if shown := site.do(t, http.MethodGet, two, nil); !strings.Contains(shown.Body.String(), "How tall") {
			t.Fatalf("page two = %d %s", shown.Code, shown.Body)
		}

		ending := next(t, site.do(t, http.MethodPost, two, url.Values{"Age": {"37"}}))
		if shown := site.do(t, http.MethodGet, ending, nil); !strings.Contains(shown.Body.String(), "Your table is ready") {
			t.Fatalf("ending = %d %s", shown.Code, shown.Body)
		}
		// The manager's form, which has a time limit, waits.
		executionID := h.lastExecution(t)
		manager := "/form-waiting/" + h.waitsAt(t, executionID, "manager")
		if shown := site.do(t, http.MethodGet, ending, nil); shown.Code != http.StatusOK || !strings.Contains(shown.Body.String(), "Your table is ready") {
			t.Errorf("the ending opened again = %d %s", shown.Code, shown.Body)
		}
		if sent := site.do(t, http.MethodPost, manager, url.Values{"Decision": {"Yes"}}); sent.Code >= http.StatusBadRequest {
			t.Fatalf("the manager's form = %d %s", sent.Code, sent.Body)
		}
		last := h.waitsAt(t, executionID, "last")
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			var form url.Values
			if method == http.MethodPost {
				form = url.Values{"Decision": {"No"}}
			}
			if shown := site.do(t, method, manager, form); shown.Code == http.StatusNotFound || strings.Contains(shown.Body.String(), last) {
				t.Errorf("%s of the manager's answered form = %d %s, want it told, and no other link", method, shown.Code, shown.Body)
			}
		}

		var kept []struct {
			NodeID string
			Size   int
			Text   string
		}
		text := "CAST(checkpoint AS TEXT)"
		if h.db.DB.Name() == "postgres" {
			text = "convert_from(checkpoint, 'UTF8')"
		}
		if err := h.db.DB.Raw("SELECT node_id, LENGTH(checkpoint) AS size, "+text+" AS text FROM execution_waits WHERE execution_id = ? ORDER BY id", executionID).Scan(&kept).Error; err != nil {
			t.Fatal(err)
		}
		for _, wait := range kept {
			if emptied := wait.Size == 0; emptied != (wait.NodeID == "pause") {
				t.Errorf("the wait at %q keeps %d bytes, want only the pause to keep none", wait.NodeID, wait.Size)
			}
			if short := strings.Contains(wait.Text, "inputLeftOut"); short != (wait.NodeID != "pause" && wait.NodeID != "last") {
				t.Errorf("the wait at %q keeps %.300s, want only the open one to hold the run", wait.NodeID, wait.Text)
			}
		}
		if len(kept) != 6 {
			t.Errorf("%d waits, want all six: %+v", len(kept), kept)
		}
		waitForStatus(t, h, executionID, execution.StatusWaiting)
	})
}

// waitsAt waits until a run waits at a node, and returns the token of that wait.
func (h harness) waitsAt(t *testing.T, executionID, nodeID string) string {
	t.Helper()
	for began := time.Now(); time.Since(began) < 10*time.Second; time.Sleep(10 * time.Millisecond) {
		if wait, err := h.runtime.ActiveWait(context.Background(), h.tenant, executionID); err == nil && wait.NodeID == nodeID {
			return wait.ResumeToken
		}
	}
	t.Fatalf("the run does not wait at %q", nodeID)
	return ""
}
