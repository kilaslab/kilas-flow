package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/googleerr"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	youTubeAPIBase       = "https://www.googleapis.com/youtube/v3"
	youTubeUploadAPIBase = "https://www.googleapis.com/upload/youtube/v3"
	// youTubePageSize is YouTube's ceiling for maxResults on every list call
	// the node makes.
	youTubePageSize = 50
	// youTubeMaxPages bounds a listing, so an API that keeps handing out
	// page tokens cannot hold a run forever.
	youTubeMaxPages = 1000
	// youTubeUnsizedUploadLimit is how much of a file whose size the binary
	// store does not know is read into memory to learn it. A larger file has
	// to be stored with its size, so it streams instead.
	youTubeUnsizedUploadLimit = 32 << 20
	// youTubeUploadStalls is how many chunks in a row may be answered with no
	// progress before the upload gives up.
	youTubeUploadStalls = 5
	// youTubeUploadRetries is how many times in a row an upload asks its
	// session where it stands after a server error or a dropped connection
	// before it gives up. With the backoff below that is about a minute.
	youTubeUploadRetries = 6
	// youTubeUploadBackoff and youTubeUploadBackoffCap are the first wait
	// before a retry and the longest; each wait doubles the one before.
	youTubeUploadBackoff    = time.Second
	youTubeUploadBackoffCap = 30 * time.Second
)

var (
	// youTubeAPIRoot and youTubeUploadAPIRoot are variables only so a test can
	// aim them at a stub.
	youTubeAPIRoot       = youTubeAPIBase
	youTubeUploadAPIRoot = youTubeUploadAPIBase
	// youTubeUploadChunk is how much of a video one request of a resumable
	// upload carries: a multiple of 256 KiB, as YouTube requires of every
	// chunk but the last, and small enough that a chunk is sent well inside
	// the egress policy's per-request timeout. A test makes it smaller.
	youTubeUploadChunk = 4 << 20
	// youTubeSleep waits before an upload retry, or until the run is
	// stopped. A variable only so a test can record the waits instead.
	youTubeSleep = func(ctx context.Context, wait time.Duration) error {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
)

// youTubeBackoff is the wait before the given retry, counted from 1:
// doubling from youTubeUploadBackoff, never more than youTubeUploadBackoffCap.
func youTubeBackoff(retry int) time.Duration {
	wait := youTubeUploadBackoff
	for ; retry > 1 && wait < youTubeUploadBackoffCap; retry-- {
		wait *= 2
	}
	return min(wait, youTubeUploadBackoffCap)
}

// youTubeTransportError is an upload request that got no whole answer: the
// connection failed or dropped. The session may still have the bytes, so the
// upload asks it where it stands rather than failing.
type youTubeTransportError struct{ err error }

func (failure youTubeTransportError) Error() string { return failure.err.Error() }
func (failure youTubeTransportError) Unwrap() error { return failure.err }

var youTubeAPI = googleService{name: "YouTube", credentialType: YouTubeCredentialType}

// youTubeAllParts are the parts "*" stands for, by resource.
var youTubeAllParts = map[string][]string{
	"channel": {
		"brandingSettings", "contentDetails", "contentOwnerDetails", "id", "localizations", "snippet", "statistics", "status", "topicDetails",
	},
	"playlist":     {"contentDetails", "id", "localizations", "player", "snippet", "status"},
	"playlistItem": {"contentDetails", "id", "snippet", "status"},
	"video": {
		"contentDetails", "id", "liveStreamingDetails", "localizations", "player", "recordingDetails", "snippet", "statistics", "status", "topicDetails",
	},
}

// YouTubeExecutor runs the YouTube node. Every call goes through the guarded
// Google client, signed with the node's youTubeOAuth2Api credential.
type YouTubeExecutor struct {
	google *GoogleClient
	// stopping sends an upload's chunks. It never follows a redirect: YouTube
	// answers a chunk it wants more after with 308, and that answer is read,
	// not followed.
	stopping *http.Client
}

// NewYouTubeExecutor builds the node over the egress policy.
func NewYouTubeExecutor(policy safehttp.Policy) *YouTubeExecutor {
	google := NewGoogleClient(policy)
	stopping := *google.client
	stopping.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &YouTubeExecutor{google: google, stopping: &stopping}
}

func (executor *YouTubeExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return workspaceItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		answers, err := executor.runItem(ctx, resolved, item, request)
		if err != nil {
			return nil, err
		}
		produced := make([]workflow.Item, 0, len(answers))
		for _, answer := range answers {
			produced = append(produced, workflow.Item{JSON: answer, Paired: item.Paired})
		}
		return produced, nil
	})
}

// youTubeRun is one item's operation: its resolved node, the request it runs
// under, and its resource and operation.
type youTubeRun struct {
	executor            *YouTubeExecutor
	ctx                 context.Context
	ir                  workflow.IRNode
	request             engine.Request
	resource, operation string
}

func (run youTubeRun) errorf(format string, args ...any) error {
	return fmt.Errorf("node %q: "+format, append([]any{run.ir.Name}, args...)...)
}

func (executor *YouTubeExecutor) runItem(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]map[string]any, error) {
	resource := strings.TrimSpace(textValue(ir.Parameters["resource"], "channel"))
	operation := strings.TrimSpace(textValue(ir.Parameters["operation"], youTubeDefaultOperation[resource]))
	if !YouTubeSupports(resource, operation) {
		return nil, unsupportedChatOperation(ir, "YouTube", resource, operation)
	}
	run := youTubeRun{executor: executor, ctx: ctx, ir: ir, request: request, resource: resource, operation: operation}
	for _, collection := range []string{"filters", "options", "updateFields"} {
		if err := run.onlyKnownFields(collection); err != nil {
			return nil, err
		}
	}
	switch resource {
	case "channel":
		return run.channel()
	case "playlist":
		return run.playlist()
	case "playlistItem":
		return run.playlistItem()
	case "videoCategory":
		return run.videoCategories()
	default:
		return run.video(item)
	}
}

// onlyKnownFields fails the item when a collection holds a member the
// operation does not apply, so nothing the author set is left unsent.
func (run youTubeRun) onlyKnownFields(collection string) error {
	fields := mapValue(run.ir.Parameters[collection])
	if len(fields) == 0 {
		return nil
	}
	known := YouTubeFieldsRead(run.resource, run.operation, collection)
	var unknown []string
	for key := range fields {
		if !known[key] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return run.errorf("%s.%s does not apply to %s %s; remove it", collection, strings.Join(unknown, ", "+collection+"."), run.resource, run.operation)
}

// --- Reading parameters ------------------------------------------------------------

// required reads a text parameter that must not be empty.
func (run youTubeRun) required(key, what string) (string, error) {
	value := strings.TrimSpace(textValue(run.ir.Parameters[key], ""))
	if value == "" {
		return "", run.errorf("%s (%s) is required to %s a %s", what, key, youTubeVerb(run.operation), run.resource)
	}
	return value, nil
}

func youTubeVerb(operation string) string {
	switch operation {
	case "getAll":
		return "list"
	default:
		return operation
	}
}

// parts reads Fields: a list, or text with the parts separated by commas, and
// "*" for every part the resource has.
func (run youTubeRun) parts() (string, error) {
	var picked []string
	switch typed := run.ir.Parameters["part"].(type) {
	case nil:
		picked = []string{"*"}
	case string:
		picked = strings.Split(typed, ",")
	default:
		picked = stringList(typed)
	}
	parts := make([]string, 0, len(picked))
	for _, part := range picked {
		part = strings.TrimSpace(part)
		if part == "*" {
			return strings.Join(youTubeAllParts[run.resource], ","), nil
		}
		if part != "" && !strings.Contains(part, "/") {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return "", run.errorf("Fields (part) names no part of the %s to read", run.resource)
	}
	return strings.Join(parts, ","), nil
}

// text reads a collection member as text, empty when it is absent.
func youTubeText(fields map[string]any, key string) string {
	return strings.TrimSpace(textValue(fields[key], ""))
}

// youTubeTags splits comma-separated tags, dropping empty ones. A list is
// taken as it is.
func youTubeTags(raw any) []string {
	var parts []string
	if text, isText := raw.(string); isText {
		parts = strings.Split(text, ",")
	} else {
		parts = stringList(raw)
	}
	tags := make([]string, 0, len(parts))
	for _, tag := range parts {
		if tag = strings.TrimSpace(tag); tag != "" {
			tags = append(tags, tag)
		}
	}
	return tags
}

// dateTime reads a date and time member and writes it as RFC 3339, a time without
// an offset being read in the workflow's zone.
func (run youTubeRun) dateTime(fields map[string]any, key string) (string, bool, error) {
	location, _, err := workflowLocation("", run.request.Workflow.Timezone)
	if err != nil {
		return "", false, run.errorf("%s: %w", key, err)
	}
	parsed, present, err := parseGoogleTime(fields[key], location)
	if err != nil {
		return "", false, run.errorf("%s: %w", key, err)
	}
	if !present {
		return "", false, nil
	}
	return parsed.UTC().Format(time.RFC3339), true, nil
}

// contentOwner copies the content-owner options into a query.
func youTubeContentOwner(fields map[string]any, query url.Values) {
	for _, key := range []string{"onBehalfOfContentOwner", "onBehalfOfContentOwnerChannel"} {
		if value := youTubeText(fields, key); value != "" {
			query.Set(key, value)
		}
	}
}

// limit reads Return All and Limit: 0 for every result.
func (run youTubeRun) limit() (int, error) {
	if boolParameter(run.ir.Parameters["returnAll"], false) {
		return 0, nil
	}
	raw := run.ir.Parameters["limit"]
	if raw == nil {
		return 25, nil
	}
	limit, whole := wholeNumber(raw)
	if !whole || limit < 1 {
		return 0, run.errorf("Limit must be a whole number of at least 1, not %v", raw)
	}
	return limit, nil
}

// --- Calling YouTube ---------------------------------------------------------------

func (run youTubeRun) call(action, method, path string, query url.Values, body, dest any) error {
	return youTubeAPI.call(run.ctx, run.executor.google, run.request, run.ir, action, method, youTubeAPIRoot+path, query, body, dest)
}

// list reads a list call's items, a page at a time, up to limit (0 for all).
func (run youTubeRun) list(action, path string, query url.Values, limit int) ([]map[string]any, error) {
	collected := make([]map[string]any, 0)
	seen := map[string]bool{}
	for page := 0; ; page++ {
		if page == youTubeMaxPages {
			return nil, run.errorf("YouTube kept answering %s with more pages after %d; narrow the filters or set a Limit", action, youTubeMaxPages)
		}
		size := youTubePageSize
		if limit > 0 && limit-len(collected) < size {
			size = limit - len(collected)
		}
		query.Set("maxResults", strconv.Itoa(size))
		var answer struct {
			Items         []map[string]any `json:"items"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := run.call(action, http.MethodGet, path, query, nil, &answer); err != nil {
			return nil, err
		}
		for _, entry := range answer.Items {
			if limit > 0 && len(collected) == limit {
				break
			}
			collected = append(collected, entry)
		}
		if answer.NextPageToken == "" || (limit > 0 && len(collected) >= limit) || seen[answer.NextPageToken] {
			return collected, nil
		}
		seen[answer.NextPageToken] = true
		query.Set("pageToken", answer.NextPageToken)
	}
}

// one reads a list call that names its resources by ID, and answers each
// resource it lists. Nothing listed answers no items, as in n8n.
func (run youTubeRun) one(action, path string, query url.Values) ([]map[string]any, error) {
	var answer struct {
		Items []map[string]any `json:"items"`
	}
	if err := run.call(action, http.MethodGet, path, query, nil, &answer); err != nil {
		return nil, err
	}
	if answer.Items == nil {
		return []map[string]any{}, nil
	}
	return answer.Items, nil
}

// written sends a create or update and answers the resource YouTube returns.
func (run youTubeRun) written(action, method, path string, query url.Values, body any) ([]map[string]any, error) {
	var answer map[string]any
	if err := run.call(action, method, path, query, body, &answer); err != nil {
		return nil, err
	}
	if answer == nil {
		answer = map[string]any{}
	}
	return []map[string]any{answer}, nil
}

// done sends a call YouTube answers with nothing and reports success, as n8n
// does.
func (run youTubeRun) done(action, method, path string, query url.Values) ([]map[string]any, error) {
	if err := run.call(action, method, path, query, nil, nil); err != nil {
		return nil, err
	}
	return []map[string]any{{"success": true}}, nil
}

// --- Channels ----------------------------------------------------------------------

func (run youTubeRun) channel() ([]map[string]any, error) {
	parts, err := run.parts()
	if err != nil {
		return nil, err
	}
	query := url.Values{"part": {parts}}
	if run.operation == "get" {
		id, err := run.required("channelId", "the channel's ID")
		if err != nil {
			return nil, err
		}
		query.Set("id", id)
		return run.one("channels.list", "/channels", query)
	}
	limit, err := run.limit()
	if err != nil {
		return nil, err
	}
	filters, options := mapValue(run.ir.Parameters["filters"]), mapValue(run.ir.Parameters["options"])
	selected := false
	for _, key := range []string{"categoryId", "forUsername", "id"} {
		if value := youTubeText(filters, key); value != "" {
			query.Set(key, value)
			selected = true
		}
	}
	if boolParameter(filters["managedByMe"], false) {
		query.Set("managedByMe", "true")
		selected = true
	}
	if !selected {
		query.Set("mine", "true")
	}
	if language := firstNonEmpty(youTubeText(options, "hl"), youTubeText(options, "h1")); language != "" {
		query.Set("hl", language)
	}
	youTubeContentOwner(options, query)
	return run.list("channels.list", "/channels", query, limit)
}

// --- Playlists ---------------------------------------------------------------------

func (run youTubeRun) playlist() ([]map[string]any, error) {
	switch run.operation {
	case "get", "getAll":
		parts, err := run.parts()
		if err != nil {
			return nil, err
		}
		query := url.Values{"part": {parts}}
		youTubeContentOwner(mapValue(run.ir.Parameters["options"]), query)
		if run.operation == "get" {
			id, err := run.required("playlistId", "the playlist's ID")
			if err != nil {
				return nil, err
			}
			query.Set("id", id)
			return run.one("playlists.list", "/playlists", query)
		}
		limit, err := run.limit()
		if err != nil {
			return nil, err
		}
		filters := mapValue(run.ir.Parameters["filters"])
		selected := false
		for _, key := range []string{"channelId", "id"} {
			if value := youTubeText(filters, key); value != "" {
				query.Set(key, value)
				selected = true
			}
		}
		if !selected {
			query.Set("mine", "true")
		}
		return run.list("playlists.list", "/playlists", query, limit)
	case "delete":
		id, err := run.required("playlistId", "the playlist's ID")
		if err != nil {
			return nil, err
		}
		query := url.Values{"id": {id}}
		youTubeContentOwner(mapValue(run.ir.Parameters["options"]), query)
		return run.done("playlists.delete", http.MethodDelete, "/playlists", query)
	}

	// Create and update write a snippet, and a status when a privacy status is
	// set; an update leaves out a status it has nothing for, so the playlist's
	// privacy is kept rather than reset.
	collection := "options"
	if run.operation == "update" {
		collection = "updateFields"
	}
	fields := mapValue(run.ir.Parameters[collection])
	title, err := run.required("title", "a title")
	if err != nil {
		return nil, err
	}
	snippet := map[string]any{"title": title}
	if description := textValue(fields["description"], ""); description != "" {
		snippet["description"] = description
	}
	if tags := youTubeTags(fields["tags"]); len(tags) > 0 {
		snippet["tags"] = tags
	}
	if language := youTubeText(fields, "defaultLanguage"); language != "" {
		snippet["defaultLanguage"] = language
	}
	body := map[string]any{"snippet": snippet}
	parts := []string{"snippet"}
	if privacy := youTubeText(fields, "privacyStatus"); privacy != "" {
		body["status"] = map[string]any{"privacyStatus": privacy}
		parts = append(parts, "status")
	}
	query := url.Values{"part": {strings.Join(parts, ",")}}
	youTubeContentOwner(fields, query)
	if run.operation == "create" {
		return run.written("playlists.insert", http.MethodPost, "/playlists", query, body)
	}
	id, err := run.required("playlistId", "the playlist's ID")
	if err != nil {
		return nil, err
	}
	body["id"] = id
	current, err := run.current("playlists.list (reading the playlist before the update)", "/playlists", "playlist", id, []string{"snippet"}, fields)
	if err != nil {
		return nil, err
	}
	keepYouTubeFields(snippet, fields, mapValue(current["snippet"]), youTubePlaylistSnippetFields)
	return run.written("playlists.update", http.MethodPut, "/playlists", query, body)
}

// --- Playlist items ----------------------------------------------------------------

func (run youTubeRun) playlistItem() ([]map[string]any, error) {
	options := mapValue(run.ir.Parameters["options"])
	switch run.operation {
	case "get", "getAll":
		parts, err := run.parts()
		if err != nil {
			return nil, err
		}
		query := url.Values{"part": {parts}}
		youTubeContentOwner(options, query)
		if run.operation == "get" {
			id, err := run.required("playlistItemId", "the playlist item's ID")
			if err != nil {
				return nil, err
			}
			query.Set("id", id)
			return run.one("playlistItems.list", "/playlistItems", query)
		}
		playlist, err := run.required("playlistId", "the playlist's ID")
		if err != nil {
			return nil, err
		}
		limit, err := run.limit()
		if err != nil {
			return nil, err
		}
		query.Set("playlistId", playlist)
		return run.list("playlistItems.list", "/playlistItems", query, limit)
	case "delete":
		id, err := run.required("playlistItemId", "the playlist item's ID")
		if err != nil {
			return nil, err
		}
		query := url.Values{"id": {id}}
		youTubeContentOwner(options, query)
		return run.done("playlistItems.delete", http.MethodDelete, "/playlistItems", query)
	}

	playlist, err := run.required("playlistId", "the playlist's ID")
	if err != nil {
		return nil, err
	}
	video, err := run.required("videoId", "the video's ID")
	if err != nil {
		return nil, err
	}
	snippet := map[string]any{
		"playlistId": playlist,
		"resourceId": map[string]any{"kind": "youtube#video", "videoId": video},
	}
	if raw, present := options["position"]; present && raw != "" {
		position, whole := wholeNumber(raw)
		if !whole || position < 0 {
			return nil, run.errorf("options.position must be a whole number of at least 0, not %v", raw)
		}
		snippet["position"] = position
	}
	body := map[string]any{"snippet": snippet}
	parts := []string{"snippet"}
	details := map[string]any{}
	for _, key := range []string{"note", "startAt", "endAt"} {
		if value := youTubeText(options, key); value != "" {
			details[key] = value
		}
	}
	if len(details) > 0 {
		body["contentDetails"] = details
		parts = append(parts, "contentDetails")
	}
	query := url.Values{"part": {strings.Join(parts, ",")}}
	youTubeContentOwner(options, query)
	return run.written("playlistItems.insert", http.MethodPost, "/playlistItems", query, body)
}

// --- Video categories --------------------------------------------------------------

func (run youTubeRun) videoCategories() ([]map[string]any, error) {
	region, err := run.required("regionCode", "the region code")
	if err != nil {
		return nil, err
	}
	limit, err := run.limit()
	if err != nil {
		return nil, err
	}
	// The call has no paging: YouTube answers a region's categories whole.
	items, err := run.one("videoCategories.list", "/videoCategories", url.Values{"part": {"snippet"}, "regionCode": {region}})
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

// --- Videos ------------------------------------------------------------------------

func (run youTubeRun) video(item workflow.Item) ([]map[string]any, error) {
	switch run.operation {
	case "getAll":
		return run.searchVideos()
	case "upload":
		return run.upload(item)
	case "update":
		return run.updateVideo()
	}
	id, err := run.required("videoId", "the video's ID")
	if err != nil {
		return nil, err
	}
	options := mapValue(run.ir.Parameters["options"])
	switch run.operation {
	case "get":
		parts, err := run.parts()
		if err != nil {
			return nil, err
		}
		query := url.Values{"part": {parts}, "id": {id}}
		youTubeContentOwner(options, query)
		return run.one("videos.list", "/videos", query)
	case "delete":
		query := url.Values{"id": {id}}
		youTubeContentOwner(options, query)
		return run.done("videos.delete", http.MethodDelete, "/videos", query)
	default: // rate
		rating := youTubeDefaultRating
		if stored, present := run.ir.Parameters["rating"]; present {
			// An expression that found nothing is not a like.
			rating = strings.TrimSpace(textValue(stored, ""))
		}
		switch rating {
		case "like", "dislike", "none":
		case "":
			return nil, run.errorf("a rating (like, dislike or none) is required to rate a video")
		default:
			return nil, run.errorf("rating %q is not like, dislike or none", rating)
		}
		return run.done("videos.rate", http.MethodPost, "/videos/rate", url.Values{"id": {id}, "rating": {rating}})
	}
}

// searchVideos is n8n's video Get Many: a search for videos, of the signed-in
// account's own unless a filter is set.
func (run youTubeRun) searchVideos() ([]map[string]any, error) {
	limit, err := run.limit()
	if err != nil {
		return nil, err
	}
	filters, options := mapValue(run.ir.Parameters["filters"]), mapValue(run.ir.Parameters["options"])
	query := url.Values{"part": {"snippet"}, "type": {"video"}}
	if _, both := filters["forDeveloper"]; both && youTubeText(filters, "relatedToVideoId") != "" {
		return nil, run.errorf("filters.relatedToVideoId cannot be combined with filters.forDeveloper; remove one")
	}
	// n8n searches all of YouTube once any filter is set, even an empty one.
	if len(filters) == 0 {
		query.Set("forMine", "true")
	}
	for _, key := range []string{"channelId", "q", "regionCode", "relatedToVideoId", "videoCategoryId", "videoType"} {
		if value := youTubeText(filters, key); value != "" {
			query.Set(key, value)
		}
	}
	for _, key := range []string{"publishedAfter", "publishedBefore"} {
		value, present, err := run.dateTime(filters, key)
		if err != nil {
			return nil, err
		}
		if present {
			query.Set(key, value)
		}
	}
	if _, present := filters["forDeveloper"]; present {
		query.Set("forDeveloper", strconv.FormatBool(boolParameter(filters["forDeveloper"], false)))
	}
	// YouTube takes "true" or "any" here; off is any, its default.
	if boolParameter(filters["videoSyndicated"], false) {
		query.Set("videoSyndicated", "true")
	}
	for _, key := range []string{"order", "safeSearch"} {
		if value := youTubeText(options, key); value != "" {
			query.Set(key, value)
		}
	}
	return run.list("search.list", "/search", query, limit)
}

// videoWrite builds the snippet, status and recording details a video upload
// or update sends from its fields, and the parts they fill.
func (run youTubeRun) videoWrite(fields map[string]any, update bool) (map[string]any, []string, error) {
	title, err := run.required("title", "a title")
	if err != nil {
		return nil, nil, err
	}
	snippet := map[string]any{"title": title}
	if category := strings.TrimSpace(textValue(run.ir.Parameters["categoryId"], "")); category != "" {
		snippet["categoryId"] = category
	} else if update {
		return nil, nil, run.errorf("the video's category (categoryId) is required to update a video: YouTube refuses a title and description sent without it")
	}
	if description := textValue(fields["description"], ""); description != "" {
		snippet["description"] = description
	}
	if tags := youTubeTags(fields["tags"]); len(tags) > 0 {
		snippet["tags"] = tags
	}
	if language := youTubeText(fields, "defaultLanguage"); language != "" {
		snippet["defaultLanguage"] = language
	}
	status := map[string]any{}
	for _, key := range []string{"privacyStatus", "license"} {
		if value := youTubeText(fields, key); value != "" {
			status[key] = value
		}
	}
	for _, key := range []string{"embeddable", "publicStatsViewable", "selfDeclaredMadeForKids"} {
		if _, present := fields[key]; present {
			status[key] = boolParameter(fields[key], false)
		}
	}
	publishAt, present, err := run.dateTime(fields, "publishAt")
	if err != nil {
		return nil, nil, err
	}
	if present {
		status["publishAt"] = publishAt
	}
	body := map[string]any{"snippet": snippet}
	parts := []string{"snippet"}
	if len(status) > 0 {
		body["status"] = status
		parts = append(parts, "status")
	}
	recorded, present, err := run.dateTime(fields, "recordingDate")
	if err != nil {
		return nil, nil, err
	}
	if present {
		body["recordingDetails"] = map[string]any{"recordingDate": recorded}
		parts = append(parts, "recordingDetails")
	}
	return body, parts, nil
}

// youTubeVideoStatusFields are the status fields videos.update writes. A
// status part sent without one of them resets it to YouTube's default: a
// private video sent without privacyStatus becomes public.
var youTubeVideoStatusFields = []string{
	"privacyStatus", "embeddable", "license", "publicStatsViewable", "publishAt", "selfDeclaredMadeForKids", "containsSyntheticMedia",
}

// updateVideo sends the parts the update has something for. A status or
// recording-details part it has nothing for is left out rather than sent
// empty, which would reset the video's privacy. YouTube clears or resets what
// a part it is sent leaves out, so each is completed with the video's current
// values for the fields the update does not name, read first.
func (run youTubeRun) updateVideo() ([]map[string]any, error) {
	id, err := run.required("videoId", "the video's ID")
	if err != nil {
		return nil, err
	}
	fields := mapValue(run.ir.Parameters["updateFields"])
	body, parts, err := run.videoWrite(fields, true)
	if err != nil {
		return nil, err
	}
	body["id"] = id
	status, sends := body["status"].(map[string]any)
	reads := []string{"snippet"}
	if sends {
		reads = append(reads, "status")
	}
	current, err := run.current("videos.list (reading the video before the update)", "/videos", "video", id, reads, fields)
	if err != nil {
		return nil, err
	}
	keepYouTubeFields(mapValue(body["snippet"]), fields, mapValue(current["snippet"]), youTubeVideoSnippetFields)
	if sends {
		keepVideoStatus(status, mapValue(current["status"]))
	}
	query := url.Values{"part": {strings.Join(parts, ",")}}
	youTubeContentOwner(fields, query)
	return run.written("videos.update", http.MethodPut, "/videos", query, body)
}

// youTubeVideoSnippetFields and youTubePlaylistSnippetFields are the snippet
// fields an update clears when it is sent without them.
var (
	youTubeVideoSnippetFields    = []string{"description", "tags", "defaultLanguage", "defaultAudioLanguage"}
	youTubePlaylistSnippetFields = []string{"description", "defaultLanguage"}
)

// current reads the given parts of a video or playlist that is about to be
// updated.
func (run youTubeRun) current(action, path, kind, id string, parts []string, fields map[string]any) (map[string]any, error) {
	query := url.Values{"part": {strings.Join(parts, ",")}, "id": {id}}
	youTubeContentOwner(fields, query)
	var answer struct {
		Items []map[string]any `json:"items"`
	}
	if err := run.call(action, http.MethodGet, path, query, nil, &answer); err != nil {
		return nil, err
	}
	for _, part := range parts {
		if len(answer.Items) == 0 || mapValue(answer.Items[0][part]) == nil {
			return nil, run.errorf("%s %q was not found, or its %s could not be read; it was not updated, since YouTube would have cleared what the update does not set", kind, id, part)
		}
	}
	return answer.Items[0], nil
}

// keepYouTubeFields fills in the current value of every field the update does
// not name. One that it names and leaves empty is cleared.
func keepYouTubeFields(sent, named, current map[string]any, keys []string) {
	for _, key := range keys {
		if _, set := named[key]; set {
			continue
		}
		if value, found := current[key]; found && value != nil && value != "" {
			sent[key] = value
		}
	}
}

// keepVideoStatus fills in every status field the update does not set. A
// scheduled publishAt is not kept when the update makes the video anything but
// private, since YouTube schedules only private videos.
func keepVideoStatus(status, current map[string]any) {
	for _, key := range youTubeVideoStatusFields {
		if _, set := status[key]; set {
			continue
		}
		value, found := current[key]
		if !found || value == nil {
			continue
		}
		if key == "publishAt" {
			if privacy, _ := status["privacyStatus"].(string); privacy != "private" && privacy != "" {
				continue
			}
		}
		status[key] = value
	}
}

// --- Upload ------------------------------------------------------------------------

// youTubeVideoFile is the item's video, read from the binary store.
type youTubeVideoFile struct {
	body      io.Reader
	closer    io.Closer
	size      int64
	mediaType string
}

// videoFile opens the item's binary field. Its size must be known before the
// upload starts, since YouTube is told it up front: from the store, from the
// item's reference, or by reading a file of unknown size up to a limit.
func (run youTubeRun) videoFile(item workflow.Item) (youTubeVideoFile, error) {
	property, err := fileField(run.ir.Parameters, "binaryProperty")
	if err != nil {
		return youTubeVideoFile{}, run.errorf("%w", err)
	}
	reference, found := item.Binary[property]
	if !found || reference.ID == "" {
		return youTubeVideoFile{}, run.errorf("the item has no binary field %q to upload; name the field that holds the video in Input binary field", property)
	}
	if run.request.Binaries == nil {
		return youTubeVideoFile{}, run.errorf("uploads binary field %q, but this run has no binary store", property)
	}
	stored, resolved, err := run.request.Binaries.Get(reference.ID)
	if err != nil {
		return youTubeVideoFile{}, run.errorf("read binary field %q: %w", property, err)
	}
	file := youTubeVideoFile{
		closer:    stored,
		size:      resolved.Size,
		mediaType: firstNonEmpty(reference.MediaType, resolved.MediaType, "application/octet-stream"),
	}
	if file.size <= 0 {
		file.size = reference.Size
	}
	if file.size > 0 {
		file.body = io.LimitReader(stored, file.size)
		return file, nil
	}
	contents, err := io.ReadAll(io.LimitReader(stored, youTubeUnsizedUploadLimit+1))
	if err != nil {
		_ = stored.Close()
		return youTubeVideoFile{}, run.errorf("read binary field %q: %w", property, err)
	}
	if len(contents) > youTubeUnsizedUploadLimit {
		_ = stored.Close()
		return youTubeVideoFile{}, run.errorf("binary field %q has no recorded size and is larger than %d MiB, the most of a file of unknown size that is read into memory to upload it; nothing was sent. Store the video with its size (for example from a node that records it) to upload a larger file", property, youTubeUnsizedUploadLimit>>20)
	}
	if len(contents) == 0 {
		_ = stored.Close()
		return youTubeVideoFile{}, run.errorf("binary field %q is empty; there is no video to upload", property)
	}
	file.body, file.size = bytes.NewReader(contents), int64(len(contents))
	return file, nil
}

// upload sends the item's video with YouTube's resumable upload: one call
// with the video's details opens an upload session, and the file follows in
// chunks to the session's address, each a request of its own so a long video
// never has to fit in one request's timeout.
func (run youTubeRun) upload(item workflow.Item) ([]map[string]any, error) {
	options := mapValue(run.ir.Parameters["options"])
	metadata, parts, err := run.videoWrite(options, false)
	if err != nil {
		return nil, err
	}
	file, err := run.videoFile(item)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.closer.Close() }()

	query := url.Values{
		"uploadType": {"resumable"},
		"part":       {strings.Join(parts, ",")},
		// n8n's default, which is not YouTube's: subscribers are told only
		// when the author asks for it.
		"notifySubscribers": {strconv.FormatBool(boolParameter(options["notifySubscribers"], false))},
	}
	session, err := run.openUploadSession(query, metadata, file)
	if err != nil {
		return nil, err
	}
	video, err := run.sendChunks(session, file)
	if err != nil {
		return nil, err
	}
	answer := map[string]any{}
	for key, value := range video {
		answer[key] = value
	}
	// n8n answers the new video's ID as uploadId.
	answer["uploadId"] = video["id"]
	return []map[string]any{answer}, nil
}

// openUploadSession sends the video's details and answers where its bytes go.
// The session address must be on the host the session was opened on: the
// credential's token goes with every chunk, so a session answered on another
// host is refused rather than followed.
func (run youTubeRun) openUploadSession(query url.Values, metadata map[string]any, file youTubeVideoFile) (*url.URL, error) {
	target, err := url.Parse(youTubeUploadAPIRoot + "/videos")
	if err != nil {
		return nil, run.errorf("the upload address could not be built: %w", err)
	}
	target.RawQuery = query.Encode()
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return nil, run.errorf("encode the video's details: %w", err)
	}
	header := http.Header{}
	header.Set("Content-Type", "application/json; charset=UTF-8")
	header.Set("X-Upload-Content-Length", strconv.FormatInt(file.size, 10))
	header.Set("X-Upload-Content-Type", file.mediaType)
	status, answer, contents, err := run.send(http.MethodPost, target, header, bytes.NewReader(encoded), int64(len(encoded)))
	if err != nil {
		return nil, err
	}
	if status >= 300 {
		return nil, youTubeRefusal(run.ir, "videos.insert", status, contents)
	}
	location := answer.Get("Location")
	session, err := url.Parse(location)
	if err != nil || location == "" {
		return nil, run.errorf("YouTube opened no upload session: its answer named no address to send the video to")
	}
	if !session.IsAbs() || session.Scheme != target.Scheme || session.Host != target.Host {
		return nil, run.errorf("YouTube's upload session is on another host than the upload was opened on (%s); the video was not sent", target.Host)
	}
	return session, nil
}

// sendChunks sends the file to the session a chunk at a time and answers the
// video YouTube created. A chunk YouTube keeps only part of is sent again from
// where it stopped, after a wait that grows while YouTube keeps nothing. A
// chunk met with a server error or a dropped connection is not lost: the
// session is asked how much it has, and the upload goes on from there.
func (run youTubeRun) sendChunks(session *url.URL, file youTubeVideoFile) (map[string]any, error) {
	buffer := make([]byte, youTubeUploadChunk)
	var offset int64
	stalls := 0
	for offset < file.size {
		want := int64(len(buffer))
		if remaining := file.size - offset; remaining < want {
			want = remaining
		}
		read, err := io.ReadFull(file.body, buffer[:want])
		if err != nil {
			return nil, run.errorf("read the video at byte %d of %d: %w", offset, file.size, err)
		}
		// sent is how much of this chunk YouTube has.
		for sent := 0; sent < read; {
			start := offset + int64(sent)
			header := http.Header{}
			header.Set("Content-Type", file.mediaType)
			header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, offset+int64(read)-1, file.size))
			status, answer, contents, err := run.send(http.MethodPut, session, header, bytes.NewReader(buffer[sent:read]), int64(read-sent))
			if run.retryable(status, err) {
				received, video, err := run.resume(session, file, start, status, contents, err)
				if err != nil || video != nil {
					return video, err
				}
				if received < offset || received > offset+int64(read) {
					return nil, run.errorf("after a failed request YouTube's upload session has %d bytes of the video, not a count within the chunk at bytes %d-%d; the upload was stopped", received, offset, offset+int64(read)-1)
				}
				sent = int(received - offset)
				continue
			}
			if err != nil {
				return nil, err
			}
			switch {
			case status == http.StatusOK || status == http.StatusCreated:
				return run.uploadedVideo(contents)
			case status == http.StatusPermanentRedirect:
				received, err := youTubeReceived(answer.Get("Range"))
				if err != nil || received < offset || received > offset+int64(read) {
					return nil, run.errorf("YouTube's upload answer does not say how much of the video it has (Range %q)", answer.Get("Range"))
				}
				if received <= start {
					stalls++
					if stalls >= youTubeUploadStalls {
						return nil, run.errorf("YouTube kept none of the video after byte %d in %d tries; the upload was stopped", start, stalls)
					}
					if err := youTubeSleep(run.ctx, youTubeBackoff(stalls)); err != nil {
						return nil, run.errorf("the upload was stopped: %w", err)
					}
				} else {
					stalls = 0
				}
				sent = int(received - offset)
			default:
				return nil, youTubeRefusal(run.ir, "videos.insert (sending the video)", status, contents)
			}
		}
		offset += int64(read)
	}
	return nil, run.errorf("YouTube took all %d bytes of the video without finishing the upload", file.size)
}

// retryable is a request worth resuming after: one that got no whole answer
// while the run is still going, or a server error YouTube asks clients to
// retry.
func (run youTubeRun) retryable(status int, err error) bool {
	if err != nil {
		var transport youTubeTransportError
		return errors.As(err, &transport) && run.ctx.Err() == nil
	}
	switch status {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// resume asks the upload session how much of the video it has after a
// failed request, with a growing wait before each ask, up to
// youTubeUploadRetries asks in a row. It answers the byte count to go on
// from, or the video when YouTube already has all of it.
func (run youTubeRun) resume(session *url.URL, file youTubeVideoFile, at int64, status int, contents []byte, failure error) (int64, map[string]any, error) {
	for retry := 1; ; retry++ {
		if retry > youTubeUploadRetries {
			var last string
			if failure != nil {
				last = failure.Error()
			} else {
				last = youTubeRefusal(run.ir, "videos.insert (sending the video)", status, contents).Error()
			}
			return 0, nil, run.errorf("the upload failed %d times in a row near byte %d of %d and was stopped; the last failure: %s", retry, at, file.size, last)
		}
		if err := youTubeSleep(run.ctx, youTubeBackoff(retry)); err != nil {
			return 0, nil, run.errorf("the upload was stopped: %w", err)
		}
		header := http.Header{}
		header.Set("Content-Range", fmt.Sprintf("bytes */%d", file.size))
		var answer http.Header
		status, answer, contents, failure = run.send(http.MethodPut, session, header, http.NoBody, 0)
		if run.retryable(status, failure) {
			continue
		}
		if failure != nil {
			return 0, nil, failure
		}
		switch status {
		case http.StatusOK, http.StatusCreated:
			video, err := run.uploadedVideo(contents)
			return 0, video, err
		case http.StatusPermanentRedirect:
			received, err := youTubeReceived(answer.Get("Range"))
			if err != nil {
				return 0, nil, run.errorf("YouTube's upload session does not say how much of the video it has (Range %q)", answer.Get("Range"))
			}
			return received, nil, nil
		default:
			return 0, nil, youTubeRefusal(run.ir, "videos.insert (resuming the upload)", status, contents)
		}
	}
}

// youTubeRefusal is a refusal of the upload, which does not go through GoogleClient.
func youTubeRefusal(ir workflow.IRNode, action string, status int, contents []byte) *GoogleAPIError {
	api := googleAPIOf(youTubeAPIRoot + "/")
	return googleerr.Call{Node: ir.Name, Service: api.name, API: api.api, Action: action, Scope: api.scope}.Refused(status, contents)
}

// uploadedVideo reads the video a finished upload answers.
func (run youTubeRun) uploadedVideo(contents []byte) (map[string]any, error) {
	var video map[string]any
	if err := json.Unmarshal(contents, &video); err != nil || video == nil {
		return nil, run.errorf("YouTube finished the upload but its answer is not the video: %s", truncateUTF8(strings.TrimSpace(string(contents)), 200))
	}
	return video, nil
}

// youTubeReceived reads a resumable upload's Range answer, "bytes=0-N", as
// how many bytes YouTube has: N+1, or 0 when it names none.
func youTubeReceived(header string) (int64, error) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, nil
	}
	span, found := strings.CutPrefix(header, "bytes=")
	if !found {
		return 0, errors.New("not a byte range")
	}
	first, last, found := strings.Cut(span, "-")
	if !found || strings.TrimSpace(first) != "0" {
		return 0, errors.New("not a range from the start")
	}
	end, err := strconv.ParseInt(strings.TrimSpace(last), 10, 64)
	if err != nil || end < 0 || end == math.MaxInt64 {
		return 0, errors.New("not a byte offset")
	}
	return end + 1, nil
}

// send makes one upload request through the egress policy, signed with the
// credential (whose allowed hosts it is checked against), without following
// a redirect, and answers its status, headers and body.
func (run youTubeRun) send(method string, target *url.URL, header http.Header, body io.Reader, length int64) (int, http.Header, []byte, error) {
	google := run.executor.google
	if err := google.policy.CheckURL(target); err != nil {
		return 0, nil, nil, run.errorf("%w", safehttp.RedactError(err))
	}
	httpRequest, err := http.NewRequestWithContext(run.ctx, method, target.String(), body)
	if err != nil {
		return 0, nil, nil, run.errorf("the upload request could not be built")
	}
	httpRequest.ContentLength = length
	for key, values := range header {
		httpRequest.Header[key] = values
	}
	if err := run.request.AuthenticateAs(run.ctx, run.ir, YouTubeCredentialType, httpRequest); err != nil {
		return 0, nil, nil, err
	}
	response, err := run.executor.stopping.Do(httpRequest)
	if err != nil {
		return 0, nil, nil, youTubeTransportError{run.errorf("YouTube could not be reached: %w", safehttp.RedactError(err))}
	}
	contents, truncated, err := google.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return 0, nil, nil, youTubeTransportError{run.errorf("read YouTube's answer: %w", err)}
	}
	if truncated {
		return 0, nil, nil, run.errorf("YouTube's answer exceeds the configured size limit")
	}
	return response.StatusCode, response.Header, contents, nil
}
