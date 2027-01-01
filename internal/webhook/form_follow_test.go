package webhook_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const followSecret = "a secret every server of one installation has"

// countedRuns counts the reads a followed form makes of its runs.
type countedRuns struct {
	webhook.FollowedRuns
	loaded, documents atomic.Int64
}

func (runs *countedRuns) Get(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error) {
	runs.loaded.Add(1)
	return runs.FollowedRuns.Get(ctx, tenant, executionID)
}

func (runs *countedRuns) RanDocument(ctx context.Context, tenant repository.TenantScope, record execution.Record) (workflow.Document, error) {
	runs.documents.Add(1)
	return runs.FollowedRuns.RanDocument(ctx, tenant, record)
}

// countedWaits counts how often a form page looks where its run is.
type countedWaits struct {
	webhook.FormWaits
	looks atomic.Int64
}

func (waits *countedWaits) ExecutionState(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Status, bool, error) {
	waits.looks.Add(1)
	return waits.FormWaits.ExecutionState(ctx, tenant, executionID)
}

// followingSite is a formSite that keeps somebody through a pause, with a
// worker whose timers fire. Every server of an installation has the secret.
func followingSite(t *testing.T, h harness, secret string) formSite {
	t.Helper()
	site, _, _ := countedSite(t, h, secret)
	return site
}

func countedSite(t *testing.T, h harness, secret string) (formSite, *countedRuns, *countedWaits) {
	t.Helper()
	triggers := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(triggers); err != nil {
		t.Fatalf("RegisterTriggerKinds() error = %v", err)
	}
	runs := &countedRuns{FollowedRuns: repository.NewExecutionStore(h.db.DB)}
	follow, err := webhook.NewFormFollow([]byte(secret), h.registry, triggers, runs)
	if err != nil {
		t.Fatalf("NewFormFollow() error = %v", err)
	}
	h.handler.(*webhook.Handler).WithFormFollow(follow)
	waits := &countedWaits{FormWaits: h.runtime}
	return formSite{h: h, pages: webhook.NewFormWaiting(waits, webhook.Limits{ResponseTimeout: 5 * time.Second}).WithFormFollow(follow)}, runs, waits
}

// timers runs h's due waits and its queue until the test ends, or until what
// it returns is called.
func timers(t *testing.T, h harness) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			_, _ = h.runtime.SweepWaits(ctx)
			if worked, _ := h.runtime.RunOnce(ctx); !worked {
				time.Sleep(10 * time.Millisecond)
			}
		}
	}()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

func formPageNode(id, title string) workflow.Node {
	return workflow.Node{ID: id, Name: title, Type: nodes.FormNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{
		"options": map[string]any{"formTitle": title}, "formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Age"}}},
	}}
}

func pauseNode(seconds float64) workflow.Node {
	return workflow.Node{ID: "pause", Name: "Pause", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"resume": "timeInterval", "amount": seconds, "unit": "seconds"}}
}

func endingNode(parameters map[string]any) workflow.Node {
	parameters["operation"] = "completion"
	return workflow.Node{ID: "ending", Name: "Ending", Type: nodes.FormNodeType, TypeVersion: workflow.V(1), Parameters: parameters}
}

// laterNode is a step that is no page of the form.
func laterNode() workflow.Node {
	return workflow.Node{ID: "later", Name: "Later", Type: "kilasflow.set", TypeVersion: workflow.V(1), Parameters: map[string]any{
		"assignments": map[string]any{"assignments": []any{map[string]any{"id": "a", "name": "sent", "type": "string", "value": "yes"}}},
	}}
}

// also connects two nodes of a document beside the chain it is, on a branch
// that runs after the chain's.
func also(document workflow.Document, source, target string) workflow.Document {
	for index := range document.Nodes {
		if document.Nodes[index].ID == target {
			document.Nodes[index].Position = workflow.Position{Y: 300}
		}
	}
	document.Connections = append(document.Connections, workflow.Connection{
		ID: "also-" + target, Kind: workflow.ConnectionMain,
		Source: workflow.Endpoint{NodeID: source, Port: "main"}, Target: workflow.Endpoint{NodeID: target, Port: "main"},
	})
	return document
}

func thanksNode() workflow.Node {
	return endingNode(map[string]any{"respondWith": "text", "completionTitle": "Your table is ready", "completionMessage": "Table 7 by the window."})
}

func pausingForm(path string, after ...workflow.Node) workflow.Document {
	document := webhookDocument("Pausing form", map[string]any{
		"path": path, "formTitle": "Book a table",
		"formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Name"}}},
	}, after...)
	document.Nodes[0].Type = nodes.FormTriggerNodeType
	return document
}

var refreshHeader = regexp.MustCompile(`^(\d+); url=(/form-waiting/\S+)$`)

// asksAgain checks that an answer is the page of a run that goes on, and
// returns the address the browser asks next and when.
func asksAgain(t *testing.T, answer *httptest.ResponseRecorder) (string, time.Duration) {
	t.Helper()
	if answer.Code != http.StatusAccepted || !strings.Contains(answer.Body.String(), "<h1>One moment</h1>") {
		t.Fatalf("answer = %d %s, want the page of a run that goes on", answer.Code, answer.Body)
	}
	refresh := refreshHeader.FindStringSubmatch(answer.Header().Get("Refresh"))
	if refresh == nil {
		t.Fatalf("Refresh = %q, want a time and a form address", answer.Header().Get("Refresh"))
	}
	if !strings.Contains(answer.Body.String(), `href="`+refresh[2]+`"`) || strings.Contains(answer.Body.String(), "http-equiv") {
		t.Errorf("page has no link to %s, or still a meta refresh, which a sandboxed page ignores:\n%s", refresh[2], answer.Body)
	}
	seconds, _ := strconv.Atoi(refresh[1])
	return refresh[2], time.Duration(seconds) * time.Second
}

// browse does what a browser does from an address on: it asks again when told
// to, and stops at a redirect or at a page that stays.
func (site formSite) browse(t *testing.T, address string) *httptest.ResponseRecorder {
	t.Helper()
	for range 10 {
		answer := site.do(t, http.MethodGet, address, nil)
		if answer.Code != http.StatusAccepted {
			return answer
		}
		var again time.Duration
		address, again = asksAgain(t, answer)
		time.Sleep(again)
	}
	t.Fatal("the browser asked ten times and is nowhere")
	return nil
}

// A pause of a few seconds between a page and the ending: the person sees that
// something is going on and then the author's own last screen.
func TestAPauseBeforeTheEndingKeepsThePersonToTheEnd(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		site := followingSite(t, h, followSecret)
		timers(t, h)
		trigger := h.url(t, h.activate(t, pausingForm("pages", formPageNode("page", "How old"), pauseNode(4), thanksNode())))
		page := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))

		waiting, _ := asksAgain(t, site.do(t, http.MethodPost, page, url.Values{"Age": {"36"}}))
		if waiting != page {
			t.Errorf("the browser asks %s again, want the page's own address %s", waiting, page)
		}
		// Back, a second press: the same question, and nothing sent twice.
		if again := next(t, site.do(t, http.MethodPost, page, url.Values{"Age": {"99"}})); again != page {
			t.Errorf("a second press leads to %s, want %s", again, page)
		}

		ending := next(t, site.browse(t, waiting))
		for visit := range 2 { // The second is a reload.
			shown := site.do(t, http.MethodGet, ending, nil)
			if shown.Code != http.StatusOK || !strings.Contains(shown.Body.String(), "Your table is ready") || !strings.Contains(shown.Body.String(), "Table 7 by the window.") {
				t.Fatalf("visit %d of the ending = %d %s", visit+1, shown.Code, shown.Body)
			}
		}
		record := waitForStatus(t, h, h.lastExecution(t), execution.StatusSucceeded)
		if !strings.Contains(string(record.Output), `"Age":"36"`) || h.queuedCount() != 1 {
			t.Errorf("%d runs, output = %s, want one run with the first answer", h.queuedCount(), record.Output)
		}
	})
}

// The first page of a form has no address of its own to ask from. It is given
// one, which any server of the installation answers and which says nothing.
func TestAPauseAfterTheFirstPageIsFollowedOnAnyServer(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		first, second := followingSite(t, h, followSecret), followingSite(t, newHarnessOn(t, h.db, h.tenant), followSecret)
		timers(t, h)
		trigger := h.url(t, h.activate(t, pausingForm("first", pauseNode(4), endingNode(map[string]any{
			"respondWith": "redirect", "redirectUrl": "https://example.test/welcome",
		}))))
		answers := url.Values{"Name": {"Ada"}, sendKeyField: {first.openForm(t, trigger)}}
		address := next(t, first.do(t, http.MethodPost, trigger, answers))
		executionID := h.lastExecution(t)
		if !strings.HasPrefix(address, engine.FormWaitingPrefix+"/run.") || strings.Contains(address, executionID) {
			t.Fatalf("address = %s, want a sealed one", address)
		}
		wait, err := h.runtime.ActiveWait(context.Background(), h.tenant, executionID)
		if err != nil {
			t.Fatalf("ActiveWait() error = %v", err)
		}
		// The page posted again, by a double click: the same run.
		next(t, second.do(t, http.MethodPost, trigger, answers))
		if runs := countRows(t, h, "executions"); runs != 1 {
			t.Fatalf("%d runs, want 1", runs)
		}
		asked := second.do(t, http.MethodGet, address, nil)
		asksAgain(t, asked)
		for _, secret := range []string{executionID, wait.ResumeToken, h.tenant.ID} {
			if strings.Contains(asked.Body.String(), secret) || strings.Contains(asked.Header().Get("Refresh"), secret) {
				t.Errorf("the page tells %q:\n%s", secret, asked.Body)
			}
		}
		ending := next(t, second.browse(t, address))
		if shown := first.do(t, http.MethodGet, ending, nil); shown.Code != http.StatusSeeOther || shown.Header().Get("Location") != "https://example.test/welcome" {
			t.Fatalf("ending = %d to %q", shown.Code, shown.Header().Get("Location"))
		}
		// Back from there: the form is through, and sends nobody on again.
		waitForStatus(t, h, executionID, execution.StatusSucceeded)
		if back := first.do(t, http.MethodGet, address, nil); back.Code != http.StatusOK || !strings.Contains(back.Body.String(), "Form submitted") {
			t.Errorf("back = %d %s", back.Code, back.Body)
		}
	})
}

// A pause that is nearly over is part of sending the page, without a page in
// between that would only flash.
func TestTheEndOfAPauseIsSatOut(t *testing.T) {
	h := newHarness(t)
	site := followingSite(t, h, followSecret)
	timers(t, h)
	trigger := h.url(t, h.activate(t, pausingForm("short", pauseNode(1), formPageNode("page", "How old"))))
	page := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
	if shown := site.do(t, http.MethodGet, page, nil); !strings.Contains(shown.Body.String(), "How old") {
		t.Fatalf("next page = %d %s", shown.Code, shown.Body)
	}
}

// Nobody is kept for a pause that is long, or that no page of the form comes
// after: they are thanked at once, as they always were.
func TestAPauseNotWorthWaitingForIsAnsweredAtOnce(t *testing.T) {
	mail := laterNode()
	off := thanksNode()
	off.Disabled = true
	for name, after := range map[string][]workflow.Node{
		"long":               {formPageNode("page", "How old"), pauseNode(600), thanksNode()},
		"nothing after it":   {formPageNode("page", "How old"), pauseNode(30), mail},
		"a page that is off": {formPageNode("page", "How old"), pauseNode(30), off},
		"a manager's form":   {formPageNode("page", "How old"), pauseNode(30), waitForm(nil), thanksNode()},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			site := followingSite(t, h, followSecret)
			timers(t, h)
			trigger := h.url(t, h.activate(t, pausingForm("not-kept", after...)))
			page := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
			answer := site.do(t, http.MethodPost, page, url.Values{"Age": {"36"}})
			if answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), "Form submitted") {
				t.Fatalf("answer = %d %s, want thanks", answer.Code, answer.Body)
			}
		})
	}
}

// The run holds a branch with a page back while another one pauses: that page
// comes after the pause too.
func TestAPageOnABranchPutOffIsWaitedFor(t *testing.T) {
	h := newHarness(t)
	site := followingSite(t, h, followSecret)
	timers(t, h)
	document := pausingForm("branches", pauseNode(30), laterNode())
	document.Nodes = append(document.Nodes, formPageNode("page", "How old"))
	trigger := h.url(t, h.activate(t, also(document, "trigger", "page")))
	address := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
	if _, again := asksAgain(t, site.do(t, http.MethodGet, address, nil)); again != 10*time.Second {
		t.Errorf("the browser asks again in %s, want ten seconds of a pause of thirty", again)
	}
}

// A run that fails or is stopped while it pauses is told, not waited for.
func TestARunThatEndsBadlyInAPauseIsTold(t *testing.T) {
	fail := workflow.Node{ID: "fail", Name: "Fail", Type: "kilasflow.stopAndError", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"errorType": "errorMessage", "errorMessage": "the kitchen is closed"}}
	for _, cancelled := range []bool{false, true} {
		t.Run("cancelled "+strconv.FormatBool(cancelled), func(t *testing.T) {
			h := newHarness(t)
			site := followingSite(t, h, followSecret)
			timers(t, h)
			document := pausingForm("bad", pauseNode(4), fail)
			document.Nodes = append(document.Nodes, thanksNode())
			trigger := h.url(t, h.activate(t, also(document, "pause", "ending")))
			address := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
			asksAgain(t, site.do(t, http.MethodGet, address, nil))
			if cancelled {
				if _, err := h.runtime.Cancel(context.Background(), h.tenant, h.lastExecution(t)); err != nil {
					t.Fatalf("Cancel() error = %v", err)
				}
			}
			answer := site.browse(t, address)
			if answer.Code != http.StatusInternalServerError || !strings.Contains(answer.Body.String(), "Your answers were received, but") {
				t.Fatalf("answer = %d %s, want the page of a run that did not finish", answer.Code, answer.Body)
			}
			if strings.Contains(answer.Body.String(), "kitchen") {
				t.Errorf("the page tells why the run failed:\n%s", answer.Body)
			}
		})
	}
}

// Only the address the server made is answered, only by asking, only outside
// an embed session, and only for a while.
func TestARunsAddressIsNoWayIntoAnythingElse(t *testing.T) {
	h := newHarness(t)
	site := followingSite(t, h, followSecret)
	timers(t, h)
	trigger := h.url(t, h.activate(t, pausingForm("sealed", pauseNode(4), thanksNode())))
	address := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))

	ask := func(pages http.Handler, method, target string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		pages.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
		return recorder
	}
	changed := []byte(address)
	if changed[len(changed)-5]++; changed[len(changed)-5] > 'y' {
		changed[len(changed)-5] = 'A'
	}
	for name, target := range map[string]string{
		"changed": string(changed), "cut": address[:len(address)-6], "empty": engine.FormWaitingPrefix + "/run.",
		"a run's id": engine.FormWaitingPrefix + "/run." + h.lastExecution(t),
	} {
		if answer := ask(site.pages, http.MethodGet, target); answer.Code != http.StatusNotFound {
			t.Errorf("%s address = %d %s, want 404", name, answer.Code, answer.Body)
		}
	}
	elsewhere := followingSite(t, newHarnessOn(t, h.db, h.tenant), "another installation has another secret")
	if answer := ask(elsewhere.pages, http.MethodGet, address); answer.Code != http.StatusNotFound {
		t.Errorf("another installation = %d, want 404", answer.Code)
	}
	if answer := ask(webhook.NewFormWaiting(h.runtime, webhook.Limits{}), http.MethodGet, address); answer.Code != http.StatusNotFound {
		t.Errorf("a server that follows nobody = %d, want 404", answer.Code)
	}
	if answer := ask(site.pages, http.MethodPost, address); answer.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d, want 405", answer.Code)
	}
	site.pages.WithEmbedCheck(func(context.Context) bool { return true })
	if answer := ask(site.pages, http.MethodGet, address); answer.Code != http.StatusForbidden {
		t.Errorf("embed session = %d, want 403", answer.Code)
	}
	site.pages.WithEmbedCheck(func(context.Context) bool { return false })

	next(t, site.browse(t, address)) // The ending is there and waits.
	site.pages.WithClockForTest(func() time.Time { return time.Now().Add(11 * time.Minute) })
	late := ask(site.pages, http.MethodGet, address)
	if late.Code != http.StatusOK || late.Header().Get("Location") != "" || !strings.Contains(late.Body.String(), "Form submitted") {
		t.Errorf("eleven minutes later = %d to %q, want thanks and no way on", late.Code, late.Header().Get("Location"))
	}
}

func TestAPauseSpeaksTheVisitorsLanguage(t *testing.T) {
	h := newHarness(t)
	site := followingSite(t, h, followSecret)
	timers(t, h)
	trigger := h.url(t, h.activate(t, pausingForm("bahasa", pauseNode(20), thanksNode())))
	address := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
	request := httptest.NewRequest(http.MethodGet, address, nil)
	request.Header.Set("Accept-Language", "id-ID,id;q=0.9,en;q=0.8")
	recorder := httptest.NewRecorder()
	site.pages.ServeHTTP(recorder, request)
	assertShows(t, recorder.Body.String(), `<html lang="id">`, "<title>Tunggu sebentar</title>", "Halaman ini lanjut sendiri.", ">Cek sekarang</a>")
}

// waitForm is a Wait that serves a form of its own: a manager's say.
func waitForm(parameters map[string]any) workflow.Node {
	all := map[string]any{"resume": "form", "formTitle": "For the manager", "formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Decision"}}}}
	for key, value := range parameters {
		all[key] = value
	}
	return workflow.Node{ID: "manager", Name: "Manager", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1), Parameters: all}
}

// limited has a Wait's form go on by itself after an hour, which makes it a
// timer like a pause is.
var limited = map[string]any{"limitWaitTime": true, "limitType": "afterTimeInterval", "limitAmount": 1.0, "limitUnit": "hours"}

func refreshAfter(t *testing.T, answer *httptest.ResponseRecorder) time.Duration {
	t.Helper()
	_, again := asksAgain(t, answer)
	return again
}

func (site formSite) at(age time.Duration) formSite {
	site.pages.WithClockForTest(func() time.Time { return time.Now().Add(age) })
	return site
}

func wantThanks(t *testing.T, what string, answer *httptest.ResponseRecorder, words string) {
	t.Helper()
	if answer.Code != http.StatusOK || answer.Header().Get("Refresh") != "" || !strings.Contains(answer.Body.String(), "Form submitted") || !strings.Contains(answer.Body.String(), words) {
		t.Fatalf("%s = %d to %q, refresh %q, want thanks with %q:\n%s", what, answer.Code, answer.Header().Get("Location"), answer.Header().Get("Refresh"), words, answer.Body)
	}
}

// A run that works for long costs the database little: each question looks a
// few times, the questions come further apart, and after ten minutes the
// person is thanked, at the page's own address too.
func TestARunThatWorksForLongIsAskedAboutLessAndLess(t *testing.T) {
	h := newHarness(t)
	site, _, waits := countedSite(t, h, followSecret)
	stop := timers(t, h)
	trigger := h.url(t, h.activate(t, pausingForm("slow", formPageNode("page", "How old"), laterNode())))
	page := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
	stop() // From here on no worker takes the run: it stays queued.
	asksAgain(t, site.do(t, http.MethodPost, page, url.Values{"Age": {"36"}}))
	sealed := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Grace"}}))

	for name, address := range map[string]string{"the page": page, "the run": sealed} {
		waits.looks.Store(0)
		if again := refreshAfter(t, site.at(0).do(t, http.MethodGet, address, nil)); again != 2*time.Second {
			t.Errorf("%s: a new run is asked about in %s, want 2s", name, again)
		}
		// 2 s at 25 ms were 81 looks.
		if looks := waits.looks.Load(); looks > 25 {
			t.Errorf("%s: %d looks at the run in one question, want at most 25", name, looks)
		}
		if again := refreshAfter(t, site.at(time.Minute).do(t, http.MethodGet, address, nil)); again < 6*time.Second || again > 9*time.Second {
			t.Errorf("%s: after a minute it is asked about in %s, want about 6s", name, again)
		}
		if again := refreshAfter(t, site.at(5*time.Minute).do(t, http.MethodGet, address, nil)); again != 10*time.Second {
			t.Errorf("%s: after five minutes it is asked about in %s, want 10s", name, again)
		}
		waits.looks.Store(0)
		wantThanks(t, name+" after eleven minutes", site.at(11*time.Minute).do(t, http.MethodGet, address, nil), "Your response has been recorded.")
		if looks := waits.looks.Load(); looks > 1 {
			t.Errorf("%s: %d looks at a run nobody waits for any more, want at most 1", name, looks)
		}
	}
}

// Many tabs that ask about one run are told to ask later, and stay on the
// page that does.
func TestARunIsAskedAboutOnlySoOften(t *testing.T) {
	h := newHarness(t)
	site := followingSite(t, h, followSecret)
	timers(t, h)
	address := func(path string) string {
		trigger := h.url(t, h.activate(t, pausingForm(path, pauseNode(60), thanksNode())))
		return next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
	}
	busy, other := address("busy"), address("other")
	for range 30 {
		asksAgain(t, site.do(t, http.MethodGet, busy, nil))
	}
	refused := site.do(t, http.MethodGet, busy, nil)
	if refused.Code != http.StatusTooManyRequests || refused.Header().Get("Retry-After") == "" || refused.Header().Get("Refresh") != "10; url="+busy || !strings.Contains(refused.Body.String(), "One moment") {
		t.Fatalf("the 31st question = %d %v %s, want the same page, asked for in ten seconds", refused.Code, refused.Header(), refused.Body)
	}
	asksAgain(t, site.do(t, http.MethodGet, other, nil))
}

// A run its workflow does not keep is deleted minutes after it ended. Whoever
// comes back to its address then reads the author's thanks, however long, and
// not that something is still going on.
func TestARunThatIsNoLongerThereIsOver(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		site, runs, _ := countedSite(t, h, followSecret)
		words := strings.Repeat("Bring this page and your ID to the desk. ", 40) + "See you on Friday."
		never := workflow.Node{ID: "never", Name: "Never", Type: "kilasflow.if", TypeVersion: workflow.V(1), Parameters: map[string]any{
			"conditions": []any{map[string]any{"field": "Name", "operator": "equals", "value": "nobody"}},
		}}
		document := pausingForm("unsaved", never, formPageNode("page", "Not on this path"))
		document.Connections[1].Source.Port = "true"
		document.Nodes[0].Parameters["options"] = map[string]any{"responseData": words}
		trigger := h.url(t, h.activate(t, document))
		address := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}})) // No worker yet.
		if len(address) > 1000 {
			t.Errorf("the address has %d characters, want one every proxy passes on", len(address))
		}
		timers(t, h)
		executionID := h.lastExecution(t)
		waitForStatus(t, h, executionID, execution.StatusSucceeded)
		wantThanks(t, "a run that ended", site.do(t, http.MethodGet, address, nil), words)

		store := repository.NewExecutionStore(h.db.DB)
		if marked, err := store.MarkUnsaved(context.Background(), h.tenant, executionID, time.Now().Add(-time.Minute)); err != nil || !marked {
			t.Fatalf("MarkUnsaved() = %v, %v", marked, err)
		}
		if gone, err := store.DiscardUnsaved(context.Background(), time.Now(), 0, func(string, string) error { return nil }); err != nil || gone != 1 {
			t.Fatalf("DiscardUnsaved() = %d, %v", gone, err)
		}
		wantThanks(t, "a run that was discarded", site.do(t, http.MethodGet, address, nil), words)
		wantThanks(t, "the same after eleven minutes", site.at(11*time.Minute).do(t, http.MethodGet, address, nil), words)
		if loaded := runs.loaded.Load(); loaded != 0 {
			t.Errorf("the whole run was loaded %d times, want never", loaded)
		}
	})
}

// An ending says what came of the run. One whose run was stopped before
// anybody opened it is not shown; one that was shown stays.
func TestAnEndingOfARunThatWasStopped(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		site := followingSite(t, h, followSecret)
		stop := timers(t, h)
		trigger := h.url(t, h.activate(t, pausingForm("stopped", thanksNode())))
		stopRun := func() {
			if _, err := h.runtime.Cancel(context.Background(), h.tenant, h.lastExecution(t)); err != nil {
				t.Fatalf("Cancel() error = %v", err)
			}
		}
		unseen := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
		stopRun()
		for visit := range 2 {
			answer := site.do(t, http.MethodGet, unseen, nil)
			if answer.Code != http.StatusInternalServerError || strings.Contains(answer.Body.String(), "Your table is ready") || !strings.Contains(answer.Body.String(), "Your answers were received, but") {
				t.Fatalf("visit %d of an ending whose run was stopped = %d %s", visit+1, answer.Code, answer.Body)
			}
		}

		seen := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Grace"}}))
		stop() // The run is still going on when it is stopped.
		site.do(t, http.MethodGet, seen, nil)
		stopRun()
		if answer := site.do(t, http.MethodGet, seen, nil); answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), "Your table is ready") {
			t.Fatalf("a reload of an ending that was shown = %d %s", answer.Code, answer.Body)
		}
	})
}

// A browser asks several times in one pause. That reads the workflow once per
// server, and loads the run, with all that its nodes put out, only where nobody
// said which version it is.
func TestAPauseIsLookedUpOnce(t *testing.T) {
	h := newHarness(t)
	site, runs, _ := countedSite(t, h, followSecret)
	timers(t, h)
	trigger := h.url(t, h.activate(t, pausingForm("reads", pauseNode(60), formPageNode("page", "How old"), thanksNode())))
	sealed := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
	for range 5 {
		asksAgain(t, site.do(t, http.MethodGet, sealed, nil))
	}
	if loaded, documents := runs.loaded.Load(), runs.documents.Load(); loaded != 0 || documents != 1 {
		t.Errorf("after the first page: %d loads of the run and %d of its workflow, want 0 and 1", loaded, documents)
	}

	trigger = h.url(t, h.activate(t, pausingForm("reads-2", formPageNode("page", "How old"), pauseNode(60), thanksNode())))
	page := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
	runs.loaded.Store(0)
	runs.documents.Store(0)
	asksAgain(t, site.do(t, http.MethodPost, page, url.Values{"Age": {"36"}}))
	for range 5 {
		asksAgain(t, site.do(t, http.MethodGet, page, nil))
	}
	if loaded, documents := runs.loaded.Load(), runs.documents.Load(); loaded != 0 || documents != 1 {
		t.Errorf("after a later page: %d loads of the run and %d of its workflow, want 0 and 1", loaded, documents)
	}
	other, runs, _ := countedSite(t, newHarnessOn(t, h.db, h.tenant), followSecret)
	for range 5 {
		asksAgain(t, other.do(t, http.MethodGet, page, nil))
	}
	if loaded, documents := runs.loaded.Load(), runs.documents.Load(); loaded != 1 || documents != 1 {
		t.Errorf("on another server: %d loads of the run and %d of its workflow, want 1 and 1", loaded, documents)
	}
}

// Behind a pause, the form of a Wait is a manager's to answer and not the
// submitter's, who is thanked: at once if nothing else could follow.
func TestAWaitsOwnFormIsNotFollowedAfterAPause(t *testing.T) {
	unlimited := map[string]any{}
	for name, limit := range map[string]map[string]any{"without a limit": unlimited, "with a limit": limited} {
		t.Run(name, func(t *testing.T) {
			onEachDatabase(t, func(t *testing.T, h harness) {
				site := followingSite(t, h, followSecret)
				timers(t, h)
				// After the trigger's page, in the request that sends it.
				trigger := h.url(t, h.activate(t, pausingForm("manager-1", pauseNode(1), waitForm(limit), thanksNode())))
				wantThanks(t, "the trigger's page", site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}), "recorded")

				// A page may come on another branch, so the person is kept, and
				// the run reaches the manager's form while they are.
				document := pausingForm("manager-2", formPageNode("page", "How old"), pauseNode(4), waitForm(limit))
				document.Nodes = append(document.Nodes, thanksNode())
				trigger = h.url(t, h.activate(t, also(document, "pause", "ending")))
				page := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
				asksAgain(t, site.do(t, http.MethodPost, page, url.Values{"Age": {"36"}}))
				wantThanks(t, "a later page", site.browse(t, page), "recorded")
				wantThanks(t, "a reload of it", site.do(t, http.MethodGet, page, nil), "recorded")
			})
		})
	}
}

// Without a pause since the page that was submitted, a Wait's own form is the
// form's next page, as it has always been.
func TestAWaitsOwnFormIsFollowedWhenTheRunComesStraightToIt(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		site := followingSite(t, h, followSecret)
		timers(t, h)
		for name, limit := range map[string]map[string]any{"without-a-limit": {}, "with-a-limit": limited} {
			trigger := h.url(t, h.activate(t, pausingForm("straight-"+name, waitForm(limit))))
			manager := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
			assertShows(t, site.do(t, http.MethodGet, manager, nil).Body.String(), "For the manager")

			// A pause before the page they submitted is over and done with.
			trigger = h.url(t, h.activate(t, pausingForm("earlier-"+name, pauseNode(1), formPageNode("page", "How old"), waitForm(limit))))
			page := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
			manager = next(t, site.do(t, http.MethodPost, page, url.Values{"Age": {"36"}}))
			assertShows(t, site.do(t, http.MethodGet, manager, nil).Body.String(), "For the manager")
		}
	})
}

// A form that waited in a run that was stopped was never answered, and doesn't thank for
// answers that nobody gave.
func TestAFormOfARunThatWasStoppedSaysSo(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		site := followingSite(t, h, followSecret)
		timers(t, h)
		trigger := h.url(t, h.activate(t, pausingForm("dropped", formPageNode("page", "How old"), thanksNode())))
		page := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
		if _, err := h.runtime.Cancel(context.Background(), h.tenant, h.lastExecution(t)); err != nil {
			t.Fatalf("Cancel() error = %v", err)
		}
		if sent := site.do(t, http.MethodPost, page, url.Values{"Age": {"36"}}); sent.Code != http.StatusSeeOther || sent.Header().Get("Location") != page {
			t.Errorf("answers sent after that = %d to %q, want the page again", sent.Code, sent.Header().Get("Location"))
		}
		if shown := site.do(t, http.MethodGet, page, nil); shown.Code != http.StatusGone || !strings.Contains(shown.Body.String(), "This form was cancelled and can no longer be submitted.") {
			t.Errorf("the page = %d %s", shown.Code, shown.Body)
		}
	})
}
