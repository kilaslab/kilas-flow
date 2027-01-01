package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// pageServer records each request and answers it with what answer gives for its
// number, counted from 1.
type pageServer struct {
	*httptest.Server
	mu   sync.Mutex
	sent []sentPage
}

type sentPage struct {
	uri, body, header, authorization string
	at                               time.Time
}

func servePages(t *testing.T, answer func(w http.ResponseWriter, r *http.Request, number int)) *pageServer {
	t.Helper()
	server := &pageServer{}
	server.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		server.mu.Lock()
		server.sent = append(server.sent, sentPage{r.URL.RequestURI(), string(body), r.Header.Get("X-Page"), r.Header.Get("Authorization"), time.Now()})
		number := len(server.sent)
		server.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		answer(w, r, number)
	}))
	t.Cleanup(server.Close)
	return server
}

func (server *pageServer) addresses() []string {
	server.mu.Lock()
	defer server.mu.Unlock()
	var all []string
	for _, sent := range server.sent {
		all = append(all, sent.uri)
	}
	return all
}

func pageRow(kind, name string, value any) map[string]any {
	return map[string]any{"parameters": []any{map[string]any{"type": kind, "name": name, "value": value}}}
}

// byPage asks for page 1, 2, 3 and so on.
func byPage(url string, more map[string]any) map[string]any {
	parameters := map[string]any{
		"method": "GET", "url": url, "pagination": nodes.HTTPPagesByParameter, "pageParameters": pageRow("query", "page", expr("{{ $pageCount + 1 }}")),
	}
	for key, value := range more {
		parameters[key] = value
	}
	return parameters
}

func runPages(t *testing.T, parameters map[string]any, request engine.Request, items ...workflow.Item) ([]workflow.Item, error) {
	t.Helper()
	ir := httpNode(parameters)
	if err := ir.Definition.Validate(workflow.Node{Parameters: parameters}); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	output, err := nodes.NewHTTPExecutor(localPolicy()).Execute(t.Context(), ir, workflow.NodeInput{"main": items}, request)
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func itemsAsJSON(items []workflow.Item) string {
	all := make([]map[string]any, len(items))
	for index, item := range items {
		all[index] = item.JSON
	}
	encoded, _ := json.Marshal(all)
	return string(encoded)
}

// lists answers ?page=1 and 2 with two rows and one, and the rest with empty.
func lists(empty string) func(w http.ResponseWriter, r *http.Request, number int) {
	return func(w http.ResponseWriter, r *http.Request, _ int) {
		switch r.URL.Query().Get("page") {
		case "1":
			_, _ = io.WriteString(w, `[{"id":1},{"id":2}]`)
		case "2":
			_, _ = io.WriteString(w, `[{"id":3}]`)
		default:
			_, _ = io.WriteString(w, empty)
		}
	}
}

func TestHTTPPagesUntilTheAnswerIsEmpty(t *testing.T) {
	t.Parallel()
	for name, empty := range map[string]string{"a list": "[]", "an object": "{}", "null": "null", "no body": " ", "a list with space": "[ ]"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := servePages(t, lists(empty))
			items, err := runPages(t, byPage(server.URL+"/rows?page=9&size=2", map[string]any{"sendQuery": true, "queryParameters": map[string]any{"q": "a b"}}), engine.Request{})
			if err != nil || itemsAsJSON(items) != `[{"id":1},{"id":2},{"id":3}]` {
				t.Fatalf("items = %s, error %v", itemsAsJSON(items), err)
			}
			want := []string{"/rows?page=1&q=a+b&size=2", "/rows?page=2&q=a+b&size=2", "/rows?page=3&q=a+b&size=2"}
			if got := server.addresses(); !reflect.DeepEqual(got, want) {
				t.Errorf("requests = %v, want %v", got, want)
			}
		})
	}
}

// A list that is empty from the start gives what one request would.
func TestHTTPPagesWithoutAnyResult(t *testing.T) {
	t.Parallel()
	server := servePages(t, func(w http.ResponseWriter, _ *http.Request, _ int) { _, _ = io.WriteString(w, "[]") })
	if items, err := runPages(t, byPage(server.URL, nil), engine.Request{}); err != nil || len(items) != 0 {
		t.Errorf("items = %s, error %v, want none", itemsAsJSON(items), err)
	}
}

// Each item has its own pages.
func TestHTTPPagesStartAgainForEachItem(t *testing.T) {
	t.Parallel()
	server := servePages(t, lists("[]"))
	parameters := byPage(server.URL+"/rows", map[string]any{"url": expr(server.URL + "/{{ $json.shop }}"), "maxPages": expr("{{ $json.most }}")})
	items, err := runPages(t, parameters, engine.Request{}, workflow.Item{JSON: map[string]any{"shop": "a", "most": 1.0}}, workflow.Item{JSON: map[string]any{"shop": "b", "most": "2"}})
	if err != nil || len(items) != 5 {
		t.Fatalf("items = %s, error %v", itemsAsJSON(items), err)
	}
	if got, want := server.addresses(), []string{"/a?page=1", "/b?page=1", "/b?page=2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
}

func TestHTTPPagesEndWithAStatusCode(t *testing.T) {
	t.Parallel()
	gone := func(w http.ResponseWriter, r *http.Request, number int) {
		if number == 3 {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"no such page"}`)
			return
		}
		_, _ = fmt.Fprintf(w, `[{"id":%d}]`, number)
	}
	server := servePages(t, gone)
	items, err := runPages(t, byPage(server.URL, map[string]any{"pagesDoneWhen": nodes.HTTPPagesDoneCodes, "pagesDoneStatusCodes": "410, 404"}), engine.Request{})
	if err != nil || itemsAsJSON(items) != `[{"id":1},{"id":2}]` {
		t.Errorf("items = %s, error %v", itemsAsJSON(items), err)
	}

	// Another code fails the step as it does without pages.
	server = servePages(t, gone)
	_, err = runPages(t, byPage(server.URL, map[string]any{"pagesDoneWhen": nodes.HTTPPagesDoneCodes, "pagesDoneStatusCodes": "410"}), engine.Request{})
	var status *nodes.HTTPStatusError
	if !errors.As(err, &status) || status.StatusCode != 404 || strings.Count(err.Error(), "Call API") != 1 {
		t.Errorf("error = %v, want the 404 with the step named once", err)
	}

	// And is an answer, and the last one, where the step takes errors for answers.
	server = servePages(t, gone)
	items, err = runPages(t, byPage(server.URL, map[string]any{"neverError": true}), engine.Request{})
	if err != nil || itemsAsJSON(items) != `[{"id":1},{"id":2},{"error":"no such page"}]` || len(server.addresses()) != 3 {
		t.Errorf("items = %s, error %v after %d requests", itemsAsJSON(items), err, len(server.addresses()))
	}
}

// The expression reads the answer, and the page it is true for counts.
func TestHTTPPagesByACursorUntilAnExpressionIsTrue(t *testing.T) {
	t.Parallel()
	cursors := func(w http.ResponseWriter, _ *http.Request, number int) {
		w.Header().Set("X-Total-Pages", "3")
		_, _ = fmt.Fprintf(w, `{"id":%d,"meta":{"next":"c%d","more":%t}}`, number, number, number < 3)
	}
	for name, test := range map[string]struct {
		done any
		want int
	}{
		"a field":       {expr("{{ !$response.body.meta.more }}"), 3},
		"a header":      {expr("{{ $pageCount >= $response.headers['x-total-pages'] }}"), 3},
		"the item":      {expr("{{ $pageCount === $json.pages }}"), 2},
		"the request":   {expr("{{ $request.qs.cursor === 'c1' && $request.headers['x-shop'] === 'a' && $request.url.endsWith('/rows') }}"), 2},
		"the status":    {expr("{{ $response.statusCode === 200 }}"), 1},
		"text in a mix": {expr("{{ $pageCount === 2 }} "), 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := servePages(t, cursors)
			items, err := runPages(t, map[string]any{
				"method": "GET", "url": server.URL + "/rows", "pagination": nodes.HTTPPagesByParameter, "sendHeaders": true, "headers": map[string]any{"X-Shop": "a"},
				"pageParameters": pageRow("query", "cursor", expr("{{ $response.body.meta.next }}")),
				"pagesDoneWhen":  nodes.HTTPPagesDoneExpression, "pagesDoneExpression": test.done,
			}, engine.Request{}, workflow.Item{JSON: map[string]any{"pages": 2.0}})
			if err != nil || len(items) != test.want {
				t.Fatalf("items = %s, error %v, want %d", itemsAsJSON(items), err, test.want)
			}
			if got, want := server.addresses(), []string{"/rows", "/rows?cursor=c1", "/rows?cursor=c2"}[:test.want]; !reflect.DeepEqual(got, want) {
				t.Errorf("requests = %v, want %v", got, want)
			}
		})
	}
}

func TestHTTPPagesPutTheirParametersWhereTheyGo(t *testing.T) {
	t.Parallel()
	rows := map[string]any{"parameters": []any{
		map[string]any{"type": "header", "name": "X-Page", "value": expr("{{ $pageCount }}")},
		map[string]any{"type": "body", "name": "page", "value": expr("{{ $pageCount + 1 }}")},
		map[string]any{"type": "body", "name": "after", "value": expr("{{ $response.body[0].id }}")},
		map[string]any{"type": "query", "name": "", "value": ""},
	}}
	for name, test := range map[string]struct {
		more map[string]any
		want []string
	}{
		"no body":   {nil, []string{`{"page":1}`, `{"after":1,"page":2}`}},
		"fields":    {map[string]any{"sendBody": true, "bodyFields": map[string]any{"q": "x"}}, []string{`{"page":1,"q":"x"}`, `{"after":1,"page":2,"q":"x"}`}},
		"JSON text": {map[string]any{"sendBody": true, "body": `{"big":12345678901234567890,"page":0}`}, []string{`{"big":12345678901234567890,"page":1}`, `{"after":1,"big":12345678901234567890,"page":2}`}},
		"a form":    {map[string]any{"sendBody": true, "bodyType": "form", "bodyFields": map[string]any{"q": "x"}}, []string{`page=1&q=x`, `after=1&page=2&q=x`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := servePages(t, func(w http.ResponseWriter, _ *http.Request, number int) { _, _ = fmt.Fprintf(w, `[{"id":%d}]`, number) })
			parameters := byPage(server.URL, map[string]any{"method": "POST", "pageParameters": rows, "maxPages": 2.0})
			for key, value := range test.more {
				parameters[key] = value
			}
			if _, err := runPages(t, parameters, engine.Request{}); err != nil {
				t.Fatal(err)
			}
			for index, sent := range server.sent {
				if sent.body != test.want[index] || sent.header != strconv.Itoa(index) {
					t.Errorf("request %d has body %s and X-Page %q, want %s", index+1, sent.body, sent.header, test.want[index])
				}
			}
		})
	}

	t.Run("a multipart body", func(t *testing.T) {
		t.Parallel()
		server := servePages(t, func(w http.ResponseWriter, _ *http.Request, _ int) { _, _ = io.WriteString(w, `[1]`) })
		_, err := runPages(t, byPage(server.URL, map[string]any{"method": "POST", "maxPages": 1.0, "pageParameters": pageRow("body", "page", expr("{{ $pageCount + 1 }}")),
			"sendBody": true, "bodyType": "multipart", "formParts": map[string]any{"parts": []any{}, "parameters": []any{}}}), engine.Request{})
		if err != nil || !strings.Contains(server.sent[0].body, `name="page"`) {
			t.Errorf("body = %s, error %v", server.sent[0].body, err)
		}
	})
}

func TestHTTPPagesByTheAddressInTheAnswer(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		next func(server string) string
		want string
	}{
		"absolute":      {func(server string) string { return server + "/v1/rows?page=2&size=7" }, "/v1/rows?key=k&page=2&size=7"},
		"a path":        {func(string) string { return "/v2/rows?page=2" }, "/v2/rows?key=k&page=2&size=5"},
		"a query":       {func(string) string { return "?page=2" }, "/v1/rows?key=k&page=2&size=5"},
		"a relative":    {func(string) string { return "more?page=2 a" }, "/v1/more?key=k&page=2+a&size=5"},
		"without query": {func(string) string { return "/v1/rows/2" }, "/v1/rows/2?key=k&size=5"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var address string
			server := servePages(t, func(w http.ResponseWriter, _ *http.Request, number int) {
				next := "null"
				if number == 1 {
					encoded, _ := json.Marshal(test.next(address))
					next = string(encoded)
				}
				_, _ = fmt.Fprintf(w, `{"id":%d,"next":%s}`, number, next)
			})
			address = server.URL
			items, err := runPages(t, map[string]any{
				"method": "GET", "url": server.URL + "/v1/rows", "sendQuery": true, "queryParameters": map[string]any{"size": "5", "key": "k"},
				"pagination": nodes.HTTPPagesByNextURL, "nextPageUrl": expr("{{ $response.body.next }}"),
			}, engine.Request{})
			if err != nil || len(items) != 2 {
				t.Fatalf("items = %s, error %v", itemsAsJSON(items), err)
			}
			if got := server.addresses(); len(got) != 2 || got[0] != "/v1/rows?key=k&size=5" || got[1] != test.want {
				t.Errorf("requests = %v, want the second to be %s", got, test.want)
			}
		})
	}
}

func TestHTTPPagesFollowALinkHeader(t *testing.T) {
	t.Parallel()
	server := servePages(t, func(w http.ResponseWriter, _ *http.Request, number int) {
		if number < 3 {
			w.Header().Set("Link", fmt.Sprintf(`</rows?page=%d>; rel="next", </rows?page=9>; rel="last"`, number+1))
		}
		_, _ = fmt.Fprintf(w, `[{"id":%d}]`, number)
	})
	items, err := runPages(t, map[string]any{"method": "GET", "url": server.URL + "/rows", "pagination": nodes.HTTPPagesByNextURL,
		"nextPageUrl": expr(`{{ $response.headers.link?.match(/<([^>]+)>; rel="next"/)?.[1] }}`), "fullResponse": true}, engine.Request{})
	if err != nil || len(items) != 3 || items[2].JSON["statusCode"] != 200.0 || fmt.Sprint(items[2].JSON["body"]) != "[map[id:3]]" {
		t.Fatalf("items = %s, error %v, want one for each page", itemsAsJSON(items), err)
	}
	if got, want := server.addresses(), []string{"/rows", "/rows?page=2", "/rows?page=3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
}

func TestHTTPPagesStopAtTheMost(t *testing.T) {
	t.Parallel()
	endless := func(w http.ResponseWriter, _ *http.Request, number int) { _, _ = fmt.Fprintf(w, `[{"id":%d}]`, number) }
	for name, test := range map[string]struct {
		most  any
		want  int
		fails string
	}{
		"what the step says": {3.0, 3, ""},
		"nothing said":       {nil, nodes.HTTPDefaultPages, ""},
		"all of them":        {0.0, nodes.HTTPMaxPages, "1000 pages came"},
		"above the limit":    {5000.0, nodes.HTTPMaxPages, "1000 pages came"},
		"read of the answer": {expr("{{ $response.body[0].id + 1 }}"), nodes.HTTPMaxPages, "1000 pages came"},
		"no number":          {expr("{{ $json.most }}"), 0, `"Maximum pages" must be a number`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := servePages(t, endless)
			parameters := byPage(server.URL, nil)
			if test.most != nil {
				parameters["maxPages"] = test.most
			}
			items, err := runPages(t, parameters, engine.Request{})
			if test.fails == "" && (err != nil || len(items) != test.want) || test.fails != "" && (err == nil || !strings.Contains(err.Error(), test.fails)) {
				t.Errorf("%d items, error %v", len(items), err)
			}
			if got := len(server.addresses()); got != test.want {
				t.Errorf("%d requests, want %d", got, test.want)
			}
		})
	}
}

// A service that does not know the parameter gives its first page for ever.
func TestHTTPPagesStopWhenTheAnswerStaysTheSame(t *testing.T) {
	t.Parallel()
	server := servePages(t, func(w http.ResponseWriter, _ *http.Request, _ int) { _, _ = io.WriteString(w, `{"rows":[]}`) })
	_, err := runPages(t, byPage(server.URL, nil), engine.Request{})
	if err == nil || !strings.Contains(err.Error(), `node "Call API": the same answer came 5 times in a row`) || len(server.addresses()) != 5 {
		t.Errorf("error = %v after %d requests", err, len(server.addresses()))
	}
}

// A credential is not taken to a host that an answer names, unless its own list does.
func TestHTTPPagesKeepACredentialAtItsHost(t *testing.T) {
	t.Parallel()
	other := servePages(t, func(w http.ResponseWriter, _ *http.Request, _ int) { _, _ = io.WriteString(w, `{"id":2}`) })
	// The same machine under another name.
	elsewhere := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
	server := servePages(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		_, _ = fmt.Fprintf(w, `{"id":1,"next":%q}`, elsewhere+"/rows")
	})
	for name, test := range map[string]struct {
		domains []string
		signed  bool
		fails   string
	}{
		"not on its list": {[]string{"127.0.0.1"}, true, `is not allowed for host "localhost"`},
		"without a list":  {nil, true, "the next page is at localhost, and the credential was used for 127.0.0.1"},
		"on its list":     {[]string{"127.0.0.1", "localhost"}, true, ""},
		"no credential":   {nil, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			before := len(other.addresses())
			ir := httpNode(map[string]any{"method": "GET", "url": server.URL, "pagination": nodes.HTTPPagesByNextURL, "nextPageUrl": expr("{{ $response.body.next }}")})
			if test.signed {
				ir.Credentials = map[string]string{"httpHeaderAuth": "c"}
			}
			output, err := nodes.NewHTTPExecutor(localPolicy()).Execute(t.Context(), ir, nil, engine.Request{Credentials: &stubCredentials{credential: engine.Credential{
				ID: "c", Name: "Key", Type: "httpHeaderAuth", Fields: map[string]string{"name": "Authorization", "value": "secret"}, AllowedDomains: test.domains,
			}}})
			reached := len(other.addresses()) - before
			if test.fails != "" {
				if err == nil || !strings.Contains(err.Error(), test.fails) || reached != 0 {
					t.Errorf("error = %v after %d requests to the other host", err, reached)
				}
				return
			}
			if err != nil || len(output[0]) != 2 || reached != 1 || test.signed != (other.sent[before].authorization == "secret") {
				t.Errorf("output %v, error %v, %d requests to the other host", output, err, reached)
			}
		})
	}

	// And no address the server may not call is called because an answer names it.
	policy := localPolicy()
	policy.AllowedHosts = []string{"127.0.0.1"}
	ir := httpNode(map[string]any{"method": "GET", "url": server.URL, "pagination": nodes.HTTPPagesByNextURL, "nextPageUrl": expr("{{ $response.body.next }}")})
	before := len(other.addresses())
	if _, err := nodes.NewHTTPExecutor(policy).Execute(t.Context(), ir, nil, engine.Request{}); err == nil || len(other.addresses()) != before {
		t.Errorf("error = %v, want the host refused", err)
	}
}

// $request has no credential in it.
func TestHTTPPagesDoNotShowACredential(t *testing.T) {
	t.Parallel()
	server := servePages(t, func(w http.ResponseWriter, _ *http.Request, number int) { _, _ = fmt.Fprintf(w, `[{"id":%d}]`, number) })
	ir := httpNode(byPage(server.URL, map[string]any{"maxPages": 2.0, "pageParameters": pageRow("header", "X-Page", expr("{{ JSON.stringify($request) }}"))}))
	ir.Credentials = map[string]string{"httpHeaderAuth": "c"}
	_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(t.Context(), ir, nil, engine.Request{Credentials: &stubCredentials{credential: engine.Credential{
		ID: "c", Name: "Key", Type: "httpHeaderAuth", Fields: map[string]string{"name": "Authorization", "value": "secret"},
	}}})
	if err != nil || len(server.sent) != 2 || !strings.Contains(server.sent[1].header, server.URL) || strings.Contains(server.sent[1].header, "secret") {
		t.Errorf("sent %+v, error %v", server.sent, err)
	}
}

func TestHTTPPagesPauseAndEndWithTheRun(t *testing.T) {
	t.Parallel()
	endless := func(w http.ResponseWriter, _ *http.Request, number int) { _, _ = fmt.Fprintf(w, `[{"id":%d}]`, number) }
	server := servePages(t, endless)
	if _, err := runPages(t, byPage(server.URL, map[string]any{"maxPages": 3.0, "pageIntervalMs": 40.0}), engine.Request{}); err != nil {
		t.Fatal(err)
	}
	for index := 1; index < len(server.sent); index++ {
		if apart := server.sent[index].at.Sub(server.sent[index-1].at); apart < 35*time.Millisecond {
			t.Errorf("request %d came %v after the one before", index+1, apart)
		}
	}

	server = servePages(t, endless)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(ctx, httpNode(byPage(server.URL, map[string]any{"pageIntervalMs": 60000.0})), nil, engine.Request{})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 5*time.Second || len(server.addresses()) != 1 {
		t.Errorf("error = %v after %v and %d requests", err, time.Since(started), len(server.addresses()))
	}
}

func TestHTTPRequestsPauseBetweenBatches(t *testing.T) {
	t.Parallel()
	ok := func(w http.ResponseWriter, _ *http.Request, _ int) { _, _ = io.WriteString(w, `{}`) }
	items := make([]workflow.Item, 5)
	for index := range items {
		items[index] = workflow.Item{JSON: map[string]any{}}
	}
	server := servePages(t, ok)
	if _, err := runPages(t, map[string]any{"method": "GET", "url": server.URL, "batchSize": 2.0, "batchIntervalMs": 60.0}, engine.Request{}, items...); err != nil {
		t.Fatal(err)
	}
	for index := 1; index < len(server.sent); index++ {
		apart := server.sent[index].at.Sub(server.sent[index-1].at)
		if index%2 == 0 && apart < 55*time.Millisecond {
			t.Errorf("request %d came %v after the one before", index+1, apart)
		}
	}

	// Each item in a call of its own, as the engine does for a step that goes on
	// after an error: the pause comes before the third.
	for offset, pauses := range map[int]bool{0: false, 1: false, 2: true, 3: false} {
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(ctx, httpNode(map[string]any{"method": "GET", "url": server.URL, "batchSize": 2.0, "batchIntervalMs": 60000.0}),
			workflow.NodeInput{"main": items[:1]}, engine.Request{ItemOffset: offset})
		cancel()
		if errors.Is(err, context.DeadlineExceeded) != pauses {
			t.Errorf("item %d: error = %v, want a pause %v", offset, err, pauses)
		}
	}
}

func TestHTTPPagesOfTextAndFiles(t *testing.T) {
	t.Parallel()
	files := func(empty bool) func(w http.ResponseWriter, _ *http.Request, number int) {
		return func(w http.ResponseWriter, _ *http.Request, number int) {
			w.Header().Set("Content-Type", "application/pdf")
			if number < 3 || !empty {
				w.Header().Set("X-Next", "/file?n="+strconv.Itoa(number+1))
				_, _ = fmt.Fprintf(w, "%%PDF-1.4 %d", number)
			}
		}
	}
	binaries := binaryStore(t)
	input := workflow.Item{JSON: map[string]any{"order": "A1"}}

	server := servePages(t, files(true))
	items, err := runPages(t, byPage(server.URL, map[string]any{"responseFormat": "file"}), engine.Request{Binaries: binaries}, input)
	if err != nil || len(items) != 2 || items[1].JSON["order"] != "A1" || items[0].Binary["data"].ID == items[1].Binary["data"].ID || items[1].Binary["data"].Size != 10 {
		t.Errorf("items = %+v, error %v, want a file for each page", items, err)
	}

	server = servePages(t, files(false))
	items, err = runPages(t, map[string]any{"method": "GET", "url": server.URL, "pagination": nodes.HTTPPagesByNextURL, "nextPageUrl": expr("{{ $response.headers['x-next'] }}"),
		"maxPages": 3.0}, engine.Request{Binaries: binaries}, input)
	if err != nil || len(items) != 3 {
		t.Errorf("items = %+v, error %v", items, err)
	}

	server = servePages(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = io.WriteString(w, "%PDF-1.4")
	})
	if _, err = runPages(t, byPage(server.URL, map[string]any{"responseFormat": "file"}), engine.Request{Binaries: binaries}); err == nil || !strings.Contains(err.Error(), "the same answer came") {
		t.Errorf("error = %v, want the same file noticed", err)
	}

	server = servePages(t, func(w http.ResponseWriter, _ *http.Request, number int) {
		w.Header().Set("Content-Type", "text/plain")
		if number < 3 {
			_, _ = fmt.Fprintf(w, "line %d", number)
		}
	})
	if items, err = runPages(t, byPage(server.URL, map[string]any{"responseFormat": "text"}), engine.Request{}); err != nil || itemsAsJSON(items) != `[{"data":"line 1"},{"data":"line 2"}]` {
		t.Errorf("items = %s, error %v", itemsAsJSON(items), err)
	}
}

func TestHTTPPagesCompilerValidation(t *testing.T) {
	t.Parallel()
	definition := httpNode(nil).Definition
	for name, test := range map[string]struct {
		more  map[string]any
		fails string
	}{
		"off, with settings left":  {map[string]any{"pagination": "off", "nextPageUrl": "x", "pagesDoneWhen": "statusCodes"}, ""},
		"unknown":                  {map[string]any{"pagination": "later"}, "not supported"},
		"no parameter":             {map[string]any{"pageParameters": nil}, "pageParameters is required"},
		"no name":                  {map[string]any{"pageParameters": pageRow("query", " ", "1")}, "has no name"},
		"computed name":            {map[string]any{"pageParameters": map[string]any{"parameters": []any{map[string]any{"name": expr("{{ $json.k }}"), "value": "1"}}}}, "must be fixed text"},
		"unknown place":            {map[string]any{"pageParameters": pageRow("cookie", "x", "1")}, `"cookie"`},
		"a raw body":               {map[string]any{"pageParameters": pageRow("body", "x", "1"), "sendBody": true, "bodyType": "raw"}, "type raw"},
		"a fixed address":          {map[string]any{"pagination": "nextUrl", "nextPageUrl": "https://x.example/2"}, "has to be an expression"},
		"no address":               {map[string]any{"pagination": "nextUrl"}, "nextPageUrl is required"},
		"a fixed end":              {map[string]any{"pagesDoneWhen": "expression", "pagesDoneExpression": "$response.body.done"}, "has to be an expression"},
		"codes that are none":      {map[string]any{"pagesDoneWhen": "statusCodes", "pagesDoneStatusCodes": "404;410"}, `"404;410"`},
		"no codes":                 {map[string]any{"pagesDoneWhen": "statusCodes"}, "pagesDoneStatusCodes is required"},
		"an unknown end":           {map[string]any{"pagesDoneWhen": "never"}, `"never" is not supported`},
		"codes from an expression": {map[string]any{"pagesDoneWhen": "statusCodes", "pagesDoneStatusCodes": expr("{{ $json.codes }}")}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := definition.Validate(workflow.Node{Parameters: byPage("https://x.example", test.more)})
			if test.fails == "" && err != nil || test.fails != "" && (err == nil || !strings.Contains(err.Error(), test.fails)) {
				t.Errorf("Validate() error = %v, want %q", err, test.fails)
			}
		})
	}
}

// An agent's tool has the pages and none of the batches, of which a call has one item.
func TestHTTPToolHasPagesAndNoBatches(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	has := map[string]bool{}
	tool, _ := registry.Get(nodes.HTTPToolNodeType, workflow.V(1))
	for _, declared := range tool.Parameters {
		has[declared.Key] = true
	}
	if !has["pagination"] || !has["maxPages"] || has["batchSize"] || has["batchIntervalMs"] {
		t.Errorf("parameters = %v", has)
	}
}

// The model reads every page, and its value goes into each request.
func TestHTTPToolGetsEveryPage(t *testing.T) {
	t.Parallel()
	server := servePages(t, lists("[]"))
	tool := httpProbe(server.URL+"/rows", nil)
	tool["parameters"] = byPage(server.URL+"/rows", map[string]any{"pageParameters": map[string]any{"parameters": []any{
		map[string]any{"type": "query", "name": "page", "value": expr("{{ $pageCount + 1 }}")},
		map[string]any{"type": "query", "name": "q", "value": expr("{{ $fromAI('q', 'what to look for') }}")},
	}}})
	outcome := probeTool(t, tool, map[string]any{"q": "{{ $execution.id }}"}, nil)
	if outcome.failed || !strings.Contains(fmt.Sprint(outcome.result), "3") {
		t.Errorf("outcome = %+v, want the rows of both pages", outcome)
	}
	if got := server.addresses(); len(got) != 3 || got[2] != "/rows?page=3&q=%7B%7B+%24execution.id+%7D%7D" {
		t.Errorf("requests = %v", got)
	}
}

// An answer with an error or a redirect is no last page, whether or not it has a body.
func TestHTTPPagesDoNotEndQuietlyOnAnErrorOrARedirect(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		status  int
		body    string
		bad     int // the number of the request that gets it
		more    map[string]any
		want    string
		fails   string
		binary  bool
		answers int
	}{
		"an error without a body":       {status: 503, bad: 2, more: map[string]any{"neverError": true}, want: `[{"id":1},{}]`},
		"an error with an empty body":   {status: 429, body: "{}", bad: 2, more: map[string]any{"neverError": true}, want: `[{"id":1},{}]`},
		"an error with an empty list":   {status: 500, body: "[]", bad: 2, more: map[string]any{"neverError": true}, want: `[{"id":1},{}]`},
		"an error in a file":            {status: 500, bad: 2, more: map[string]any{"neverError": true, "responseFormat": "file"}, binary: true, answers: 2},
		"an error that fails":           {status: 503, bad: 2, fails: "status 503"},
		"a code that ends the pages":    {status: 404, bad: 2, more: map[string]any{"pagesDoneWhen": "statusCodes", "pagesDoneStatusCodes": "404"}, want: `[{"id":1}]`},
		"an empty page":                 {status: 204, bad: 2, want: `[{"id":1}]`},
		"a redirect":                    {status: 302, bad: 2, fails: `page 2 was answered with status 302, and not with a list: turn on "Follow redirects"`},
		"a redirect of the first":       {status: 302, bad: 1, fails: "page 1 was answered with status 302"},
		"a redirect for a file":         {status: 302, bad: 2, more: map[string]any{"responseFormat": "file"}, binary: true, fails: "page 2 was answered with status 302"},
		"a redirect with a body":        {status: 302, body: `{"moved":true}`, bad: 2, fails: "page 2 was answered with status 302"},
		"a redirect that never fails":   {status: 302, bad: 2, more: map[string]any{"neverError": true}, want: `[{"id":1},{}]`},
		"a redirect that leads to none": {status: 304, bad: 2, more: map[string]any{"followRedirects": true}, fails: "page 2 was answered with status 304, which leads to no page"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := servePages(t, func(w http.ResponseWriter, _ *http.Request, number int) {
				if number >= test.bad {
					w.WriteHeader(test.status)
					_, _ = io.WriteString(w, test.body)
					return
				}
				_, _ = fmt.Fprintf(w, `[{"id":%d}]`, number)
			})
			request := engine.Request{}
			if test.binary {
				request.Binaries = binaryStore(t)
			}
			items, err := runPages(t, byPage(server.URL, test.more), request)
			if test.fails != "" {
				if err == nil || !strings.Contains(err.Error(), test.fails) {
					t.Errorf("items = %s, error %v, want %q", itemsAsJSON(items), err, test.fails)
				}
			} else if err != nil || test.want != "" && itemsAsJSON(items) != test.want || test.answers > 0 && len(items) != test.answers {
				t.Errorf("items = %s, error %v, want %s", itemsAsJSON(items), err, test.want)
			}
			if got := len(server.addresses()); got != test.bad {
				t.Errorf("%d requests, want %d", got, test.bad)
			}
		})
	}

	// With the whole answer asked for, it shows what it was, also as the only one.
	for status, more := range map[int]map[string]any{503: {"neverError": true, "fullResponse": true}, 302: {"fullResponse": true}} {
		server := servePages(t, func(w http.ResponseWriter, _ *http.Request, _ int) { w.WriteHeader(status) })
		items, err := runPages(t, byPage(server.URL, more), engine.Request{})
		if err != nil || len(items) != 1 || items[0].JSON["statusCode"] != float64(status) {
			t.Errorf("items = %s, error %v, want the answer %d", itemsAsJSON(items), err, status)
		}
	}
}

// nextAt is a step that gets the next page from $response.body.next.
func nextAt(address string, more map[string]any) map[string]any {
	parameters := map[string]any{"method": "GET", "url": address, "pagination": nodes.HTTPPagesByNextURL, "nextPageUrl": expr("{{ $response.body.next }}")}
	for key, value := range more {
		parameters[key] = value
	}
	return parameters
}

// What was typed for the service of the first page does not go to another one that an
// answer names.
func TestHTTPPagesKeepWhatWasTypedAtItsHost(t *testing.T) {
	t.Parallel()
	typed := map[string]string{"Authorization": "a", "Cookie": "c=1", "Proxy-Authorization": "p", "X-Api-Key": "x", "X-Anything": "y"}
	headers := map[string]any{"accept-language": "id"}
	for name, value := range typed {
		headers[name] = value
	}
	query := map[string]any{"sendQuery": true, "queryParameters": map[string]any{"key": "k", "limit": "2"}}
	body := map[string]any{"method": "POST", "sendBody": true, "bodyFields": map[string]any{"key": "k"}}
	for name, test := range map[string]struct {
		host, path string
		more       map[string]any
		kept       bool
		fails      string
	}{
		"headers, same host":             {"127.0.0.1", "/2", map[string]any{"sendHeaders": true, "headers": headers}, true, ""},
		"headers":                        {"localhost", "/2", map[string]any{"sendHeaders": true, "headers": headers}, false, ""},
		"query, same host":               {"127.0.0.1", "/2", query, true, ""},
		"query":                          {"localhost", "/2?limit=5", query, false, "the next page is at localhost, and the query parameters of this step may go only to 127.0.0.1, where the first one was. If they are meant for it, add them to the address in the expression: key"},
		"query that the address repeats": {"localhost", "/2?limit=5&key=z", query, false, ""},
		"body, same host":                {"127.0.0.1", "/2", body, true, ""},
		"body":                           {"localhost", "/2", body, false, "the next page is at localhost, and the body of this step may go only to 127.0.0.1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got http.Header
			other := servePages(t, func(w http.ResponseWriter, r *http.Request, _ int) {
				got = r.Header.Clone()
				_, _ = io.WriteString(w, `{"id":2}`)
			})
			next := strings.Replace(other.URL, "127.0.0.1", test.host, 1) + test.path
			// Another port, which a redirect does not mind either.
			server := servePages(t, func(w http.ResponseWriter, _ *http.Request, _ int) { _, _ = fmt.Fprintf(w, `{"id":1,"next":%q}`, next) })
			items, err := runPages(t, nextAt(server.URL, test.more), engine.Request{})
			if test.fails != "" {
				if err == nil || !strings.Contains(err.Error(), test.fails) || len(other.addresses()) != 0 {
					t.Errorf("error = %v after %v, want %q and no request", err, other.addresses(), test.fails)
				}
				return
			}
			if err != nil || len(items) != 2 {
				t.Fatalf("items = %s, error %v", itemsAsJSON(items), err)
			}
			if test.more["sendHeaders"] == nil {
				return
			}
			if got.Get("Accept-Language") != "id" {
				t.Errorf("Accept-Language = %q, want it with every page", got.Get("Accept-Language"))
			}
			for name, value := range typed {
				if want := map[bool]string{true: value}[test.kept]; got.Get(name) != want {
					t.Errorf("%s = %q, want %q", name, got.Get(name), want)
				}
			}
		})
	}
}

// The same host at http is not where what was typed for https goes.
func TestHTTPPagesDoNotStepDownWithWhatWasTyped(t *testing.T) {
	t.Parallel()
	secure, _ := url.Parse("https://api.example/rows")
	for address, want := range map[string]bool{
		"http://api.example/rows": false, "https://api.example:8443/rows": true, "https://API.example./rows": true, "https://cdn.api.example/rows": false,
	} {
		next, _ := url.Parse(address)
		if got := safehttp.SameService(secure, next); got != want {
			t.Errorf("SameService(%s) = %v, want %v", address, got, want)
		}
	}
}

// The user name and password in the step's own address go with each page at the same
// scheme, host and port.
func TestHTTPPagesKeepTheUserOfTheAddress(t *testing.T) {
	t.Parallel()
	other := servePages(t, func(w http.ResponseWriter, _ *http.Request, _ int) { _, _ = io.WriteString(w, `{"id":3}`) })
	server := servePages(t, func(w http.ResponseWriter, _ *http.Request, number int) {
		_, _ = fmt.Fprintf(w, `{"id":%d,"next":%q}`, number, []string{"/2", other.URL}[number-1])
	})
	items, err := runPages(t, nextAt(strings.Replace(server.URL, "://", "://me:secret@", 1), nil), engine.Request{})
	if err != nil || len(items) != 3 {
		t.Fatalf("items = %s, error %v", itemsAsJSON(items), err)
	}
	if first := server.sent[0].authorization; first == "" || server.sent[1].authorization != first || other.sent[0].authorization != "" {
		t.Errorf("authorization = %q, %q and %q at the other port, want it with the first two", first, server.sent[1].authorization, other.sent[0].authorization)
	}
}

// Some services write a raw semicolon into a cursor. It reaches them as they wrote it.
func TestHTTPRequestKeepsASemicolonInTheQuery(t *testing.T) {
	t.Parallel()
	server := servePages(t, func(w http.ResponseWriter, _ *http.Request, number int) {
		if number == 1 {
			_, _ = io.WriteString(w, `{"id":1,"next":"/rows?cursor=x;y&limit=9;9"}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":2}`)
	})
	query := map[string]any{"sendQuery": true, "queryParameters": map[string]any{"limit": "5", "q": "a b"}}
	if items, err := runPages(t, nextAt(server.URL+"/rows?at=1;2&limit=3;4&z=1", query), engine.Request{}); err != nil || len(items) != 2 {
		t.Fatalf("items = %s, error %v", itemsAsJSON(items), err)
	}
	want := []string{"/rows?limit=5&q=a+b&z=1&at=1;2", "/rows?q=a+b&cursor=x;y&limit=9;9"}
	if got := server.addresses(); !reflect.DeepEqual(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}

	// Also beside a key that a credential puts into the query.
	ir := httpNode(map[string]any{"method": "GET", "url": server.URL + "/rows?at=1;2"})
	ir.Credentials = map[string]string{"httpQueryAuth": "c"}
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(t.Context(), ir, nil, engine.Request{Credentials: &stubCredentials{credential: engine.Credential{
		ID: "c", Name: "Key", Type: "httpQueryAuth", Fields: map[string]string{"name": "key", "value": "k"},
	}}}); err != nil {
		t.Fatal(err)
	}
	if got := server.addresses()[2]; got != "/rows?key=k&at=1;2" {
		t.Errorf("request = %s, want the semicolon and the key", got)
	}
}

func TestHTTPPagesReadTheEndAndTheMostAsMeant(t *testing.T) {
	t.Parallel()
	ends := func(next string) func(w http.ResponseWriter, _ *http.Request, _ int) {
		return func(w http.ResponseWriter, _ *http.Request, _ int) { _, _ = fmt.Fprintf(w, `{"id":1%s}`, next) }
	}
	for name, next := range map[string]string{"false": `,"next":false`, "0": `,"next":0`, "null": `,"next":null`, "no text": `,"next":""`, "none": ""} {
		server := servePages(t, ends(next))
		if items, err := runPages(t, nextAt(server.URL, nil), engine.Request{}); err != nil || len(items) != 1 {
			t.Errorf("next is %s: items = %s, error %v, want one page", name, itemsAsJSON(items), err)
		}
	}
	for next, fails := range map[string]string{`,"next":7`: `is "7", and not text`, `,"next":true`: `is "true", and not text`} {
		if _, err := runPages(t, nextAt(servePages(t, ends(next)).URL, nil), engine.Request{}); err == nil || !strings.Contains(err.Error(), fails) {
			t.Errorf("%s: error = %v, want %q", next, err, fails)
		}
	}

	rows := func(w http.ResponseWriter, _ *http.Request, number int) { _, _ = fmt.Fprintf(w, `[{"id":%d}]`, number) }
	for name, test := range map[string]struct {
		more  map[string]any
		want  int // requests
		fails string
	}{
		"half a page":                   {map[string]any{"maxPages": 0.5}, 1, ""},
		"two and a half":                {map[string]any{"maxPages": "2.5"}, 3, ""},
		"a word":                        {map[string]any{"maxPages": "ten"}, 0, `"Maximum pages" must be a number`},
		"a pause that is a word":        {map[string]any{"pageIntervalMs": "soon"}, 0, `"Pause between pages (ms)" must be a number`},
		"a number of the first answer":  {map[string]any{"maxPages": expr("{{ $response.body[0].id + 1 }}"), "pagesDoneWhen": "expression", "pagesDoneExpression": expr("{{ $pageCount === 2 }}")}, 2, ""},
		"an end that is no number":      {map[string]any{"maxPages": 3.0, "pagesDoneWhen": "expression", "pagesDoneExpression": expr("{{ parseInt('none') }}")}, 3, ""},
		"an end that is another number": {map[string]any{"maxPages": 3.0, "pagesDoneWhen": "expression", "pagesDoneExpression": expr("{{ $response.body.length }}")}, 1, ""},
	} {
		server := servePages(t, rows)
		_, err := runPages(t, byPage(server.URL, test.more), engine.Request{})
		if got := len(server.addresses()); got != test.want || (err == nil) != (test.fails == "") || err != nil && !strings.Contains(err.Error(), test.fails) {
			t.Errorf("%s: %d requests, error %v, want %d and %q", name, got, err, test.want, test.fails)
		}
	}
}
