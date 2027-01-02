//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/nodes"
)

// stagingSide is one side of a workflow's API as its callers see it.
type stagingSide struct {
	base, key string
	port      int
}

type stagedAnswer struct {
	status                 int
	Revision, Token, Child string
	// Shop is the variable both the workflow and the one it calls read.
	Shop string
	Test bool
	// replayed says that the answer is an earlier request's.
	replayed bool
	Count    int
	raw      string
}

func (side stagingSide) call(t *testing.T, path, key string, idempotencyKey ...string) stagedAnswer {
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d%s%s", side.port, side.base, path), nil)
	if err != nil {
		t.Error(err)
		return stagedAnswer{}
	}
	if key != "" {
		request.Header.Set("X-API-Key", key)
	}
	for _, value := range idempotencyKey {
		request.Header.Set("Idempotency-Key", value)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return stagedAnswer{raw: err.Error()}
	}
	defer func() { _ = response.Body.Close() }()
	raw, _ := io.ReadAll(response.Body)
	answer := stagedAnswer{status: response.StatusCode, raw: string(raw), replayed: response.Header.Get("Idempotent-Replayed") == "true"}
	_ = json.Unmarshal(raw, &answer)
	return answer
}

type stagingAnswer struct {
	Active, Stageable            bool
	Staged, Production, Previous *struct {
		ID       string
		Revision int
	}
	Latest struct {
		ID       string
		Revision int
	}
	BaseURL string
	Needs   []struct{ Kind, ID, Name, Using string }
	Notices []struct{ Message string }
}

func (answer stagingAnswer) String() string {
	number := func(version *struct {
		ID       string
		Revision int
	}) int {
		if version == nil {
			return 0
		}
		return version.Revision
	}
	return fmt.Sprintf("staged %d production %d previous %d latest %d", number(answer.Staged), number(answer.Production), number(answer.Previous), answer.Latest.Revision)
}

// stagedOrders is a workflow that uses one of everything staging keeps apart: a
// credential, a data table, static data and an endpoint key, and has a trigger
// that staging leaves alone.
func stagedOrders(revision, upstream, credential, table, child string) map[string]any {
	node := func(id, kind string, parameters map[string]any) map[string]any {
		return map[string]any{"id": id, "name": id, "type": kind, "typeVersion": 1, "position": map[string]any{"x": 0, "y": 0}, "parameters": parameters}
	}
	ask := node("ask", "kilasflow.httpRequest", map[string]any{"method": "GET", "url": upstream, "authentication": "genericCredentialType", "genericAuthType": "httpHeaderAuth"})
	ask["credentials"] = map[string]any{"httpHeaderAuth": credential}
	insert := map[string]any{"resource": "row", "operation": "insert", "dataTableId": map[string]any{"__rl": true, "mode": "id", "value": table}, "columns": map[string]any{"mappingMode": "autoMapInputData"}}
	documentNodes := []any{
		node("in", "kilasflow.apiEndpoint", map[string]any{"method": "POST", "version": "v1", "path": "/orders", "authentication": "apiKey", "responseMode": "responseNode"}),
		ask,
		node("save", nodes.DatastoreNodeType, insert),
		node("call", nodes.ExecuteWorkflowNodeType, map[string]any{"workflowId": map[string]any{"__rl": true, "mode": "id", "value": child}}),
		node("count", nodes.JSCodeNodeType, map[string]any{"jsCode": `const kept = $getWorkflowStaticData('global'); kept.n = (kept.n || 0) + 1; return [{json: {token: $('ask').first().json.token, child: $input.first().json.child, shop: $input.first().json.shop, n: kept.n}}]`}),
		node("out", "kilasflow.respondToWebhook", map[string]any{"respondWith": "json", "responseBody": map[string]any{
			"mode": "expression", "value": `{"revision":"` + revision + `","token":"{{ $json.token }}","child":"{{ $json.child }}","shop":"{{ $vars.SHOP }} {{ $json.shop }}","test":{{ $execution.test }},"count":{{ $json.n }}}`,
		}}),
		node("hook", "kilasflow.webhook", map[string]any{"path": "orders-hook", "httpMethod": "POST"}),
		node("hooked", nodes.DatastoreNodeType, maps.Clone(insert)),
	}
	connections := []any{}
	for _, pair := range [][2]string{{"in", "ask"}, {"ask", "save"}, {"save", "call"}, {"call", "count"}, {"count", "out"}, {"hook", "hooked"}} {
		connections = append(connections, map[string]any{"id": pair[0] + pair[1], "kind": "main",
			"source": map[string]any{"nodeId": pair[0], "port": "main"}, "target": map[string]any{"nodeId": pair[1], "port": "main"}})
	}
	return map[string]any{"schemaVersion": 1, "name": "Orders", "settings": map[string]any{}, "nodes": documentNodes, "connections": connections}
}

// Staging and production of one workflow in the real server, on each database:
// what each answers and with what, calls to both at once, promoting, going back,
// and a server that is killed while it promotes.
func TestStagingInTheRealServer(t *testing.T) {
	if testing.Short() {
		t.Skip("boots the server")
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"token": r.Header.Get("X-Shop-Token")})
	}))
	defer upstream.Close()
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) { stagingInTheRealServer(t, driver, upstream.URL) })
	}
}

func stagingInTheRealServer(t *testing.T, driver, upstream string) {
	_, where := commandsDatabase(t, driver)
	d := &agentDeployment{t: t, binary: os.Args[0], dir: t.TempDir(), port: freeAgentPort(t)}
	boot := func() *agentProcess {
		process := d.start("server", append([]string{
			"KILASFLOW_TEST_BOOT_HELPER=1", "KILASFLOW_LOG_LEVEL=warn", "KILASFLOW_AUTH_ENABLED=false", "KILASFLOW_RATELIMIT_WEBHOOK_PER_MINUTE=100000",
			"KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS=" + strings.TrimPrefix(upstream, "http://"),
		}, where...), "-test.run=^TestBootHelperProcess$")
		d.eventually("the server is ready", process, func() bool { return d.call(http.MethodGet, "/ready", nil, nil) == http.StatusOK })
		return process
	}
	server := boot()
	owner := workspace{d: d}
	must := func(want int, method, path string, body, into any) string {
		t.Helper()
		code, answer := owner.call(method, path, body, into)
		if code != want {
			t.Fatalf("%s %s = %d, want %d: %s\n%s", method, path, code, want, answer, server.log)
		}
		return answer
	}
	create := func(path string, body map[string]any) string {
		t.Helper()
		var made struct{ ID string }
		must(http.StatusCreated, http.MethodPost, path, body, &made)
		return made.ID
	}
	table := func(name string) string {
		return create("/datastores", map[string]any{"name": name, "columns": []any{map[string]any{"name": "token", "type": "string"}}})
	}
	credential := func(name, token string) string {
		return create("/credentials", map[string]any{"name": name, "type": "httpHeaderAuth", "fields": map[string]any{"name": "X-Shop-Token", "value": token}})
	}
	rows := func(tableID string) map[string]int {
		t.Helper()
		var page struct{ Items []map[string]any }
		must(http.StatusOK, http.MethodGet, "/datastores/"+tableID+"/rows?limit=250", nil, &page)
		found := map[string]int{}
		for _, row := range page.Items {
			values, _ := row["values"].(map[string]any)
			if values == nil {
				values = row
			}
			found[fmt.Sprint(values["token"])]++
		}
		return found
	}
	key := func(environment string) string {
		var made struct{ Token string }
		must(http.StatusCreated, http.MethodPost, "/endpoint-keys", map[string]any{"name": environment, "environment": environment}, &made)
		return made.Token
	}

	child := func(name string) string {
		id := create("/workflows", map[string]any{"schemaVersion": 1, "name": name, "settings": map[string]any{}, "nodes": []any{
			map[string]any{"id": "called", "name": "called", "type": "kilasflow.executeWorkflowTrigger", "typeVersion": 1, "position": map[string]any{"x": 0, "y": 0}, "parameters": map[string]any{}},
			map[string]any{"id": "say", "name": "say", "type": nodes.JSCodeNodeType, "typeVersion": 1, "position": map[string]any{"x": 1, "y": 0}, "parameters": map[string]any{"jsCode": "return [{json: {child: '" + name + "', shop: $vars.SHOP}}]"}},
		}, "connections": []any{map[string]any{"id": "c", "kind": "main", "source": map[string]any{"nodeId": "called", "port": "main"}, "target": map[string]any{"nodeId": "say", "port": "main"}}}})
		must(http.StatusOK, http.MethodPost, "/workflows/"+id+"/activate", nil, nil)
		return id
	}

	shop := create("/variables", map[string]any{"key": "SHOP", "value": "live"})
	liveChild, testChild := child("live"), child("sandbox")
	liveTable, testTable := table("Orders"), table("Orders test")
	liveToken, testToken := credential("Shop", "live"), credential("Shop test", "sandbox")
	id := create("/workflows", stagedOrders("one", upstream, liveToken, liveTable, liveChild))
	must(http.StatusOK, http.MethodPost, "/workflows/"+id+"/activate", nil, nil)
	var listing struct {
		BaseURL string
		Items   []struct{ URL, WorkflowID string }
	}
	must(http.StatusOK, http.MethodGet, "/endpoints", nil, &listing)
	production := stagingSide{base: listing.BaseURL, key: key("production"), port: d.port}

	// Nothing goes on staging with something of production's left open.
	sides := func() stagingAnswer {
		t.Helper()
		var answer stagingAnswer
		must(http.StatusOK, http.MethodGet, "/workflows/"+id+"/staging", nil, &answer)
		return answer
	}
	if got := sides(); got.Active || !got.Stageable || len(got.Needs) != 3 || got.BaseURL != "" || got.String() != "staged 0 production 1 previous 0 latest 1" {
		t.Errorf("before staging: %+v", got)
	}
	refusal := must(http.StatusUnprocessableEntity, http.MethodPut, "/workflows/"+id+"/staging", map[string]any{"credentials": map[string]any{liveToken: testToken}, "workflows": map[string]any{liveChild: testChild}}, nil)
	if !strings.Contains(refusal, "Orders") || !strings.Contains(refusal, "staging.missing") || strings.Contains(refusal, `"credentials`) {
		t.Errorf("the refusal does not name the data table alone: %s", refusal)
	}
	for _, move := range []string{"/staging/promote", "/rollback"} {
		must(http.StatusConflict, http.MethodPost, "/workflows/"+id+move, nil, nil)
	}

	// The id a staging side is stored under is nobody's to name.
	must(http.StatusUnprocessableEntity, http.MethodPut, "/workflows/"+id+"/staging", map[string]any{
		"credentials": map[string]any{liveToken: testToken}, "dataTables": map[string]any{liveTable: testTable}, "workflows": map[string]any{liveChild: testChild + "~staging"},
	}, nil)

	// Revision 2 goes on staging, revision 1 stays in production.
	edit := func(revision string) {
		t.Helper()
		document := stagedOrders(revision, upstream, liveToken, liveTable, liveChild)
		must(http.StatusOK, http.MethodPut, "/workflows/"+id, document, nil)
	}
	edit("two")
	var staged stagingAnswer
	must(http.StatusOK, http.MethodPut, "/workflows/"+id+"/staging", map[string]any{
		"credentials": map[string]any{liveToken: testToken}, "dataTables": map[string]any{liveTable: testTable},
		"workflows": map[string]any{liveChild: testChild},
	}, &staged)
	if len(staged.Notices) != 1 || !strings.Contains(staged.Notices[0].Message, "$vars.SHOP") {
		t.Errorf("a variable that staging reads as production does: %+v", staged.Notices)
	}
	must(http.StatusOK, http.MethodPut, "/variables/"+shop, map[string]any{"key": "SHOP", "value": "live", "stagingValue": "sandbox"}, nil)
	if !staged.Active || staged.String() != "staged 2 production 1 previous 0 latest 2" || !strings.HasPrefix(staged.BaseURL, "/endpoints/staging-") {
		t.Fatalf("after staging: %+v", staged)
	}
	stage := stagingSide{base: staged.BaseURL, key: key("staging"), port: d.port}
	check := func(when string, side stagingSide, revision, token string, test bool) {
		t.Helper()
		if got := side.call(t, "/v1/orders", side.key); got.status != http.StatusOK || got.Revision != revision || got.Token != token || got.Child != token || got.Shop != token+" "+token || got.Test != test {
			t.Errorf("%s: %s answered %d %s, want revision %s with %s", when, side.base, got.status, got.raw, revision, token)
		}
	}
	check("staged", production, "one", "live", false)
	check("staged", stage, "two", "sandbox", true)
	for _, wrong := range []struct {
		side stagingSide
		key  string
		want int
	}{{production, stage.key, 403}, {stage, production.key, 403}, {stage, "", 401}, {stage, "kfk1_0123456789ab_nobody", 401}} {
		if got := wrong.side.call(t, "/v1/orders", wrong.key); got.status != wrong.want {
			t.Errorf("%s with the wrong key = %d, want %d: %s", wrong.side.base, got.status, wrong.want, got.raw)
		}
	}
	// One idempotency key is another request on each side, and the same one again
	// on its own.
	for _, side := range []struct {
		stagingSide
		token string
	}{{production, "live"}, {stage, "sandbox"}} {
		first, again := side.call(t, "/v1/orders", side.key, "order-1"), side.call(t, "/v1/orders", side.key, "order-1")
		if first.Token != side.token || first.replayed || !again.replayed || again.raw != first.raw {
			t.Errorf("one key twice at %s: %s, then %s (replayed %v)", side.base, first.raw, again.raw, again.replayed)
		}
	}
	// Its list of endpoints, and production's, each have the one.
	for environment, base := range map[string]string{"production": production.base, "staging": stage.base} {
		must(http.StatusOK, http.MethodGet, "/endpoints?environment="+environment, nil, &listing)
		if listing.BaseURL != base || len(listing.Items) != 1 || listing.Items[0].URL != base+"/v1/orders" || listing.Items[0].WorkflowID != id {
			t.Errorf("the endpoints of %s: %+v", environment, listing)
		}
	}
	// The webhook answers for production alone, once.
	var hooks []struct{ URL string }
	must(http.StatusOK, http.MethodGet, "/workflows/"+id+"/webhooks", nil, &hooks)
	if len(hooks) != 2 {
		t.Errorf("the workflow's addresses: %+v", hooks)
	}
	// The id staging is stored under is nobody's business.
	for _, path := range []string{"", "/staging", "/versions", "/webhooks"} {
		must(http.StatusNotFound, http.MethodGet, "/workflows/"+id+"~staging"+path, nil, nil)
	}
	must(http.StatusNotFound, http.MethodPost, "/workflows/"+id+"%7Estaging/run", map[string]any{}, nil)
	if page := must(http.StatusOK, http.MethodGet, "/workflows", nil, nil); strings.Contains(page, "staging") || strings.Count(page, `"name":"Orders"`) != 1 {
		t.Errorf("the workflow list: %s", page)
	}

	// Both at once: each keeps to its own revision, credential, table and count.
	const calls = 30
	before := map[string]map[string]int{"live": rows(liveTable), "test": rows(testTable)}
	together := func(t *testing.T, liveRevision, testRevision string) {
		var group sync.WaitGroup
		for range calls {
			group.Go(func() { check("at once", production, liveRevision, "live", false) })
			group.Go(func() { check("at once", stage, testRevision, "sandbox", true) })
		}
		group.Wait()
	}
	together(t, "one", "two")
	live, test := rows(liveTable), rows(testTable)
	if len(live) != 1 || len(test) != 1 || live["live"] != before["live"]["live"]+calls || test["sandbox"] != before["test"]["sandbox"]+calls {
		t.Errorf("the tables after %d calls each: production %v, staging %v", calls, live, test)
	}
	// Static data is each side's own: staging's count has seen staging's runs only.
	if got := stage.call(t, "/v1/orders", stage.key); got.Count < 1 || got.Count > calls+3 {
		t.Errorf("staging counted %d runs, and had %d", got.Count, calls+3)
	}

	// Runs say which side they are from.
	type run struct{ ID, WorkflowID, WorkflowVersionID, Environment, Status string }
	runs := func(query string) []run {
		t.Helper()
		var page struct{ Items []run }
		must(http.StatusOK, http.MethodGet, "/executions?limit=100&workflowId="+id+query, nil, &page)
		return page.Items
	}
	// A caller has its answer before the end of the run is stored.
	d.eventually("the runs are stored", server, func() bool {
		all := runs("")
		return len(all) == 2*calls+5 && !slices.ContainsFunc(all, func(run run) bool { return run.Status == "running" })
	})
	onStaging := runs("&environment=staging")
	if len(onStaging) != calls+3 || len(runs("&environment=production")) != calls+2 ||
		slices.ContainsFunc(onStaging, func(run run) bool {
			return run.Environment != "staging" || run.WorkflowID != id || run.Status != "succeeded"
		}) {
		t.Errorf("the runs on staging: %+v", onStaging)
	}
	// So do the request log and its figures.
	logged := func(query string) int {
		t.Helper()
		var page struct {
			Items []struct{ ExecutionID, KeyPrefix string }
		}
		must(http.StatusOK, http.MethodGet, "/endpoints/requests?limit=100&pattern=/v1/orders"+query, nil, &page)
		return len(page.Items)
	}
	counted := func(query string) int {
		t.Helper()
		var stats struct {
			Items []struct {
				Pattern  string
				Requests int
			}
		}
		must(http.StatusOK, http.MethodGet, "/endpoints/stats?window=1h"+query, nil, &stats)
		total := 0
		for _, item := range stats.Items {
			if item.Pattern == "/v1/orders" {
				total += item.Requests
			}
		}
		return total
	}
	// The log is written behind the answers, a batch at a time. Each side had its
	// calls and the few requests before them.
	d.eventually("the requests are logged", server, func() bool {
		return logged("") == calls+4 && logged("&environment=staging") == calls+7
	})
	if live, test := logged(""), logged("&environment=staging"); live != counted("") || test != counted("&environment=staging") || live != logged("&environment=production") {
		t.Errorf("the request log: production %d and counted %d, staging %d and counted %d", live, counted(""), test, counted("&environment=staging"))
	}
	var version struct {
		Document struct {
			Nodes []struct{ Credentials map[string]string }
		}
	}
	must(http.StatusOK, http.MethodGet, "/workflows/"+id+"/versions/"+onStaging[0].WorkflowVersionID, nil, &version)
	if len(version.Document.Nodes) != 8 || version.Document.Nodes[1].Credentials["httpHeaderAuth"] != testToken {
		t.Errorf("the revision a staging run names: %+v", version)
	}
	// A retry stays on the side it was on.
	var retried run
	must(http.StatusCreated, http.MethodPost, "/executions/"+onStaging[0].ID+"/retry", nil, &retried)
	if retried.Environment != "staging" || retried.WorkflowID != id {
		t.Errorf("the retry of a staging run: %+v", retried)
	}
	d.eventually("the retry ends", server, func() bool {
		must(http.StatusOK, http.MethodGet, "/executions/"+retried.ID, nil, &retried)
		return retried.Status == "succeeded"
	})
	if got := rows(liveTable); got["live"] != live["live"] || len(got) != 1 {
		t.Errorf("the retry wrote to production's table: %v", got)
	}

	// Saving changes neither side. Promoting publishes what was tested, not what
	// was saved since.
	edit("three")
	check("after saving", production, "one", "live", false)
	check("after saving", stage, "two", "sandbox", true)
	must(http.StatusConflict, http.MethodPost, "/workflows/"+id+"/staging/promote", map[string]any{"versionId": sides().Latest.ID}, nil)
	must(http.StatusOK, http.MethodPost, "/workflows/"+id+"/staging/promote", map[string]any{"versionId": staged.Staged.ID}, nil)
	check("promoted", production, "two", "live", false)
	check("promoted", stage, "two", "sandbox", true)
	must(http.StatusOK, http.MethodPost, "/workflows/"+id+"/staging/promote", nil, nil)
	if got := sides(); got.String() != "staged 2 production 2 previous 1 latest 3" {
		t.Errorf("after promoting twice: %s", got)
	}

	// Staging again needs nothing said again.
	must(http.StatusOK, http.MethodPut, "/workflows/"+id+"/staging", map[string]any{}, nil)
	check("staged again", stage, "three", "sandbox", true)
	must(http.StatusOK, http.MethodPost, "/workflows/"+id+"/staging/promote", nil, nil)
	check("promoted again", production, "three", "live", false)

	// Going back goes one further each time, and never to what was left.
	must(http.StatusOK, http.MethodPost, "/workflows/"+id+"/rollback", nil, nil)
	check("back", production, "two", "live", false)
	must(http.StatusOK, http.MethodPost, "/workflows/"+id+"/rollback", nil, nil)
	check("back twice", production, "one", "live", false)
	check("back twice", stage, "three", "sandbox", true)
	must(http.StatusConflict, http.MethodPost, "/workflows/"+id+"/rollback", nil, nil)

	// An endpoint that runs without a record first remembers the variables of
	// each side apart.
	quick := create("/workflows", map[string]any{"schemaVersion": 1, "name": "Quick", "settings": map[string]any{}, "nodes": []any{
		map[string]any{"id": "in", "name": "in", "type": "kilasflow.apiEndpoint", "typeVersion": 1, "position": map[string]any{"x": 0, "y": 0}, "parameters": map[string]any{
			"method": "POST", "version": "v1", "path": "/shop", "authentication": "none", "responseMode": "responseNode", "options": map[string]any{"execution": "fast"}}},
		map[string]any{"id": "out", "name": "out", "type": "kilasflow.respondToWebhook", "typeVersion": 1, "position": map[string]any{"x": 1, "y": 0}, "parameters": map[string]any{
			"respondWith": "json", "responseBody": map[string]any{"mode": "expression", "value": `{"shop":"{{ $vars.SHOP }}"}`}}},
	}, "connections": []any{map[string]any{"id": "c", "kind": "main", "source": map[string]any{"nodeId": "in", "port": "main"}, "target": map[string]any{"nodeId": "out", "port": "main"}}}})
	must(http.StatusOK, http.MethodPost, "/workflows/"+quick+"/activate", nil, nil)
	must(http.StatusOK, http.MethodPut, "/workflows/"+quick+"/staging", map[string]any{}, nil)
	for range 3 {
		if live, test := production.call(t, "/v1/shop", ""), stage.call(t, "/v1/shop", ""); live.Shop != "live" || test.Shop != "sandbox" {
			t.Errorf("a fast endpoint reads %s in production and %s on staging", live.raw, test.raw)
		}
	}

	// A counterpart that cannot be one.
	basic := create("/credentials", map[string]any{"name": "Basic", "type": "httpBasicAuth", "fields": map[string]any{"user": "a", "password": "b"}})
	for field, choice := range map[string]map[string]any{
		"credentials": {liveToken: basic}, "dataTables": {liveTable: "ds_nowhere"}, "workflows": {"wf_x": ""}, "allow": nil,
	} {
		body := map[string]any{field: choice}
		want := http.StatusUnprocessableEntity
		switch field {
		case "workflows":
			want = http.StatusOK
		case "allow":
			body[field] = []string{"everything"}
		}
		must(want, http.MethodPut, "/workflows/"+id+"/staging", body, nil)
	}
	check("after the refusals", stage, "three", "sandbox", true)

	// The server is killed again and again while it promotes and goes back. What
	// production serves is always one whole revision: the one the workflow says.
	for round := range 4 {
		moving := make(chan struct{})
		go func() {
			defer close(moving)
			for {
				if code, _ := owner.call(http.MethodPost, "/workflows/"+id+"/staging/promote", nil, nil); code == 0 {
					return
				}
				if code, _ := owner.call(http.MethodPost, "/workflows/"+id+"/rollback", nil, nil); code == 0 {
					return
				}
			}
		}()
		time.Sleep(time.Duration(120+70*round) * time.Millisecond)
		_ = server.command.Process.Kill()
		<-server.exited
		<-moving
		server = boot()
		got := sides()
		name := map[int]string{1: "one", 2: "two", 3: "three"}[got.Production.Revision]
		check("after a kill, "+got.String(), production, name, "live", false)
		check("after a kill", stage, "three", "sandbox", true)
	}
	// Off staging, the address is nobody's. Production does not notice.
	must(http.StatusOK, http.MethodDelete, "/workflows/"+id+"/staging", nil, &staged)
	if got := stage.call(t, "/v1/orders", stage.key); got.status != http.StatusNotFound || staged.Active {
		t.Errorf("stopped: %d %s", got.status, got.raw)
	}
	if got := production.call(t, "/v1/orders", production.key); got.status != http.StatusOK {
		t.Errorf("production after staging stopped: %d %s", got.status, got.raw)
	}
	must(http.StatusConflict, http.MethodPost, "/workflows/"+id+"/staging/promote", nil, nil)
	must(http.StatusOK, http.MethodPut, "/workflows/"+id+"/staging", map[string]any{}, nil)
	check("staged after a stop", stage, "three", "sandbox", true)
	// A deleted workflow takes its staging side with it.
	must(http.StatusNoContent, http.MethodDelete, "/workflows/"+id, nil, nil)
	if got := stage.call(t, "/v1/orders", stage.key); got.status != http.StatusNotFound {
		t.Errorf("staging of a deleted workflow: %d %s", got.status, got.raw)
	}
	server.stop(t)
}
