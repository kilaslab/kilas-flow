package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// oneTrigger is a cursor store holding a single daily trigger, and the version
// it polls for.
type oneTrigger struct {
	node workflow.Node
	row  repository.PollCursor
}

func (store *oneTrigger) ClaimDue(_ context.Context, now time.Time, _ string, _ time.Duration) ([]repository.DuePoll, error) {
	if store.row.NextPollAt.After(now) {
		return nil, nil
	}
	return []repository.DuePoll{{Cursor: store.row, WorkflowVersionID: "v1"}}, nil
}

func (store *oneTrigger) Complete(_ context.Context, _ repository.DuePoll, cursor string, next time.Time, _ string) error {
	store.row.Cursor, store.row.NextPollAt = cursor, &next
	return nil
}

func (store *oneTrigger) GetVersionByID(context.Context, repository.TenantScope, string, string) (workflow.Version, error) {
	return workflow.Version{Document: workflow.Document{Nodes: []workflow.Node{store.node}}}, nil
}

// pollDaily runs a trigger that polls at 09:00 through the real poll service:
// its baseline at 10:00, then arrive, then everything up to noon the next day.
// It answers the items queued and the number of polls that took.
func pollDaily(t *testing.T, handler poller.Handler, node workflow.Node, request engine.Request, arrive func()) ([]map[string]any, int) {
	t.Helper()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	node.ID, node.Name = "trigger", "Trigger"
	parameters := map[string]any{"pollTimes": map[string]any{"item": []any{map[string]any{"mode": "everyDay", "hour": 9.0}}}}
	for key, value := range node.Parameters {
		parameters[key] = value
	}
	node.Parameters = parameters
	store := &oneTrigger{node: node, row: repository.PollCursor{ID: "p", NodeID: node.ID, NodeType: node.Type, NextPollAt: &now}}
	var queued []map[string]any
	service, err := poller.New(poller.Options{
		Cursors: store, Versions: store, Handlers: map[string]poller.Handler{node.Type: handler}, WorkerID: "w",
		Queue: func(_ context.Context, _, _, _, _ string, payload json.RawMessage) error {
			var item map[string]any
			if err := json.Unmarshal(payload, &item); err != nil {
				return err
			}
			queued = append(queued, item)
			return nil
		},
		Request: func(string) engine.Request { return request },
		Clock:   func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if _, err := service.Tick(context.Background()); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	if len(queued) != 0 {
		t.Fatalf("the baseline queued %v", queued)
	}
	arrive()
	polls := 0
	for end := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC); now.Before(end); now = now.Add(time.Minute) {
		if store.row.NextPollAt.After(now) {
			continue
		}
		if _, err := service.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
		polls++
	}
	return queued, polls
}

// wantEach checks that every item from first to last came exactly once.
func wantEach(t *testing.T, items []map[string]any, key, prefix string, first, last int) {
	t.Helper()
	count := map[string]int{}
	for _, item := range items {
		count[fmt.Sprint(item[key])]++
	}
	want := map[string]int{}
	for index := first; index <= last; index++ {
		want[prefix+strconv.Itoa(index)] = 1
	}
	if !reflect.DeepEqual(count, want) {
		t.Errorf("queued %d items (%d different), want %s%d to %s%d once each: %v", len(items), len(count), prefix, first, prefix, last, count)
	}
}

func feedOf(first, last int) string {
	var body strings.Builder
	body.WriteString(`<rss version="2.0"><channel><title>f</title>`)
	for index := last; index >= first; index-- {
		fmt.Fprintf(&body, `<item><title>t</title><guid>g%d</guid></item>`, index)
	}
	body.WriteString(`</channel></rss>`)
	return body.String()
}

// A day's worth of entries is more than one batch. The rest follow within
// minutes; before, they were marked as seen and never emitted.
func TestADailyFeedEmitsMoreThanOneBatch(t *testing.T) {
	body := feedOf(1, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }))
	t.Cleanup(server.Close)
	items, polls := pollDaily(t, nodes.NewRSSFeedPoller(localPolicy()),
		workflow.Node{Type: nodes.RssFeedReadTriggerNodeType, Parameters: map[string]any{"feedUrl": server.URL}},
		engine.Request{}, func() { body = feedOf(1, 55) })
	wantEach(t, items, "guid", "g", 11, 55)
	if polls != 3 {
		t.Errorf("took %d polls, want 3 batches of up to 20", polls)
	}
}

// A feed that holds more entries than the watermark remembers used to emit its
// own old entries as new.
func TestAFeedLongerThanTheWatermarkEmitsOnlyWhatIsNew(t *testing.T) {
	body := feedOf(1, 300)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }))
	t.Cleanup(server.Close)
	items, _ := pollDaily(t, nodes.NewRSSFeedPoller(localPolicy()),
		workflow.Node{Type: nodes.RssFeedReadTriggerNodeType, Parameters: map[string]any{"feedUrl": server.URL}},
		engine.Request{}, func() { body = feedOf(6, 305) })
	wantEach(t, items, "guid", "g", 301, 305)
}

// feedTrigger polls feeds one time after another, carrying the cursor along.
type feedTrigger struct {
	t      *testing.T
	server *httptest.Server
	// answers holds each path's current feed.
	answers map[string]string
	cursor  string
}

func newFeedTrigger(t *testing.T) *feedTrigger {
	feed := &feedTrigger{t: t, answers: map[string]string{}}
	feed.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, feed.answers[r.URL.Path])
	}))
	t.Cleanup(feed.server.Close)
	return feed
}

// drain polls until nothing new comes, as a backlog does, and answers what did.
func (feed *feedTrigger) drain(path string) []map[string]any {
	feed.t.Helper()
	var emitted []map[string]any
	for {
		items, next, err := nodes.NewRSSFeedPoller(localPolicy()).Poll(context.Background(), poller.Claim{
			Cursor: repository.PollCursor{Cursor: feed.cursor},
			Node:   workflow.Node{Type: nodes.RssFeedReadTriggerNodeType, Parameters: map[string]any{"feedUrl": feed.server.URL + path}},
		})
		if err != nil {
			feed.t.Fatalf("Poll() error = %v", err)
		}
		feed.cursor = next
		if len(items) == 0 {
			return emitted
		}
		for _, item := range items {
			emitted = append(emitted, item.JSON)
		}
	}
}

// Another feed's entries are not news of the one before it.
func TestAnotherFeedURLStartsANewBaseline(t *testing.T) {
	feed := newFeedTrigger(t)
	feed.answers["/a"], feed.answers["/b"] = feedOf(1, 5), feedOf(1000, 1499)
	feed.drain("/a")
	if emitted := feed.drain("/b"); len(emitted) != 0 {
		t.Fatalf("another feed URL emitted %d entries, want a baseline", len(emitted))
	}
	feed.answers["/b"] = feedOf(1000, 1501)
	wantEach(t, feed.drain("/b"), "guid", "g", 1500, 1501)

	// A cursor from before the URL was kept belongs to the feed it is polled for.
	feed.cursor = `{"seen":["g1","g2","g3","g4"]}`
	wantEach(t, feed.drain("/a"), "guid", "g", 5, 5)
}

// One short answer does not make the trigger forget the entries it left out.
func TestAShortFeedAnswerForgetsNothing(t *testing.T) {
	feed := newFeedTrigger(t)
	feed.answers["/"] = feedOf(1, 300)
	feed.drain("/")
	for _, short := range []string{feedOf(1, 0), feedOf(299, 305)} {
		feed.answers["/"] = short
		feed.drain("/")
	}
	feed.answers["/"] = feedOf(1, 307)
	wantEach(t, feed.drain("/"), "guid", "g", 306, 307)
}

// A feed with nothing in it yet has its baseline: its first entry is new.
func TestTheFirstEntryOfAnEmptyFeedIsEmitted(t *testing.T) {
	feed := newFeedTrigger(t)
	feed.answers["/"] = feedOf(1, 0)
	feed.drain("/")
	feed.answers["/"] = feedOf(1, 1)
	wantEach(t, feed.drain("/"), "guid", "g", 1, 1)
}

// A feed that gives its entries another link on every request, and no guid,
// never runs out of new ones. It is not polled every minute for that.
func TestAFeedThatNeverRunsOutKeepsItsPollTimes(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		var body strings.Builder
		for index := range 50 {
			fmt.Fprintf(&body, `<item><title>t</title><link>https://example.com/%d?session=%d</link></item>`, index, requests)
		}
		_, _ = io.WriteString(w, `<rss version="2.0"><channel><title>f</title>`+body.String()+`</channel></rss>`)
	}))
	t.Cleanup(server.Close)
	_, polls := pollDaily(t, nodes.NewRSSFeedPoller(localPolicy()),
		workflow.Node{Type: nodes.RssFeedReadTriggerNodeType, Parameters: map[string]any{"feedUrl": server.URL}},
		engine.Request{}, func() {})
	if polls != 3 {
		t.Errorf("took %d polls from 09:00 to noon, want the 3 that hold 50 entries", polls)
	}
}

func TestADailyMailboxPollFetchesEveryBatch(t *testing.T) {
	server := startFakeNodesIMAP(t, map[uint32]string{1: multipartMail("old")})
	resolver := &stubCredentials{credential: engine.Credential{ID: "cred-mail", Name: "Mail", Type: nodes.IMAPCredentialType}}
	claim := imapPollClaim(t, server, resolver, "")
	items, polls := pollDaily(t, nodes.NewEmailImapPoller(localPolicy()), claim.Node, claim.Request, func() {
		for uid := uint32(2); uid <= 46; uid++ {
			server.deliver(uid, multipartMail("m"+strconv.Itoa(int(uid))))
		}
	})
	wantEach(t, items, "subject", "m", 2, 46)
	if polls != 3 {
		t.Errorf("took %d polls, want 3 batches of up to 20", polls)
	}
}

func TestADailyDrivePollReadsEveryPage(t *testing.T) {
	arrived := false
	stamp := func(index int) string {
		return time.Date(2026, 12, 22, 11, index, 0, 0, time.UTC).Format("2006-01-02T15:04:05.000Z")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
		files := []map[string]any{}
		for index := 1; arrived && index <= 120 && len(files) < size; index++ {
			at := stamp(index)
			_, after, _ := strings.Cut(r.URL.Query().Get("q"), "createdTime > '")
			if after, _, _ = strings.Cut(after, "'"); after == "" || at > after {
				files = append(files, map[string]any{"id": "f" + strconv.Itoa(index), "createdTime": at})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"files": files})
	}))
	t.Cleanup(server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest(server.URL+"/drive/v3", ""))
	items, polls := pollDaily(t, nodes.NewGoogleDrivePoller(allowing(server)), workflow.Node{
		Type: nodes.GoogleDriveTriggerNodeType, Credentials: map[string]string{nodes.GoogleDriveCredentialType: "cred"},
		Parameters: map[string]any{"triggerOn": "specificFolder", "folderToWatch": "in", "event": "fileCreated"},
	}, secretRequest(server, nodes.GoogleDriveCredentialType), func() { arrived = true })
	wantEach(t, items, "id", "f", 1, 120)
	if polls != 3 {
		t.Errorf("took %d polls, want 3 pages of up to 50", polls)
	}
}

// pagedGmail is a mailbox whose history and message lists come in pages, and
// whose history can be forgotten.
type pagedGmail struct {
	t *testing.T
	// messages is how many the mailbox holds; message N is history record N.
	messages  int
	forgotten int
	// quiet is how many pages of history hold no records before the first that
	// does: changes of kinds the trigger does not ask for.
	quiet    int
	listSize int
	searches []url.Values
	// parameters are the trigger's, and matches what a search with them finds.
	parameters map[string]any
	matches    func(id int) bool
}

func (mailbox *pagedGmail) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if answerGmailMessage(w, r) {
		return
	}
	query := r.URL.Query()
	switch {
	case strings.HasSuffix(r.URL.Path, "/profile"):
		fmt.Fprintf(w, `{"historyId":"%d"}`, mailbox.messages)
	case strings.HasSuffix(r.URL.Path, "/history"):
		start, _ := strconv.Atoi(query.Get("startHistoryId"))
		if start < mailbox.forgotten {
			http.Error(w, "expired", http.StatusNotFound)
			return
		}
		if page, _ := strconv.Atoi(query.Get("pageToken")); page < mailbox.quiet {
			fmt.Fprintf(w, `{"historyId":"%d","nextPageToken":"%d"}`, mailbox.messages, page+1)
			return
		}
		records := []map[string]any{}
		for id := start + 1; id <= mailbox.messages && len(records) < 100; id++ {
			records = append(records, map[string]any{"id": strconv.Itoa(id),
				"messagesAdded": []any{map[string]any{"message": map[string]any{"id": "m" + strconv.Itoa(id)}}}})
		}
		answer := map[string]any{"historyId": strconv.Itoa(mailbox.messages), "history": records}
		if start+len(records) < mailbox.messages {
			answer["nextPageToken"] = "more"
		}
		_ = json.NewEncoder(w).Encode(answer)
	case strings.HasSuffix(r.URL.Path, "/messages"):
		mailbox.searches = append(mailbox.searches, query)
		limit, _ := strconv.Atoi(query.Get("maxResults"))
		skip, _ := strconv.Atoi(query.Get("pageToken"))
		found := []map[string]any{}
		for id := mailbox.messages; id > 0; id-- {
			if mailbox.matches == nil || mailbox.matches(id) {
				found = append(found, map[string]any{"id": "m" + strconv.Itoa(id)})
			}
		}
		listed := found[min(skip, len(found)):min(skip+min(limit, mailbox.listSize), len(found))]
		answer := map[string]any{"messages": listed}
		if skip += len(listed); skip < len(found) {
			answer["nextPageToken"] = strconv.Itoa(skip)
		}
		_ = json.NewEncoder(w).Encode(answer)
	default:
		mailbox.t.Errorf("unexpected request %s", r.URL)
	}
}

func (mailbox *pagedGmail) poll(arrive func()) ([]map[string]any, int) {
	mailbox.t.Helper()
	server := httptest.NewServer(mailbox)
	mailbox.t.Cleanup(server.Close)
	mailbox.t.Cleanup(nodes.SetGoogleAPIRootsForTest("", server.URL+"/gmail/v1"))
	return pollDaily(mailbox.t, nodes.NewGmailPoller(allowing(server)), workflow.Node{
		Type: nodes.GmailTriggerNodeType, Credentials: map[string]string{nodes.GmailCredentialType: "cred"},
		Parameters: mailbox.parameters,
	}, secretRequest(server, nodes.GmailCredentialType), arrive)
}

// Gmail answers history a page at a time, each with the mailbox's newest
// history ID. Stored after the first page, that ID skipped all the others.
func TestADailyGmailPollReadsEveryHistoryPage(t *testing.T) {
	mailbox := &pagedGmail{t: t, messages: 5, listSize: 500}
	items, polls := mailbox.poll(func() { mailbox.messages = 255 })
	wantEach(t, items, "id", "m", 6, 255)
	if polls != 3 {
		t.Errorf("took %d polls, want 3 pages of up to 100", polls)
	}
}

// A page of history can hold no records and still not be the last.
func TestGmailReadsPastAnEmptyHistoryPage(t *testing.T) {
	for _, quiet := range []int{1, 3, 40} {
		mailbox := &pagedGmail{t: t, messages: 5, listSize: 500}
		items, _ := mailbox.poll(func() { mailbox.messages, mailbox.quiet = 8, quiet })
		t.Logf("after %d empty pages", quiet)
		wantEach(t, items, "id", "m", 6, 8)
	}
}

// Once Gmail has forgotten the stored history ID, the trigger searches for what
// arrived since its last poll instead of taking the newest 25, and reads the
// history from there on.
func TestGmailCatchesUpWhenHistoryIsForgotten(t *testing.T) {
	mailbox := &pagedGmail{t: t, messages: 5, listSize: 60, parameters: map[string]any{"filters": map[string]any{"q": "is:unread"}}}
	items, polls := mailbox.poll(func() { mailbox.messages, mailbox.forgotten = 155, 100 })
	wantEach(t, items, "id", "m", 6, 155)
	if polls != 2 {
		t.Errorf("took %d polls, want 2 batches of up to 100", polls)
	}
	since := time.Date(2026, 12, 22, 9, 55, 0, 0, time.UTC).Unix()
	if want := fmt.Sprintf("(is:unread) after:%d", since); mailbox.searches[len(mailbox.searches)-1].Get("q") != want {
		t.Errorf("searched %q, want %q: the trigger's own filter, since the last poll", mailbox.searches[len(mailbox.searches)-1].Get("q"), want)
	}
	if items[0]["id"] != "m6" {
		t.Errorf("the first message queued is %v, want the oldest", items[0]["id"])
	}
}

// The first poll searches with the trigger's filters and every later one used to
// read the mailbox's history, which has none: any new mail started a run.
func TestTheGmailTriggersFiltersHoldAfterTheFirstPoll(t *testing.T) {
	since := time.Date(2026, 12, 22, 9, 55, 0, 0, time.UTC).Unix()
	for name, test := range map[string]struct {
		parameters map[string]any
		q          string
		labels     []string
	}{
		"a search":              {map[string]any{"q": "subject:invoice OR subject:receipt"}, "(subject:invoice OR subject:receipt) after:%d", nil},
		"a search in filters":   {map[string]any{"filters": map[string]any{"q": "is:starred"}}, "(is:starred) after:%d", nil},
		"a label's name":        {map[string]any{"filters": map[string]any{"labelIds": "orders"}}, "(label:orders) after:%d", nil},
		"label IDs":             {map[string]any{"filters": map[string]any{"labelIds": []any{"Label_7"}}}, "after:%d", []string{"Label_7"}},
		"a sender, only unread": {map[string]any{"filters": map[string]any{"sender": "ada@example.com", "readStatus": "unread"}}, "(from:ada@example.com is:unread) after:%d", nil},
	} {
		t.Run(name, func(t *testing.T) {
			// Every message from 11 on matches; Gmail's search is the judge of it.
			mailbox := &pagedGmail{t: t, messages: 5, listSize: 500, parameters: test.parameters, matches: func(id int) bool { return id > 10 }}
			items, _ := mailbox.poll(func() { mailbox.messages = 14 })
			wantEach(t, items, "id", "m", 11, 14)
			last := mailbox.searches[len(mailbox.searches)-1]
			if want := fmt.Sprintf(test.q, since); last.Get("q") != want || !reflect.DeepEqual(last["labelIds"], test.labels) {
				t.Errorf("searched %q with labels %v, want %q with %v", last.Get("q"), last["labelIds"], want, test.labels)
			}
		})
	}
}

// Gmail's search can find a message later than its history lists it. A search
// reads a few minutes again, and nothing in them twice, however many there are.
func TestAFilteredGmailTriggerReadsAnOverlap(t *testing.T) {
	mailbox := &pagedGmail{t: t, messages: 5, listSize: 500, parameters: map[string]any{"q": "is:unread"}}
	server := httptest.NewServer(mailbox)
	t.Cleanup(server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest("", server.URL+"/gmail/v1"))
	now, cursor := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC), ""
	poll := func() []map[string]any {
		t.Helper()
		var emitted []map[string]any
		// 4 polls take a backlog of 350 messages.
		for range 4 {
			items, next, err := nodes.NewGmailPoller(allowing(server)).Poll(context.Background(), poller.Claim{
				Cursor: repository.PollCursor{Cursor: cursor}, Now: now,
				Node: workflow.Node{Type: nodes.GmailTriggerNodeType, Parameters: mailbox.parameters,
					Credentials: map[string]string{nodes.GmailCredentialType: "cred"}},
				Request: secretRequest(server, nodes.GmailCredentialType),
			})
			if err != nil {
				t.Fatalf("Poll() error = %v", err)
			}
			cursor = next
			for _, item := range items {
				emitted = append(emitted, item.JSON)
			}
			now = now.Add(time.Minute)
		}
		return emitted
	}
	poll()
	mailbox.messages = 355
	mailbox.matches = func(id int) bool { return id != 100 }
	if emitted := poll(); len(emitted) != 349 {
		t.Fatalf("emitted %d messages, want the 349 the search finds", len(emitted))
	}
	mailbox.matches = nil
	wantEach(t, poll(), "id", "m", 100, 100)
}

// Mail from just before the activation is not new, however much of it there is.
func TestAFilteredGmailTriggerIsQuietAboutTheMailItFound(t *testing.T) {
	mailbox := &pagedGmail{t: t, messages: 60, listSize: 500, parameters: map[string]any{"q": "is:unread"}}
	items, _ := mailbox.poll(func() { mailbox.messages = 62 })
	wantEach(t, items, "id", "m", 61, 62)
}

// A cursor from before the search took over holds a history ID and no moment.
// The trigger goes on from its last poll, and takes no old mail for new.
func TestAFilteredGmailTriggerGoesOnFromAnOlderCursor(t *testing.T) {
	mailbox := &pagedGmail{t: t, messages: 60, listSize: 500, parameters: map[string]any{"q": "is:unread"}}
	server := httptest.NewServer(mailbox)
	t.Cleanup(server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest("", server.URL+"/gmail/v1"))
	last := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	mailbox.matches = func(id int) bool { return id > 58 }
	items, _, err := nodes.NewGmailPoller(allowing(server)).Poll(context.Background(), poller.Claim{
		Cursor: repository.PollCursor{Cursor: `{"historyId":"58","seen":["m1"]}`, LastPollAt: &last}, Now: last.Add(time.Minute),
		Node: workflow.Node{Type: nodes.GmailTriggerNodeType, Parameters: mailbox.parameters,
			Credentials: map[string]string{nodes.GmailCredentialType: "cred"}},
		Request: secretRequest(server, nodes.GmailCredentialType),
	})
	if err != nil || len(items) != 2 {
		t.Fatalf("Poll() = %d messages, %v, want the 2 new ones", len(items), err)
	}
	if want := fmt.Sprintf("(is:unread) after:%d", last.Add(-5*time.Minute).Unix()); len(mailbox.searches) != 1 || mailbox.searches[0].Get("q") != want {
		t.Errorf("searched %v, want %q", mailbox.searches, want)
	}
}

// The form shows a poll time's defaults for whatever the document leaves out,
// so the reader has to mean the same by them.
func TestThePollTimesFormShowsWhatTheReaderUses(t *testing.T) {
	registry := sheetsRegistry(t)
	for nodeType := range nodes.PollHandlers(localPolicy()) {
		definition, _ := registry.Get(nodeType, workflow.V(1))
		found := false
		for _, parameter := range definition.Parameters {
			if parameter.Key != "pollTimes" {
				continue
			}
			found = true
			if parameter.Description == "" {
				t.Errorf("%s: pollTimes has no description", nodeType)
			}
			for _, option := range parameter.Groups[0].Fields[0].Options {
				sparse := map[string]any{"mode": option.Value}
				full := map[string]any{}
				for _, field := range parameter.Groups[0].Fields {
					full[field.Key] = field.Default
				}
				full["mode"] = option.Value
				if option.Value == "custom" {
					sparse["cronExpression"], full["cronExpression"] = "0 9 * * *", "0 9 * * *"
				}
				read := func(item map[string]any) (string, error) {
					node := workflow.Node{ID: "n", Type: nodeType, Parameters: map[string]any{"pollTimes": map[string]any{"item": []any{item}}}}
					now := time.Date(2026, 12, 23, 10, 20, 0, 0, time.UTC)
					next := nodes.ExtractPolls(workflow.Document{Nodes: []workflow.Node{node}})[0].Reschedule(now.AddDate(1, 0, 0), now)
					return next.String(), definition.ValidateNew(node)
				}
				left, leftErr := read(sparse)
				right, rightErr := read(full)
				if leftErr != nil || rightErr != nil || left != right {
					t.Errorf("%s, %v: left out = %s (%v), as the form shows it = %s (%v)", nodeType, option.Value, left, leftErr, right, rightErr)
				}
			}
			bad := workflow.Node{Parameters: map[string]any{"pollTimes": map[string]any{"item": []any{map[string]any{"mode": "hourly"}}}}}
			if err := definition.ValidateNew(bad); err == nil || !strings.Contains(err.Error(), `mode "hourly" is not known`) {
				t.Errorf("%s: ValidateNew() = %v, want the unknown mode refused", nodeType, err)
			}
		}
		if !found {
			t.Errorf("%s offers no poll times", nodeType)
		}
	}
}
