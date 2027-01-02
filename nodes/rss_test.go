package nodes_test

// FEAT-kfmq1z: the RSS pair. The read node fetches a real feed over HTTP —
// these tests serve one from a loopback server — and parses both the RSS 2.0
// and the Atom shape into the items n8n's reader produces. The trigger is
// proven through its poll handler: the GUID watermark decides what is new.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const rssSample = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:content="http://purl.org/rss/1.0/modules/content/">
  <channel>
    <title>KilasFlow Blog</title>
    <link>https://blog.example.test</link>
    <description>Notes</description>
    <item>
      <title>First post</title>
      <link>https://blog.example.test/first</link>
      <pubDate>Mon, 26 Oct 2026 08:00:00 +0000</pubDate>
      <guid isPermaLink="false">urn:uuid:1</guid>
      <dc:creator>Ada</dc:creator>
      <category>engineering</category>
      <description>A short teaser</description>
      <content:encoded><![CDATA[<p>The <b>full</b> story of the first post.</p>]]></content:encoded>
    </item>
    <item>
      <title>Second post</title>
      <link>https://blog.example.test/second</link>
      <pubDate>Tue, 27 Oct 2026 08:00:00 +0000</pubDate>
      <guid isPermaLink="false">urn:uuid:2</guid>
      <dc:creator>Grace</dc:creator>
      <category>engineering</category><category>releases</category>
      <description>Another teaser</description>
      <content:encoded><![CDATA[<p>The second post, with more words than a snippet can hold and more words and more words and more words and more words and more words.</p>]]></content:encoded>
    </item>
  </channel>
</rss>`

const atomSample = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>KilasFlow Atom</title>
  <entry>
    <id>urn:uuid:atom-1</id>
    <title>An atom entry</title>
    <link rel="alternate" href="https://blog.example.test/atom-1"/>
    <published>2026-10-26T09:00:00Z</published>
    <updated>2026-10-26T09:30:00Z</updated>
    <author><name>Ada</name></author>
    <summary>Atom summary</summary>
    <content type="html">&lt;p&gt;Atom content&lt;/p&gt;</content>
  </entry>
</feed>`

func feedServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func rssReadIR(t *testing.T, parameters map[string]any) workflow.IRNode {
	t.Helper()
	definition, found := aiRegistry(t).Lookup(nodes.RssFeedReadNodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodes.RssFeedReadNodeType)
	}
	return workflow.IRNode{
		ID: "rss", Name: "RSS Read", Type: nodes.RssFeedReadNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Definition: definition,
	}
}

func runRssRead(t *testing.T, parameters map[string]any) (workflow.NodeOutput, error) {
	t.Helper()
	executor := nodes.NewRSSFeedReadExecutor(localPolicy())
	return executor.Execute(context.Background(), rssReadIR(t, parameters), workflow.NodeInput{}, engine.Request{})
}

func TestTheRssNodesAreTheirOwnTypes(t *testing.T) {
	t.Parallel()

	registry := aiRegistry(t)
	read, found := registry.Get(nodes.RssFeedReadNodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodes.RssFeedReadNodeType)
	}
	if len(read.Inputs) != 1 || read.Inputs[0].Kind != workflow.ConnectionMain {
		t.Errorf("read inputs = %#v, want one main input", read.Inputs)
	}
	trigger, found := registry.Get(nodes.RssFeedReadTriggerNodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodes.RssFeedReadTriggerNodeType)
	}
	if len(trigger.Inputs) != 0 {
		t.Errorf("trigger inputs = %#v, want none", trigger.Inputs)
	}
	if trigger.Parameters[0].Key != "feedUrl" || trigger.Parameters[0].Default != nil {
		t.Errorf("trigger feedUrl = %#v, want it to start empty, not on somebody else's feed", trigger.Parameters[0])
	}
	// The tool form is registered beside its base, with the tool's own naming.
	tool, found := registry.Get(nodes.RssFeedReadToolNodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodes.RssFeedReadToolNodeType)
	}
	if tool.ToolFormOf != nodes.RssFeedReadNodeType {
		t.Errorf("tool form of = %q, want %q", tool.ToolFormOf, nodes.RssFeedReadNodeType)
	}
	if err := tool.Validate(workflow.Node{Parameters: map[string]any{"toolDescription": "read the feed"}}); err != nil {
		t.Errorf("Validate() = %v, want a described tool accepted", err)
	}
	if err := tool.Validate(workflow.Node{Parameters: map[string]any{}}); err == nil || !strings.Contains(err.Error(), "toolDescription is required") {
		t.Errorf("Validate() = %v, want the missing description named", err)
	}
	// The leased poll framework lists exactly what ExtractPolls recognises.
	if _, ok := nodes.PollHandlers(localPolicy())[nodes.RssFeedReadTriggerNodeType]; !ok {
		t.Error("PollHandlers has no RSS handler")
	}
	document := workflow.Document{Nodes: []workflow.Node{{ID: "rss", Type: nodes.RssFeedReadTriggerNodeType, Parameters: map[string]any{}}}}
	if polls := nodes.ExtractPolls(document); len(polls) != 1 || polls[0].NodeType != nodes.RssFeedReadTriggerNodeType {
		t.Fatalf("ExtractPolls() = %#v, want the RSS trigger", polls)
	}
}

func TestRSSReadParsesAnRssFeedIntoN8nShapedItems(t *testing.T) {
	t.Parallel()

	server := feedServer(t, rssSample)
	output, err := runRssRead(t, map[string]any{"url": server.URL, "options": map[string]any{"customFields": "category-extra"}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 1 || len(output[0]) != 2 {
		t.Fatalf("output = %#v, want the feed's two entries", output)
	}
	first := output[0][0].JSON
	if first["title"] != "First post" || first["link"] != "https://blog.example.test/first" {
		t.Errorf("first = %#v, want title and link", first)
	}
	if first["guid"] != "urn:uuid:1" {
		t.Errorf("guid = %#v, want the feed's own identity", first["guid"])
	}
	if first["creator"] != "Ada" {
		t.Errorf("creator = %#v, want dc:creator read", first["creator"])
	}
	if !strings.Contains(first["content"].(string), "full") {
		t.Errorf("content = %#v, want content:encoded read", first["content"])
	}
	if !strings.HasPrefix(first["isoDate"].(string), "2026-10-26T08:00:00") {
		t.Errorf("isoDate = %#v, want the parsed date", first["isoDate"])
	}
	snippet, _ := first["contentSnippet"].(string)
	if !strings.Contains(snippet, "full story") || strings.Contains(snippet, "<") {
		t.Errorf("contentSnippet = %q, want the stripped lead", snippet)
	}
	if categories, _ := first["categories"].([]any); len(categories) != 1 || categories[0] != "engineering" {
		t.Errorf("categories = %#v, want the item's one category", first["categories"])
	}
}

func TestRSSReadTruncatesTheSnippetAndParsesAtom(t *testing.T) {
	t.Parallel()

	server := feedServer(t, atomSample)
	output, err := runRssRead(t, map[string]any{"url": server.URL})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 1 || len(output[0]) != 1 {
		t.Fatalf("output = %#v, want the one atom entry", output)
	}
	entry := output[0][0].JSON
	if entry["guid"] != "urn:uuid:atom-1" || entry["id"] != "urn:uuid:atom-1" {
		t.Errorf("identity = %#v, want the atom id under both keys", entry)
	}
	if entry["link"] != "https://blog.example.test/atom-1" {
		t.Errorf("link = %#v, want the alternate link", entry["link"])
	}
	if entry["creator"] != "Ada" {
		t.Errorf("creator = %#v, want the author name", entry["creator"])
	}
	if !strings.Contains(entry["content"].(string), "Atom content") {
		t.Errorf("content = %#v, want the html content read", entry["content"])
	}
	if !strings.HasPrefix(entry["pubDate"].(string), "2026-10-26T09:00:00") {
		t.Errorf("pubDate = %#v, want the published date", entry["pubDate"])
	}

	rss := feedServer(t, rssSample)
	long, err := runRssRead(t, map[string]any{"url": rss.URL})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	snippet, _ := long[0][1].JSON["contentSnippet"].(string)
	if len([]rune(snippet)) != 120 {
		t.Errorf("snippet = %d runes, want the 120-character cut", len([]rune(snippet)))
	}
}

// What a blog and a podcast give beside the plain entry. An extension's title or
// link is not the entry's.
func TestRSSReadReadsExtensionsBesideTheEntrysOwnElements(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("many more words ", 20)
	server := feedServer(t, `<?xml version="1.0"?>
<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:content="http://purl.org/rss/1.0/modules/content/"
  xmlns:media="http://search.yahoo.com/mrss/" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
<channel><title>C</title><item>
  <title>Episode 7: Coffee</title><itunes:title>Coffee</itunes:title>
  <link>https://pod.example.test/7</link><atom:link href="https://pod.example.test/feed" rel="self"/>
  <pubDate>Fri, 01 Jan 2027 08:00:00 PST</pubDate>
  <dc:creator>Budi</dc:creator>
  <description><![CDATA[<p>The <b>teaser</b>, short &amp; sweet.</p><p>`+long+`end</p>]]></description>
  <content:encoded><![CDATA[<p>The whole article</p>]]></content:encoded>
  <enclosure url="https://pod.example.test/7.mp3" type="audio/mpeg" length="123"/>
  <itunes:duration>12:30</itunes:duration><itunes:image href="https://pod.example.test/7.png"/>
  <author>budi@example.test</author><itunes:author>Budi and friends</itunes:author><media:title>A picture</media:title>
  <media:thumbnail url="https://pod.example.test/t.png"/><source url="https://x.test">A wire</source>
</item></channel></rss>`)
	read := func(text string) map[string]any {
		output, err := runRssRead(t, map[string]any{"url": server.URL, "entryText": text, "options": map[string]any{"customFields": "media:thumbnail, source, title, media:title, itunes:title"}})
		if err != nil || len(output[0]) != 1 {
			t.Fatalf("output = %#v, err = %v", output, err)
		}
		return output[0][0].JSON
	}
	entry := read("feed")
	for key, want := range map[string]any{
		"title": "Episode 7: Coffee", "link": "https://pod.example.test/7", "isoDate": "2027-01-01T16:00:00Z",
		"creator": "Budi", "dc:creator": "Budi", "source": "A wire", "author": "budi@example.test", "media:title": "A picture", "itunes:title": "Coffee",
		"content:encoded": "<p>The whole article</p>", "content:encodedSnippet": "The whole article",
		"contentSnippet":  "The teaser, short & sweet.\n" + long + "end",
		"enclosure":       map[string]any{"url": "https://pod.example.test/7.mp3", "type": "audio/mpeg", "length": "123"},
		"itunes":          map[string]any{"title": "Coffee", "author": "Budi and friends", "duration": "12:30", "image": "https://pod.example.test/7.png"},
		"media:thumbnail": map[string]any{"$": map[string]any{"url": "https://pod.example.test/t.png"}},
	} {
		if !reflect.DeepEqual(entry[key], want) {
			t.Errorf("%s = %#v, want %#v", key, entry[key], want)
		}
	}
	if content, _ := entry["content"].(string); !strings.Contains(content, "teaser") {
		t.Errorf("content = %q, want the description", content)
	}
	// Left alone, the setting gives the whole article and its lead, and no field
	// that a saved workflow didn't get before: a sheet that takes every field would
	// get a column for it.
	entry = read("article")
	if entry["content"] != "<p>The whole article</p>" || entry["contentSnippet"] != "The whole article" {
		t.Errorf("entry = %#v", entry)
	}
	for _, key := range []string{"enclosure", "itunes", "author", "dc:creator", "dc:date", "summary", "comments", "content:encoded"} {
		if value, found := entry[key]; found {
			t.Errorf("%s = %#v, want it only when the setting asks for it", key, value)
		}
	}
}

// A name without a prefix means the last such element with a text, whatever its
// extension, and comes in small letters: what a saved workflow reads.
func TestRSSReadCustomFieldWithoutAPrefixStaysAsItWas(t *testing.T) {
	t.Parallel()

	server := feedServer(t, `<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel><title>C</title><item>
  <title>One</title><author>first</author><itunes:author>second</itunes:author><itunes:author/></item></channel></rss>`)
	output, err := runRssRead(t, map[string]any{"url": server.URL, "options": map[string]any{"customFields": "Author"}})
	if err != nil {
		t.Fatal(err)
	}
	if entry := output[0][0].JSON; entry["author"] != "second" {
		t.Errorf("author = %#v, want the last one", entry["author"])
	}
}

// RSS 1.0 has its items beside the channel, and their dates in Dublin Core.
func TestRSSReadReadsRSS1(t *testing.T) {
	t.Parallel()

	server := feedServer(t, `<?xml version="1.0"?>
<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/">
<channel rdf:about="https://x.test"><title>C</title></channel>
<item rdf:about="https://x.test/1"><title>One</title><link>https://x.test/1</link><dc:date>2027-01-01T08:00+07:00</dc:date></item>
</rdf:RDF>`)
	output, err := runRssRead(t, map[string]any{"url": server.URL})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if entry := output[0][0].JSON; entry["title"] != "One" || entry["link"] != "https://x.test/1" || entry["isoDate"] != "2027-01-01T01:00:00Z" {
		t.Errorf("entry = %#v", entry)
	}
}

// A feed may declare another charset than UTF-8. It was refused as no feed.
func TestRSSReadReadsAFeedInAnotherCharset(t *testing.T) {
	t.Parallel()
	server := feedServer(t, `<?xml version="1.0" encoding="ISO-8859-1"?>`+"<rss version=\"2.0\"><channel><title>Caf\xe9</title><item><title>Men\xfc</title></item></channel></rss>")
	output, err := runRssRead(t, map[string]any{"url": server.URL})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output[0]) != 1 || output[0][0].JSON["title"] != "Menü" {
		t.Errorf("entries = %v, want the one titled Menü", output[0])
	}
}

// A "&" that nobody escaped ended the feed there: the entries before it were all there was,
// and the run succeeded. A feed that is cut off is not read as a short one.
func TestRSSReadReadsTheWholeFeedOrFails(t *testing.T) {
	t.Parallel()
	const head, tail = `<rss version="2.0"><channel><title>C</title><item><title>One</title></item>`, `<item><title>Three</title></item></channel></rss>`
	server := feedServer(t, head+`<item><title>Q&A for R&D,&nbsp;free &amp; open</title></item>`+tail)
	output, err := runRssRead(t, map[string]any{"url": server.URL})
	if err != nil || len(output[0]) != 3 || output[0][1].JSON["title"] != "Q&A for R&D,\u00a0free & open" {
		t.Errorf("entries = %v, %v, want all three", output, err)
	}
	for _, cut := range []string{head + `<item><title>Tw`, atomSample[:strings.Index(atomSample, "</feed>")]} {
		server := feedServer(t, cut)
		if output, err := runRssRead(t, map[string]any{"url": server.URL}); err == nil || !strings.Contains(err.Error(), "the feed cannot be read after entry") {
			t.Errorf("entries = %v, %v, want an error that says where it stops", output, err)
		}
	}
}

// An Atom entry has its text in a summary alone, or as markup that is part of the feed.
func TestRSSReadFindsTheTextOfAnAtomEntry(t *testing.T) {
	t.Parallel()
	abstract := strings.Repeat("An abstract of some length. ", 10)
	for name, test := range map[string]struct {
		text, mode string
		content    any
		snippet    string
	}{
		"a summary alone":             {"<summary>" + abstract + "</summary>", "article", abstract, strings.TrimSpace(abstract[:120])},
		"a summary, as the feed":      {"<summary>" + abstract + "</summary>", "feed", nil, strings.TrimSpace(abstract)},
		"markup":                      {`<content type="xhtml"><div><p>Hello <b>you</b></p></div></content>`, "article", "<div><p>Hello <b>you</b></p></div>", "Hello you"},
		"markup with a summary":       {`<summary>s</summary><content type="xhtml"><p>Hello</p></content>`, "feed", "<p>Hello</p>", "Hello"},
		"text with a summary as well": {"<summary>s</summary><content>Hello</content>", "article", "Hello", "Hello"},
	} {
		server := feedServer(t, `<feed xmlns="http://www.w3.org/2005/Atom"><title>F</title><entry><id>1</id><title>T</title>`+test.text+`</entry></feed>`)
		output, err := runRssRead(t, map[string]any{"url": server.URL, "entryText": test.mode})
		if err != nil {
			t.Fatal(err)
		}
		if entry := output[0][0].JSON; entry["content"] != test.content || entry["contentSnippet"] != test.snippet {
			t.Errorf("%s: content %q and snippet %q, want %q and %q", name, entry["content"], entry["contentSnippet"], test.content, test.snippet)
		}
	}
}

func TestRSSReadRefusesADocumentThatIsNoFeed(t *testing.T) {
	t.Parallel()

	server := feedServer(t, `{"ok": true}`)
	_, err := runRssRead(t, map[string]any{"url": server.URL})
	if err == nil || !strings.Contains(err.Error(), "neither an RSS nor an Atom feed") {
		t.Fatalf("Execute() error = %v, want the non-feed named", err)
	}
}

func TestTheRssPollerWatermarksOnGUIDs(t *testing.T) {
	t.Parallel()

	current := rssSample
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(current))
	}))
	t.Cleanup(server.Close)

	pollerHandler := nodes.NewRSSFeedPoller(localPolicy())
	claim := poller.Claim{
		Node: workflow.Node{
			ID: "rss", Name: "RSS Feed Trigger", Type: nodes.RssFeedReadTriggerNodeType,
			Parameters: map[string]any{"feedUrl": server.URL},
		},
		Request: engine.Request{},
	}

	// First poll: the baseline. The two entries the feed holds are marked and
	// nothing is emitted — activation must not fire for old posts.
	items, cursor, err := pollerHandler.Poll(context.Background(), claim)
	if err != nil {
		t.Fatalf("baseline Poll() error = %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("baseline emitted %d items, want none", len(items))
	}
	if !strings.Contains(cursor, "urn:uuid:1") || !strings.Contains(cursor, "urn:uuid:2") {
		t.Fatalf("cursor = %q, want both GUIDs watermarked", cursor)
	}

	// A new entry appears at the top of the feed; the next poll emits exactly
	// it, and only it.
	current = strings.Replace(rssSample, "    <item>\n      <title>First post</title>",
		`    <item>
      <title>Newest post</title>
      <link>https://blog.example.test/newest</link>
      <pubDate>Wed, 28 Oct 2026 08:00:00 +0000</pubDate>
      <guid isPermaLink="false">urn:uuid:new</guid>
      <description>Fresh</description>
    </item>
    <item>
      <title>First post</title>`, 1)
	claim.Cursor = repository.PollCursor{Cursor: cursor}
	items, next, err := pollerHandler.Poll(context.Background(), claim)
	if err != nil {
		t.Fatalf("second Poll() error = %v", err)
	}
	if len(items) != 1 || items[0].JSON["guid"] != "urn:uuid:new" {
		t.Fatalf("items = %#v, want exactly the new entry", items)
	}
	if !strings.Contains(next, "urn:uuid:new") {
		t.Fatalf("cursor = %q, want the new GUID watermarked", next)
	}

	// Nothing new: no items, cursor held.
	claim.Cursor = repository.PollCursor{Cursor: next}
	items, held, err := pollerHandler.Poll(context.Background(), claim)
	if err != nil {
		t.Fatalf("third Poll() error = %v", err)
	}
	if len(items) != 0 || held != next {
		t.Fatalf("items = %d, cursor = %q, want none and the cursor held", len(items), held)
	}
}

// The link of an entry with an atom:link beside it was not read, so a feed without
// GUIDs was noted without identities. Read now, its old entries are not new.
func TestTheRssPollerStartsNoRunForEntriesThatGainAnIdentity(t *testing.T) {
	t.Parallel()

	item := func(number string) string {
		return `<item><title>` + number + `</title><link>https://x.test/` + number + `</link><atom:link href="https://x.test/feed"/></item>`
	}
	items := item("1") + item("2")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom"><channel><title>C</title>` + items + `</channel></rss>`))
	}))
	defer server.Close()
	handler := nodes.NewRSSFeedPoller(localPolicy())
	claim := poller.Claim{Node: workflow.Node{ID: "rss", Type: nodes.RssFeedReadTriggerNodeType, Parameters: map[string]any{"feedUrl": server.URL}}}
	claim.Cursor.Cursor = `{"url":"` + server.URL + `","seen":["",""],"size":2}`
	poll := func() []workflow.Item {
		found, cursor, err := handler.Poll(context.Background(), claim)
		if err != nil {
			t.Fatal(err)
		}
		claim.Cursor.Cursor = cursor
		return found
	}
	if found := poll(); len(found) != 0 {
		t.Fatalf("started %d runs for old entries", len(found))
	}
	items = item("3") + items
	if found := poll(); len(found) != 1 || found[0].JSON["title"] != "3" {
		t.Errorf("items = %#v, want the new entry", found)
	}
}

// RSS asks an entry for neither a guid nor a link, and one without never started a run.
func TestTheRssPollerKnowsAnEntryByItsTitleAndDate(t *testing.T) {
	t.Parallel()
	item := func(number string) string {
		return `<item><title>Notice</title><pubDate>Mon, 0` + number + ` Jun 2026 08:00:00 +0000</pubDate></item>`
	}
	items := item("1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<rss version="2.0"><channel><title>C</title>` + items + `</channel></rss>`))
	}))
	defer server.Close()
	handler := nodes.NewRSSFeedPoller(localPolicy())
	claim := poller.Claim{Node: workflow.Node{ID: "rss", Type: nodes.RssFeedReadTriggerNodeType, Parameters: map[string]any{"feedUrl": server.URL}}}
	// As a server from before noted it.
	claim.Cursor.Cursor = `{"url":"` + server.URL + `","seen":[""],"size":1}`
	for poll, want := range []int{0, 1, 0} {
		if poll == 1 {
			items = item("2") + items
		}
		found, cursor, err := handler.Poll(context.Background(), claim)
		if err != nil || len(found) != want {
			t.Errorf("poll %d started %d runs, %v, want %d", poll+1, len(found), err, want)
		}
		claim.Cursor.Cursor = cursor
	}
}

func TestTheRssTriggerEmitsItsInputOnAManualRun(t *testing.T) {
	t.Parallel()

	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	definition, _ := aiRegistry(t).Lookup(nodes.RssFeedReadTriggerNodeType, workflow.V(1))
	ir := workflow.IRNode{ID: "rss", Name: "RSS Feed Trigger", Type: nodes.RssFeedReadTriggerNodeType, Definition: definition}
	request := engine.Request{Input: workflow.Item{JSON: map[string]any{"chatInput": "hello"}}}
	output, err := runExecutor(t, executors, nodes.RssFeedReadTriggerExecutorID, ir, workflow.NodeInput{}, request)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 1 || output[0][0].JSON["chatInput"] != "hello" {
		t.Fatalf("output = %#v, want the trigger's input item", output)
	}
}
