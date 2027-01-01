package nodes

// The RSS pair (FEAT-kfmq1z): RSS Read as an ordinary node — it fetches a
// feed over HTTP through the same policy-bound client every outbound request
// uses, and parses it with a small pure-Go RSS 2.0 / Atom reader — and the
// RSS Feed Trigger on the leased poll framework, with a GUID watermark so
// two replicas cannot emit one entry twice.
//
// The parameter keys are n8n's own (`url`, `options.customFields` on the
// read node; `feedUrl`, `pollTimes` on the trigger), so an imported node maps
// by type name alone. n8n's `options.ignoreSSL` is not carried: this server's
// outbound policy checks certificates on every request, and the importer
// says so rather than quietly dropping the flag.
import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html/charset"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	RssFeedReadExecutorID        = "core.rssFeedRead"
	RssFeedReadTriggerExecutorID = "core.rssFeedReadTrigger"

	RssFeedReadNodeType        = "kilasflow.rssFeedRead"
	RssFeedReadTriggerNodeType = "kilasflow.rssFeedReadTrigger"
	// RssFeedReadToolNodeType is the agent-tool form of the read node; it is
	// registered by the tool-form table.
	RssFeedReadToolNodeType = "kilasflow.rssFeedReadTool"
)

// rssPollSeen caps the GUID watermark's memory: a feed that turns over fast
// keeps the newest entries' identities and forgets the rest, which is the
// same bound the Gmail poller's seen-list works to. A feed that holds more
// than half as many entries gets twice its size; see cap.
const rssPollSeen = 200

// rssPollBatch caps how many entries one tick emits.
const rssPollBatch = 20

func rssFeedReadNode() node.Definition {
	return node.Definition{
		Type:        RssFeedReadNodeType,
		Version:     workflow.V(1),
		DisplayName: "RSS Read",
		Description: "Reads the entries of an RSS or Atom feed into items.",
		Category:    "Core",
		Group:       []node.NodeGroup{node.GroupInput},
		Icon:        &node.NodeIcon{Light: "rssFeed"},
		IconLight:   rssArtwork("feed"),
		IconColor:   "#ea580c",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "url", Label: "URL", Kind: node.PropertyString, Required: true,
				Description: "The feed's address. Supports expressions, so one node can read a feed per item.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "customFields", Label: "Custom fields", Kind: node.PropertyString,
						Description: "Extra entry elements to include in the output, comma-separated, each under the name you write: source, media:thumbnail, whatever the feed carries.",
					},
				},
			},
			rssEntryTextProperty(),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     RssFeedReadExecutorID,
	}
}

func rssFeedReadTriggerNode() node.Definition {
	return node.Definition{
		Type:        RssFeedReadTriggerNodeType,
		Version:     workflow.V(1),
		DisplayName: "RSS Feed Trigger",
		Description: "Starts a workflow when an RSS or Atom feed publishes a new entry. Each entry starts the workflow once.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "rssFeedTrigger"},
		IconLight:   rssArtwork("feedTrigger"),
		IconColor:   "#ea580c",
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "feedUrl", Label: "Feed URL", Kind: node.PropertyString, Required: true,
				Description: "The feed to watch, such as https://example.com/feed.xml.",
			},
			rssEntryTextProperty(),
			pollTimesProperty(),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     RssFeedReadTriggerExecutorID,
		ValidateNew:    validatePollTimes,
	}
}

// rssTextOfFeed is the Text setting that an import from n8n gets: the entry's
// texts where n8n's reader puts them, whole.
const rssTextOfFeed = "feed"

func rssEntryTextProperty() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "entryText", Label: "Text", Kind: node.PropertyOptions, Default: "article",
		Options: []node.PropertyOption{{Label: "Whole article, short snippet", Value: "article"}, {Label: "As the feed has it", Value: rssTextOfFeed}},
		Description: "Whole article: content is the full text when the feed has one, and contentSnippet its first 120 characters. " +
			"As the feed has it: content is the entry's description, contentSnippet all of it without tags, the full text is in content:encoded, " +
			"and the enclosure, the author and the itunes fields of a podcast come along.",
	}
}

// RSSFeedReadExecutor fetches and parses one feed per item.
type RSSFeedReadExecutor struct {
	policy safehttp.Policy
	client *http.Client
}

// NewRSSFeedReadExecutor builds the node from the deployment's outbound policy.
func NewRSSFeedReadExecutor(policy safehttp.Policy) *RSSFeedReadExecutor {
	return &RSSFeedReadExecutor{policy: policy, client: safehttp.NewClient(policy)}
}

func (executor *RSSFeedReadExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{}}
	}
	output := []workflow.Item{}
	for index, item := range items {
		resolved, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), fmt.Errorf("node %q: %w", ir.Name, err))
		}
		feed, err := fetchFeed(ctx, executor.policy, executor.client, textValue(resolved["url"], ""))
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), fmt.Errorf("node %q: %w", ir.Name, err))
		}
		entries := feedEntries(feed, customFieldList(mapValue(resolved["options"])["customFields"]), resolved["entryText"] == rssTextOfFeed)
		for _, entry := range entries {
			output = append(output, workflow.Item{JSON: entry, Paired: item.Paired})
		}
	}
	return workflow.NodeOutput{output}, nil
}

// RSSFeedTriggerExecutor emits the polled entry on a manual run.
type RSSFeedTriggerExecutor struct{}

func (RSSFeedTriggerExecutor) Execute(_ context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	item := request.Input
	if item.JSON == nil {
		item.JSON = map[string]any{}
	}
	return workflow.NodeOutput{{item}}, nil
}

// RSSFeedPoller fetches new entries above the GUID watermark.
type RSSFeedPoller struct {
	policy safehttp.Policy
	client *http.Client
}

// NewRSSFeedPoller builds the trigger's poll handler.
func NewRSSFeedPoller(policy safehttp.Policy) *RSSFeedPoller {
	return &RSSFeedPoller{policy: policy, client: safehttp.NewClient(policy)}
}

// rssPollCursor is the leased watermark: the GUIDs already emitted. Dates are
// deliberately not used — n8n's trigger watermarks the newest entry date,
// which re-emits an older-but-newly-published entry and misses same-second
// ones; a feed entry's GUID or link is the identity the feed itself declares.
type rssPollCursor struct {
	// URL is the feed Seen belongs to: another one starts a new baseline
	// instead of reporting all its entries as new. A cursor from before it was
	// kept has none, and belongs to the feed it is polled for.
	URL  string   `json:"url,omitempty"`
	Seen []string `json:"seen"`
	// Size is the most entries the feed has held.
	Size int `json:"size,omitempty"`
	// Backlog counts the polls in a row that left entries for the next.
	Backlog int `json:"backlog,omitempty"`
}

func (pollerHandler *RSSFeedPoller) Poll(ctx context.Context, claim poller.Claim) ([]workflow.Item, string, error) {
	feedURL := strings.TrimSpace(textValue(claim.Node.Parameters["feedUrl"], ""))
	feed, err := fetchFeed(ctx, pollerHandler.policy, pollerHandler.client, feedURL)
	if err != nil {
		return nil, claim.Cursor.Cursor, err
	}
	entries := feedEntries(feed, customFieldList(mapValue(claim.Node.Parameters["options"])["customFields"]), claim.Node.Parameters["entryText"] == rssTextOfFeed)
	var cursor rssPollCursor
	hasBaseline := strings.TrimSpace(claim.Cursor.Cursor) != "" &&
		json.Unmarshal([]byte(claim.Cursor.Cursor), &cursor) == nil &&
		(cursor.URL == "" || cursor.URL == feedURL)
	seen := map[string]bool{}
	for _, guid := range cursor.Seen {
		seen[guid] = true
	}
	if hasBaseline && seen[""] && !slices.ContainsFunc(entries, func(entry map[string]any) bool { return entryGUID(entry) == "" }) {
		// The entries had no identity when they were noted, as one whose link
		// was not read had none. Now that they have one, none of them is new.
		hasBaseline = false
	}
	// No baseline yet: everything the feed holds becomes the baseline, so
	// activation emits only what is published afterwards. That can be nothing:
	// the first entry of an empty feed is new.
	if !hasBaseline {
		next := rssPollCursor{URL: feedURL}
		for _, entry := range entries {
			next.Seen = append(next.Seen, entryGUID(entry))
		}
		next.cap(len(entries))
		encoded, _ := json.Marshal(next)
		return nil, string(encoded), nil
	}

	items := []workflow.Item{}
	next := rssPollCursor{URL: feedURL, Seen: append([]string{}, cursor.Seen...), Size: cursor.Size}
	for _, entry := range entries {
		guid := entryGUID(entry)
		if guid == "" || seen[guid] {
			continue
		}
		if len(items) == rssPollBatch {
			// The rest are not marked as seen, so the next poll emits them. It
			// follows at once for as many polls as the feed's entries fill: one
			// that names its entries anew on every request has no last batch,
			// and would be polled every minute for good.
			if (cursor.Backlog+1)*rssPollBatch < len(entries) {
				next.Backlog = cursor.Backlog + 1
				claim.LeaveBacklog()
			}
			break
		}
		items = append(items, workflow.Item{JSON: entry})
		next.Seen = append(next.Seen, guid)
		seen[guid] = true
	}
	next.cap(len(entries))
	encoded, _ := json.Marshal(next)
	return items, string(encoded), nil
}

// entryGUID is a feed entry's own identity: its GUID on RSS, its id on Atom,
// and its link when the feed declares neither. RSS asks for none of them, so an
// entry without is known by its title and date; it never started a run before.
func entryGUID(entry map[string]any) string {
	for _, key := range []string{"guid", "id", "link"} {
		if text, isText := entry[key].(string); isText && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
	}
	return strings.TrimSpace(textValue(entry["title"], "") + " " + textValue(entry["pubDate"], ""))
}

// cap forgets the oldest identities, but never one of an entry the feed may
// still hold: forgotten, it would be emitted as new. By the time a feed has
// published as many entries again as it holds, the first ones have left it.
//
// The feed is as large as it has ever been, not as its last answer: a server
// that leaves entries out once, or all of them, gives them again later.
func (cursor *rssPollCursor) cap(feedSize int) {
	cursor.Size = max(cursor.Size, feedSize)
	limit := max(rssPollSeen, 2*cursor.Size)
	if len(cursor.Seen) > limit {
		cursor.Seen = cursor.Seen[len(cursor.Seen)-limit:]
	}
}

// customFieldList splits n8n's comma-separated custom field list.
func customFieldList(value any) []string {
	fields := []string{}
	for _, entry := range strings.Split(textValue(value, ""), ",") {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			fields = append(fields, trimmed)
		}
	}
	return fields
}

// fetchFeed makes the one request both nodes run: the feed's own accept
// headers, through the policy-bound client, with the body read under the
// deployment's size cap.
func fetchFeed(ctx context.Context, policy safehttp.Policy, client *http.Client, rawURL string) (any, error) {
	target := strings.TrimSpace(rawURL)
	if target == "" {
		return nil, triggerproblem.As(triggerproblem.NotFound, fmt.Errorf("the feed URL is empty"))
	}
	parsed, err := url.Parse(target)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, triggerproblem.As(triggerproblem.NotFound, fmt.Errorf("the feed URL %q is not a valid URL", target))
	}
	if err := policy.CheckURL(parsed); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("the feed request could not be built")
	}
	// n8n's reader sends these; feeds that vary their answer by client see
	// the same client here.
	request.Header.Set("User-Agent", "rss-parser")
	request.Header.Set("Accept", "application/rss+xml, application/rdf+xml;q=0.8, application/atom+xml;q=0.6, application/xml;q=0.4, text/xml;q=0.4")
	response, err := awaiting.Do(client, request)
	if err != nil {
		return nil, safehttp.RedactError(err)
	}
	defer response.Body.Close()
	body, truncated, err := policy.ReadResponse(response)
	if err != nil {
		return nil, fmt.Errorf("read the feed: %w", err)
	}
	if truncated {
		return nil, triggerproblem.As(triggerproblem.TooLarge, fmt.Errorf("the feed exceeds the configured size limit"))
	}
	if response.StatusCode >= 400 {
		return nil, triggerproblem.As(triggerproblem.OfStatus(response.StatusCode), fmt.Errorf("the feed answered %d", response.StatusCode))
	}
	feed, err := parseFeed(body)
	if err != nil {
		return nil, triggerproblem.As(triggerproblem.UnexpectedAnswer, err)
	}
	return feed, nil
}

// --- The feed reader ---------------------------------------------------------

// rssDocument and atomDocument are the two shapes a feed has. The parser
// reads whichever the document is and answers one list of entry maps shaped
// the way n8n's rss-parser shapes them, so a workflow written against either
// feed reads the same items.
type rssDocument struct {
	XMLName xml.Name   `xml:"rss"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title string    `xml:"title"`
	Items []rssItem `xml:"item"`
}

// rdfDocument is RSS 1.0, whose items stand beside the channel.
type rdfDocument struct {
	XMLName xml.Name   `xml:"RDF"`
	Channel rssChannel `xml:"channel"`
	Items   []rssItem  `xml:"item"`
}

// rssItem is one entry with all its elements. They are not fields here, since a
// field takes the last element of its name: media:title or atom:link in place
// of the entry's own title and link.
type rssItem struct {
	Nodes []xmlNode `xml:",any"`
}

// The namespaces of the extensions whose elements are read by name.
const (
	rssOneNamespace = "http://purl.org/rss/1.0/"
	dublinCore      = "http://purl.org/dc/elements/1.1/"
	contentModule   = "http://purl.org/rss/1.0/modules/content/"
	itunesNamespace = "http://www.itunes.com/dtds/podcast-1.0.dtd"
)

// node is the entry's own element of that name, or an extension's when it has
// none of its own.
func (item rssItem) node(name string) xmlNode {
	found := xmlNode{}
	for _, node := range item.Nodes {
		if node.XMLName.Local != name {
			continue
		}
		if node.XMLName.Space == "" || node.XMLName.Space == rssOneNamespace {
			return node
		}
		if found.XMLName.Local == "" {
			found = node
		}
	}
	return found
}

func (item rssItem) text(name string) string { return item.node(name).Value }

// extension is the text of an extension's element. A feed that does not declare
// the extension has its prefix for a namespace.
func (item rssItem) extension(namespace, prefix, name string) string {
	for _, node := range item.Nodes {
		if node.XMLName.Local == name && (node.XMLName.Space == namespace || node.XMLName.Space == prefix) {
			return node.Value
		}
	}
	return ""
}

func (item rssItem) categories() []any {
	out := []any{}
	for _, node := range item.Nodes {
		if node.XMLName.Local == "category" {
			out = append(out, node.Value)
		}
	}
	return out
}

// itunes is what a podcast says of an episode, or nil.
func (item rssItem) itunes() map[string]any {
	var episode map[string]any
	for _, node := range item.Nodes {
		if !strings.EqualFold(node.XMLName.Space, itunesNamespace) && node.XMLName.Space != "itunes" {
			continue
		}
		value := node.Value
		if node.XMLName.Local == "image" {
			value = firstNonEmpty(node.attribute("href"), value)
		}
		if strings.TrimSpace(value) == "" {
			continue
		}
		if episode == nil {
			episode = map[string]any{}
		}
		if _, read := episode[node.XMLName.Local]; !read {
			episode[node.XMLName.Local] = value
		}
	}
	return episode
}

type atomDocument struct {
	XMLName xml.Name    `xml:"feed"`
	Title   string      `xml:"title"`
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	ID        string     `xml:"id"`
	Title     string     `xml:"title"`
	Updated   string     `xml:"updated"`
	Published string     `xml:"published"`
	Links     []atomLink `xml:"link"`
	Author    *struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Content struct {
		Type   string `xml:"type,attr"`
		Body   string `xml:",chardata"`
		Markup string `xml:",innerxml"`
	} `xml:"content"`
	Summary    string    `xml:"summary"`
	Categories []string  `xml:"category"`
	Extras     []xmlNode `xml:",any"`
}

// content is the entry's text: markup that stands in the feed as elements of its own, or
// the text that the element holds.
func (entry atomEntry) content() string {
	if entry.Content.Type == "xhtml" {
		return strings.TrimSpace(entry.Content.Markup)
	}
	return entry.Content.Body
}

type atomLink struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
}

// xmlNode is one element as it stands, kept so a custom field the feed carries
// and the standard shape does not name can still be read.
type xmlNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Value   string     `xml:",chardata"`
}

func (node xmlNode) attribute(name string) string {
	for _, attribute := range node.Attrs {
		if attribute.Name.Local == name {
			return attribute.Value
		}
	}
	return ""
}

func (node xmlNode) attributes() map[string]any {
	out := make(map[string]any, len(node.Attrs))
	for _, attribute := range node.Attrs {
		out[attribute.Name.Local] = attribute.Value
	}
	return out
}

// parseFeed decodes one feed document.
func parseFeed(body []byte) (any, error) {
	trimmed := bytes.TrimSpace(body)
	// Go's decoder reads UTF-8 alone, and a feed may declare another charset.
	decode := func(document any) error {
		decoder := xml.NewDecoder(bytes.NewReader(trimmed))
		decoder.CharsetReader = charset.NewReaderLabel
		// Many feeds are not quite XML: a "&" that nobody escaped, or "&nbsp;".
		decoder.Strict, decoder.Entity = false, xml.HTMLEntity
		return decoder.Decode(document)
	}
	var rss rssDocument
	if err := decode(&rss); err == nil && (rss.Channel.Title != "" || len(rss.Channel.Items) > 0) {
		return rss, nil
	} else if len(rss.Channel.Items) > 0 {
		// Its first entries alone would look like all there are.
		return nil, fmt.Errorf("the feed cannot be read after entry %d: %w", len(rss.Channel.Items), err)
	}
	var atom atomDocument
	if err := decode(&atom); err == nil && (atom.Title != "" || len(atom.Entries) > 0) {
		return atom, nil
	} else if len(atom.Entries) > 0 {
		return nil, fmt.Errorf("the feed cannot be read after entry %d: %w", len(atom.Entries), err)
	}
	var rdf rdfDocument
	if err := decode(&rdf); err == nil && (rdf.Channel.Title != "" || len(rdf.Items) > 0) {
		return rssDocument{Channel: rssChannel{Title: rdf.Channel.Title, Items: rdf.Items}}, nil
	}
	return nil, fmt.Errorf("this document is neither an RSS nor an Atom feed")
}

// feedEntries renders one feed's entries in n8n's reader's shape: title,
// link, pubDate, the parsed isoDate, creator, content, a plain-text
// contentSnippet, guid and categories, and the custom fields asked for. asFeed
// is the Text setting: with it an entry also has what else a podcast or a blog
// says of it. Those are new fields, and a step that writes every field it gets
// would write them, so a workflow from before the setting goes without.
func feedEntries(feed any, customFields []string, asFeed bool) []map[string]any {
	entries := []map[string]any{}
	switch document := feed.(type) {
	case rssDocument:
		for _, item := range document.Channel.Items {
			encoded, description := item.extension(contentModule, "content", "encoded"), item.text("description")
			dcCreator, dcDate := item.extension(dublinCore, "dc", "creator"), item.extension(dublinCore, "dc", "date")
			published := firstNonEmpty(item.text("pubDate"), dcDate)
			body := firstNonEmpty(encoded, description)
			entry := map[string]any{
				"title":          item.text("title"),
				"link":           item.text("link"),
				"pubDate":        published,
				"creator":        firstNonEmpty(item.text("creator"), item.text("author")),
				"content":        body,
				"guid":           item.text("guid"),
				"categories":     item.categories(),
				"contentSnippet": contentSnippet(body),
			}
			if asFeed {
				entry["content"], entry["contentSnippet"] = description, plainText(description)
				if encoded != "" {
					entry["content:encoded"], entry["content:encodedSnippet"] = encoded, plainText(encoded)
				}
				carryText(entry, "dc:creator", dcCreator)
				carryText(entry, "dc:date", dcDate)
				for _, name := range []string{"author", "summary", "comments"} {
					if node := item.node(name); node.XMLName.Space == "" {
						carryText(entry, name, node.Value)
					}
				}
				if enclosure := item.node("enclosure"); len(enclosure.Attrs) > 0 {
					entry["enclosure"] = enclosure.attributes()
				}
				if episode := item.itunes(); episode != nil {
					entry["itunes"] = episode
				}
			}
			if iso := isoDateOf(published); iso != "" {
				entry["isoDate"] = iso
			}
			if asFeed {
				dropEmpty(entry)
			}
			carryCustomFields(entry, item.Nodes, customFields)
			entries = append(entries, entry)
		}
	case atomDocument:
		for _, item := range document.Entries {
			link := ""
			for _, candidate := range item.Links {
				if candidate.Rel == "" || candidate.Rel == "alternate" {
					link = candidate.Href
					break
				}
			}
			published := firstNonEmpty(item.Published, item.Updated)
			entry := map[string]any{
				"title":          item.Title,
				"link":           link,
				"pubDate":        published,
				"id":             item.ID,
				"guid":           item.ID,
				"creator":        atomAuthor(item),
				"content":        firstNonEmpty(item.content(), item.Summary),
				"categories":     toAnySlice(item.Categories),
				"contentSnippet": contentSnippet(firstNonEmpty(item.content(), item.Summary)),
			}
			if asFeed {
				entry["content"] = item.content()
				entry["contentSnippet"] = plainText(firstNonEmpty(item.content(), item.Summary))
				carryText(entry, "author", atomAuthor(item))
				carryText(entry, "summary", item.Summary)
			}
			if iso := isoDateOf(published); iso != "" {
				entry["isoDate"] = iso
			}
			if asFeed {
				dropEmpty(entry)
			}
			carryCustomFields(entry, item.Extras, customFields)
			entries = append(entries, entry)
		}
	}
	return entries
}

// dropEmpty takes out what the feed does not say of an entry, so that a check
// for whether a field is there, and a table's columns, go by the feed.
func dropEmpty(entry map[string]any) {
	maps.DeleteFunc(entry, func(_ string, value any) bool {
		list, isList := value.([]any)
		return value == "" || isList && len(list) == 0
	})
}

func atomAuthor(item atomEntry) string {
	if item.Author != nil {
		return item.Author.Name
	}
	return ""
}

func carryText(entry map[string]any, key, value string) {
	if strings.TrimSpace(value) != "" {
		entry[key] = value
	}
}

// carryCustomFields copies the extra elements the author asked for into the
// entry, under the name they were asked by — the behaviour n8n's customFields
// option buys. An element that is attributes alone, such as media:thumbnail,
// gives those under $, as n8n's reader does.
//
// Of several elements with a name that is asked for without a prefix, the last
// one with a text counts, as it always has.
func carryCustomFields(entry map[string]any, extras []xmlNode, customFields []string) {
	for _, field := range customFields {
		prefix, name, prefixed := strings.Cut(field, ":")
		if !prefixed {
			name = field
			if _, standard := entry[name]; standard {
				continue
			}
		}
		for _, extra := range extras {
			if !strings.EqualFold(extra.XMLName.Local, name) || prefixed && !ofExtension(extra, prefix) {
				continue
			}
			if strings.TrimSpace(extra.Value) != "" {
				entry[field] = extra.Value
			} else if _, found := entry[field]; !found && len(extra.Attrs) > 0 {
				entry[field] = map[string]any{"$": extra.attributes()}
			}
			if _, found := entry[field]; found && prefixed {
				break
			}
		}
		if value, found := entry[field]; found && !prefixed {
			entry[strings.ToLower(field)] = value // The name that older workflows read it by.
		}
	}
}

// ofExtension is whether an element is of the extension that prefix stands for.
// A feed may give a namespace any prefix, so for one that is not known here any
// extension will do.
func ofExtension(element xmlNode, prefix string) bool {
	if namespace, known := feedExtensions[strings.ToLower(prefix)]; known {
		return strings.EqualFold(element.XMLName.Space, namespace) || strings.EqualFold(element.XMLName.Space, prefix)
	}
	return element.XMLName.Space != ""
}

var feedExtensions = map[string]string{
	"dc": dublinCore, "content": contentModule, "itunes": itunesNamespace,
	"media": "http://search.yahoo.com/mrss/", "atom": "http://www.w3.org/2005/Atom",
}

func toAnySlice(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

var (
	htmlTag      = regexp.MustCompile(`(?s)<[^>]*>`)
	htmlBlockTag = regexp.MustCompile(`(?is)</?(?:h[1-6r]|br|p|ul|ol|li|blockquote|section|table|tr|td|th|div)\b[^>]*>`)
)

// contentSnippet is the plain-text lead of an HTML body: 120 characters at
// most.
func contentSnippet(body string) string {
	text := strings.Join(strings.Fields(htmlTag.ReplaceAllString(body, " ")), " ")
	text = html.UnescapeString(text)
	runes := []rune(text)
	if len(runes) > 120 {
		text = string(runes[:120])
	}
	return strings.TrimSpace(text)
}

// plainText is an HTML body without its tags, a line for each block.
func plainText(body string) string {
	text := htmlTag.ReplaceAllString(htmlBlockTag.ReplaceAllString(body, "\n"), "")
	lines := []string{}
	for _, line := range strings.Split(text, "\n") {
		if line = strings.Join(strings.Fields(html.UnescapeString(line)), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// feedDateLayouts are the date spellings feeds actually write.
var feedDateLayouts = []string{
	time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822,
	"Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST",
	"Mon, 2 Jan 2006 15:04 -0700", "Mon, 2 Jan 2006 15:04 MST",
	"2 Jan 2006 15:04:05 -0700", "2 Jan 2006 15:04:05 MST",
	"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05-0700", "2006-01-02T15:04:05", "2006-01-02",
}

// feedZones are the zones that RFC 822 names. Go reads a name it does not know
// as UTC, hours off.
var feedZones = strings.NewReplacer(" EST", " -0500", " EDT", " -0400", " CST", " -0600", " CDT", " -0500",
	" MST", " -0700", " MDT", " -0600", " PST", " -0800", " PDT", " -0700")

// isoDateOf parses a feed date into RFC 3339, or leaves it out when the feed
// wrote something none of the layouts read.
func isoDateOf(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	trimmed = feedZones.Replace(trimmed)
	for _, layout := range feedDateLayouts {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed.UTC().Format(time.RFC3339)
		}
	}
	return ""
}

// rssArtwork is the small monochrome mark each RSS node ships as its own
// artwork — the classic broadcast arcs — served by the icon route without an
// editor change, because no shipped glyph is free.
func rssArtwork(key string) *node.IconAsset {
	marks := map[string]string{
		// The broadcast arcs: a dot and two quarters.
		"feed": `<path d="M4 11a9 9 0 0 1 9 9"/><path d="M4 4a16 16 0 0 1 16 16"/><circle cx="5" cy="19" r="2"/>`,
		// The same arcs with the clock hand the trigger adds.
		"feedTrigger": `<path d="M4 11a9 9 0 0 1 9 9"/><path d="M4 4a16 16 0 0 1 16 16"/><circle cx="5" cy="19" r="2"/><path d="M13 15l3-3"/>`,
	}
	body, drawn := marks[key]
	if !drawn {
		return nil
	}
	return &node.IconAsset{
		MediaType: node.IconSVG,
		Bytes:     []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`),
	}
}
