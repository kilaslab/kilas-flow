package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Tenant is one seeded customer and everything the checks after the upgrade
// have to find again.
type Tenant struct {
	ID        string
	Client    *api
	Workflows map[string]string // seed name to workflow id
	Webhooks  map[string]string // seed name to /webhook/<route>
	Datastore string
	Notes     string // a second, small data table
	Cred      map[string]string

	WorkflowKey   string // an API key bound to the orders workflow
	EmbedToken    string
	UserEmail     string
	UserPassword  string
	SessionCookie string

	IdempotencyKey string
	IdempotentRun  string // the execution id the first call answered with
	ResumeURL      string // the wait that is resumed after the upgrade
	DecisionURL    string // the approval that is answered after the upgrade
}

// installation is a seeded deployment.
type installation struct {
	*Deployment
	Stub     *Stub
	Operator *api
	Tenants  []*Tenant
}

const embedOrigin = "https://host.example.com"

// wahaSecret signs what the seeded WAHA trigger receives.
const wahaSecret = "waha-hmac-secret"

// reach lets the workflows of a deployment call the stub and nothing else, and
// lets the seeded host page frame the editor.
func reach(deployment *Deployment, stub *Stub) {
	deployment.Settings["outbound"] = object{"allowed_hosts": []string{"127.0.0.1"}, "allowed_private_endpoints": []string{stub.Endpoint}}
	deployment.Settings["embed"] = object{"allowed_origins": []string{embedOrigin}}
}

// seedInstallation fills a running 0.1.0 server through its own API: the same
// calls a host makes, so every row is one that release wrote.
func seedInstallation(ctx context.Context, deployment *Deployment, stub *Stub, rows int) (*installation, error) {
	seeded := &installation{Deployment: deployment, Stub: stub, Operator: newAPI(deployment.BaseURL(), deployment.OperatorKey)}
	for _, id := range []string{"acme", "birch"} {
		tenant, err := seedTenant(ctx, seeded, id, rows)
		if err != nil {
			return nil, fmt.Errorf("seed %s: %w", id, err)
		}
		seeded.Tenants = append(seeded.Tenants, tenant)
	}
	return seeded, nil
}

func seedTenant(ctx context.Context, seeded *installation, id string, rows int) (*Tenant, error) {
	stub, operator := seeded.Stub, seeded.Operator
	if _, err := operator.call(ctx, http.MethodPost, "/tenants", object{"id": id, "name": strings.ToUpper(id)}); err != nil {
		return nil, err
	}
	// Notifications for every kind of event, to an endpoint that is down until
	// after the upgrade: what the old release queued, the new one delivers.
	settings := object{"notifications": object{
		"url":    stub.URL("/notify"),
		"events": []string{"execution.failed", "execution.completed", "workflow.activated", "workflow.deactivated"},
	}}
	if _, err := operator.call(ctx, http.MethodPatch, "/tenants/"+id, object{"settings": settings}); err != nil {
		return nil, err
	}
	key, err := operator.call(ctx, http.MethodPost, "/tenants/"+id+"/api-keys", object{"label": "host backend"})
	if err != nil {
		return nil, err
	}
	tenant := &Tenant{
		ID: id, Client: newAPI(seeded.BaseURL(), text(key, "token")),
		Workflows: map[string]string{}, Webhooks: map[string]string{}, Cred: map[string]string{},
		UserEmail: "ada@" + id + ".test", UserPassword: "ada-long-password-" + id,
	}
	steps := []struct {
		name string
		run  func(context.Context, *installation, *Tenant) error
	}{
		{"user", seedUser},
		{"credentials", seedCredentials},
		{"data tables", func(ctx context.Context, seeded *installation, tenant *Tenant) error {
			return seedDatastores(ctx, tenant, rows)
		}},
		{"variables", seedVariables},
		{"workflows", seedWorkflows},
		{"history", seedHistory},
		{"runs", seedRuns},
		{"access", seedAccess},
	}
	for _, step := range steps {
		if err := step.run(ctx, seeded, tenant); err != nil {
			return nil, fmt.Errorf("%s: %w", step.name, err)
		}
	}
	return tenant, nil
}

func seedUser(ctx context.Context, seeded *installation, tenant *Tenant) error {
	_, err := seeded.Operator.call(ctx, http.MethodPost, "/tenants/"+tenant.ID+"/users",
		object{"email": tenant.UserEmail, "name": "Ada", "password": tenant.UserPassword})
	return err
}

func seedCredentials(ctx context.Context, seeded *installation, tenant *Tenant) error {
	for name, body := range map[string]object{
		"header": {"name": "Billing API", "type": "httpHeaderAuth", "fields": object{"name": "X-Api-Key", "value": credentialSecret}},
		"basic":  {"name": "Basic café ✓", "type": "httpBasicAuth", "fields": object{"user": "owner", "password": credentialSecret}},
		"waha":   {"name": "WhatsApp", "type": "wahaApi", "fields": object{"baseUrl": seeded.Stub.URL("/waha"), "apiKey": credentialSecret}},
		"openai": {"name": "Model", "type": "openAiApi", "fields": object{"apiKey": "sk-not-a-real-key"}, "allowedDomains": []string{"api.openai.com"}},
	} {
		created, err := tenant.Client.call(ctx, http.MethodPost, "/credentials", body)
		if err != nil {
			return err
		}
		tenant.Cred[name] = text(created, "id")
	}
	return nil
}

func seedDatastores(ctx context.Context, tenant *Tenant, rows int) error {
	created, err := tenant.Client.call(ctx, http.MethodPost, "/datastores", object{"name": "Orders", "columns": []object{
		{"name": "email", "type": "string"}, {"name": "total", "type": "number"},
		{"name": "paid", "type": "boolean"}, {"name": "placed_at", "type": "date"},
	}})
	if err != nil {
		return err
	}
	tenant.Datastore = text(created, "id")
	var csv strings.Builder
	csv.WriteString("email,total,paid,placed_at\n")
	for index := range rows {
		// Commas, quotes, a line break and text outside ASCII: what a dump or
		// a type change would damage first.
		email := fmt.Sprintf("customer-%d@example.com", index)
		if index%50 == 0 {
			email = fmt.Sprintf(`"O""Brien, %d ünï 日本`+"\n"+`second line"`, index)
		}
		fmt.Fprintf(&csv, "%s,%d.%02d,%t,2026-%02d-%02dT08:30:00Z\n", email, index, index%100, index%2 == 0, index%12+1, index%28+1)
	}
	imported, err := tenant.Client.send(ctx, http.MethodPost, "/api/v1/datastores/"+tenant.Datastore+"/rows/import", []byte(csv.String()), "Content-Type", "text/csv")
	if err != nil {
		return err
	}
	if imported.Status/100 != 2 {
		return fmt.Errorf("import rows: %d %s", imported.Status, imported.text())
	}
	notes, err := tenant.Client.call(ctx, http.MethodPost, "/datastores", object{"name": "Notes", "columns": []object{
		{"name": "note", "type": "string"}, {"name": "position", "type": "number"},
	}})
	if err != nil {
		return err
	}
	tenant.Notes = text(notes, "id")
	for position, note := range []any{"first", "", nil, strings.Repeat("long ", 2000)} {
		if _, err := tenant.Client.call(ctx, http.MethodPost, "/datastores/"+tenant.Notes+"/rows", object{"values": object{"note": note, "position": position}}); err != nil {
			return err
		}
	}
	return nil
}

func seedVariables(ctx context.Context, _ *installation, tenant *Tenant) error {
	for key, value := range map[string]string{"REGION": "id-jkt", "GREETING": "halo " + tenant.ID} {
		if _, err := tenant.Client.call(ctx, http.MethodPost, "/variables", object{"key": key, "value": value}); err != nil {
			return err
		}
	}
	return nil
}

// seedWorkflows saves and activates one workflow per thing an upgrade could
// break in its own way.
func seedWorkflows(ctx context.Context, seeded *installation, tenant *Tenant) error {
	stub := seeded.Stub

	orders := webhookNode("orders", "POST", "responseNode")
	orders["parameters"].(object)["authentication"] = "headerAuth"
	withCredential(orders, "httpHeaderAuth", tenant.Cred["header"])
	charge := withCredential(node("charge", "kilasflow.httpRequest", object{"method": "GET", "url": stub.URL("/secret")}), "httpHeaderAuth", tenant.Cred["header"])
	respond := node("respond", "kilasflow.respondToWebhook", object{
		"respondWith": "json", "responseCode": 200,
		"responseBodyJSON": expr(`{ total: $('total').item.json.total, region: $vars.REGION, charged: $('charge').item.json.ok }`),
	})

	waha := withCredential(node("hook", "pack.wahaTrigger", object{
		"path": "whatsapp", "session": "default", "hmacSecret": wahaSecret, "autoRegister": true,
	}), "wahaApi", tenant.Cred["waha"])
	waha["typeVersion"] = 202502

	form := node("form", "kilasflow.formTrigger", object{
		"path": "signup", "formTitle": "Sign up " + tenant.ID, "responseMode": "immediate", "authentication": "none",
		"formFields": object{"values": []any{object{"fieldLabel": "Email", "fieldType": "email", "requiredField": true}}},
	})

	batch := document("Nightly batch", []object{
		node("manual", "kilasflow.manual", object{}),
		javascript("make", `return Array.from({length: 1200}, (_, i) => ({json: {i, text: 'row ' + i + ' ' + 'x'.repeat(80)}}));`),
		node("loop", "kilasflow.loop", object{"batchSize": 300}),
		javascript("work", `return items.map(item => ({json: {i: item.json.i, double: item.json.i * 2}}));`),
		javascript("sum", `return [{json: {count: items.length, sum: items.reduce((all, item) => all + item.json.double, 0)}}];`),
	}, []any{
		connect("manual", "main", "make"), connect("make", "main", "loop"),
		connect("loop", "loop", "work"), connect("work", "main", "loop"), connect("loop", "done", "sum"),
	})

	branch := document("Route by size", []object{
		webhookNode("route", "POST", "lastNode"),
		node("big", "kilasflow.if", object{"conditions": object{
			"combinator": "and", "options": object{"caseSensitive": true, "typeValidation": "strict"},
			"conditions": []any{object{"leftValue": expr("$json.body.size"), "rightValue": 10, "operator": object{"type": "number", "operation": "gt"}}},
		}}),
		set("yes", object{"route": "big"}),
		set("no", object{"route": "small"}),
	}, []any{connect("hook", "main", "big"), connect("big", "true", "yes"), connect("big", "false", "no")})

	documents := []struct {
		name     string
		document object
		active   bool
	}{
		{"child", chain("Child", node("start", "kilasflow.executeWorkflowTrigger", object{}), set("tag", object{"child": "done"})), true},
		{"errors", chain("Error handler", node("trigger", "kilasflow.errorTrigger", object{}), callStub("tell", stub, "error", "$json.execution.id", 0)), true},
		{"orders", chain("Orders", orders,
			javascript("total", `return items.map(item => ({json: {email: item.json.body.email, total: item.json.body.lines.reduce((sum, line) => sum + line.qty * line.price, 0)}}));`),
			charge, insertRow("store", tenant.Datastore, object{"email": expr("$('total').item.json.email"), "total": expr("$('total').item.json.total"), "paid": true}),
			respond), true},
		{"form", chain("Sign up form", form, callStub("tell", stub, "form", "$execution.id", 0)), true},
		{"schedule", chain("Every minute", node("clock", "kilasflow.schedule", object{"cron": "* * * * *"}), callStub("tell", stub, "schedule-"+tenant.ID, "$execution.id", 0)), true},
		{"slow", chain("Slow job", webhookNode("slow", "POST", "immediate"), callStub("before", stub, "slow", "$json.body.key", 1500), callStub("after", stub, "slow-done", "$('hook').item.json.body.key", 0)), true},
		{"reminder", chain("Reminder", webhookNode("reminder", "POST", "immediate"),
			much(1500), node("pause", "kilasflow.wait", object{"resume": "timeInterval", "amount": expr("$('hook').first().json.body.seconds"), "unit": "seconds"}),
			stillMuch("first", 1500, 40), node("again", "kilasflow.wait", object{"resume": "timeInterval", "amount": 2, "unit": "seconds"}), stillMuch("second", 1500, 1),
			callStub("tell", stub, "reminder", "$('hook').first().json.body.key", 0)), true},
		{"approval", chain("Approval", webhookNode("approval", "POST", "immediate"),
			much(1500), node("pause", "kilasflow.wait", object{"resume": "webhook"}), stillMuch("made", 1500, 0),
			callStub("tell", stub, "approval", "$('hook').first().json.body.key", 0)), true},
		// A person's decision, and one with a time limit, which 0.1.0 kept as a timer.
		{"decision", chain("Decision", webhookNode("decision", "POST", "immediate"),
			node("pause", "kilasflow.wait", object{"resume": "form"}),
			callStub("tell", stub, "decision", "$('hook').first().json.body.key + ':' + $json.approved", 0)), true},
		{"limited", chain("Decision with a limit", webhookNode("limited", "POST", "immediate"),
			node("pause", "kilasflow.wait", object{"resume": "form", "limitWaitTime": true, "limitType": "afterTimeInterval", "limitAmount": reminderWait, "limitUnit": "seconds"}),
			callStub("tell", stub, "limited", "$json.body.key", 0)), true},
		{"failing", chain("Always fails", webhookNode("failing", "POST", "immediate"), node("stop", "kilasflow.stopAndError", object{"errorMessage": expr("'no stock for ' + $json.body.sku")})), true},
		{"route", branch, true},
		{"events", chain("On order event", node("event", "kilasflow.hostEvent", object{"events": []string{"order.created"}}), callStub("tell", stub, "event", "$execution.id", 0)), true},
		{"whatsapp", document("WhatsApp", []object{waha, callStub("tell", stub, "waha", "$execution.id", 0)}, []any{connect("hook", "message", "tell")}), true},
		{"batch", batch, false},
		{"export", chain("Export CSV", node("manual", "kilasflow.manual", object{}),
			javascript("rows", `return [{json: {name: 'Ada', n: 1}}, {json: {name: 'Grace', n: 2}}];`),
			node("file", "kilasflow.convertToFile", object{"operation": "csv"})), false},
		{"chat", chain("Chat", node("chat", "kilasflow.chatTrigger", object{}), set("answer", object{"output": expr("'you said ' + $json.chatInput")})), false},
	}
	for _, entry := range documents {
		if entry.name == "failing" {
			entry.document["settings"] = object{"errorWorkflow": tenant.Workflows["errors"]}
		}
		if err := saveWorkflow(ctx, tenant, entry.name, entry.document, entry.active); err != nil {
			return err
		}
	}
	// Two that name another workflow, so they come after it.
	parent := chain("Parent", node("manual", "kilasflow.manual", object{}),
		node("call", "kilasflow.executeWorkflow", object{"workflowId": locator(tenant.Workflows["child"])}), set("end", object{"parent": "done"}))
	return saveWorkflow(ctx, tenant, "parent", parent, false)
}

func saveWorkflow(ctx context.Context, tenant *Tenant, name string, body object, active bool) error {
	created, err := tenant.Client.call(ctx, http.MethodPost, "/workflows", body)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	id := text(created, "id")
	tenant.Workflows[name] = id
	if !active {
		return nil
	}
	if _, err := tenant.Client.call(ctx, http.MethodPost, "/workflows/"+id+"/activate", nil); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	reply, err := tenant.Client.send(ctx, http.MethodGet, "/api/v1/workflows/"+id+"/webhooks", nil)
	if err != nil {
		return err
	}
	var routes []object
	if err := json.Unmarshal(reply.Body, &routes); err != nil {
		return fmt.Errorf("%s: read its webhooks: %w", name, err)
	}
	if len(routes) > 0 {
		tenant.Webhooks[name] = text(routes[0], "url")
	}
	return nil
}

// seedHistory gives one workflow several revisions, tags, pinned data and a
// published revision that is not the latest, and imports one from n8n.
func seedHistory(ctx context.Context, _ *installation, tenant *Tenant) error {
	draft := chain("Revisions", webhookNode("revisions", "GET", "lastNode"), set("answer", object{"revision": "one"}))
	draft["tags"] = []string{"billing", "Café"}
	if err := saveWorkflow(ctx, tenant, "revisions", draft, true); err != nil {
		return err
	}
	path := "/workflows/" + tenant.Workflows["revisions"]
	for _, revision := range []string{"two", "three"} {
		draft = chain("Revisions "+revision, webhookNode("revisions", "GET", "lastNode"), set("answer", object{"revision": revision}))
		draft["tags"] = []string{"billing", revision}
		draft["pinData"] = object{"hook": []object{{"json": object{"pinned": revision}}}}
		if _, err := tenant.Client.call(ctx, http.MethodPut, path, draft); err != nil {
			return err
		}
	}
	imported, err := tenant.Client.call(ctx, http.MethodPost, "/workflows/import", object{"name": "From n8n", "workflow": object{
		"name": "From n8n",
		"nodes": []object{
			{"id": "1", "name": "When clicking", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": []int{0, 0}, "parameters": object{}},
			{"id": "2", "name": "Edit Fields", "type": "n8n-nodes-base.set", "typeVersion": 3.4, "position": []int{220, 0}, "parameters": object{
				"assignments": object{"assignments": []object{{"id": "a", "name": "greeting", "type": "string", "value": "={{ 'hi ' + $now.year }}"}}}, "options": object{}}},
			{"id": "3", "name": "Unknown", "type": "n8n-nodes-base.somethingNobodyHas", "typeVersion": 1, "position": []int{440, 0}, "parameters": object{"keep": "me"}},
		},
		"connections": object{"When clicking": object{"main": [][]object{{{"node": "Edit Fields", "type": "main", "index": 0}}}}},
	}})
	if err != nil {
		return err
	}
	tenant.Workflows["imported"] = text(imported, "id")
	return nil
}

func deliver(ctx context.Context, tenant *Tenant, name string, body object, headers ...string) (answer, error) {
	reply, err := newAPI(tenant.Client.base, "").send(ctx, http.MethodPost, tenant.Webhooks[name], body, headers...)
	if err != nil {
		return reply, err
	}
	if reply.Status/100 != 2 {
		return reply, fmt.Errorf("deliver to %s: %d %s", name, reply.Status, reply.text())
	}
	return reply, nil
}

// deliverWaha sends a message the way WAHA signs one.
func deliverWaha(ctx context.Context, tenant *Tenant, id string) error {
	body, err := json.Marshal(object{"id": id, "event": "message", "session": "default", "payload": object{"id": id, "body": "halo"}})
	if err != nil {
		return err
	}
	mac := hmac.New(sha512.New, []byte(wahaSecret))
	mac.Write(body)
	reply, err := newAPI(tenant.Client.base, "").send(ctx, http.MethodPost, tenant.Webhooks["whatsapp"], body,
		"Content-Type", "application/json", "X-Webhook-Hmac", hex.EncodeToString(mac.Sum(nil)),
		"X-Webhook-Hmac-Algorithm", "sha512", "X-Webhook-Request-Id", id)
	if err != nil {
		return err
	}
	if reply.Status/100 != 2 {
		return fmt.Errorf("deliver to WAHA trigger: %d %s", reply.Status, reply.text())
	}
	return nil
}

func order(email string) object {
	return object{"email": email, "lines": []object{{"qty": 2, "price": 10.5}, {"qty": 1, "price": 4}}}
}

// manualRun queues a manual run and waits for it to end, returning the run.
func manualRun(ctx context.Context, tenant *Tenant, name string, input any, headers ...string) (object, error) {
	queued, err := tenant.Client.call(ctx, http.MethodPost, "/workflows/"+tenant.Workflows[name]+"/run", object{"input": input}, headers...)
	if err != nil {
		return nil, err
	}
	return finished(ctx, tenant, text(queued, "id"))
}

func terminal(status string) bool {
	return status == "succeeded" || status == "failed" || status == "cancelled"
}

// finished waits for a run to end. One whose worker was killed first waits a
// minute for its lease to run out, and then runs again.
func finished(ctx context.Context, tenant *Tenant, id string) (object, error) {
	var run object
	err := eventually(ctx, 3*time.Minute, func() error {
		current, err := tenant.Client.call(ctx, http.MethodGet, "/executions/"+id, nil)
		if err != nil {
			return err
		}
		run = current
		if status := text(run, "status"); !terminal(status) {
			return fmt.Errorf("execution %s is %s", id, status)
		}
		return nil
	})
	return run, err
}

func expectStatus(run object, want string) error {
	if status := text(run, "status"); status != want {
		detail, _ := json.Marshal(run["error"])
		return fmt.Errorf("execution %s ended %s, want %s: %s", text(run, "id"), status, want, detail)
	}
	return nil
}

// seedRuns leaves finished and failed runs of every workflow behind.
func seedRuns(ctx context.Context, seeded *installation, tenant *Tenant) error {
	for index := range 5 {
		reply, err := deliver(ctx, tenant, "orders", order(fmt.Sprintf("seed-%d@example.com", index)), "X-Api-Key", credentialSecret)
		if err != nil {
			return err
		}
		if got := reply.JSON(); got["total"] != 25.0 || got["charged"] != true || got["region"] != "id-jkt" {
			return fmt.Errorf("orders answered %s", reply.text())
		}
		if _, err := deliver(ctx, tenant, "route", object{"size": index * 5}); err != nil {
			return err
		}
	}
	if _, err := deliver(ctx, tenant, "failing", object{"sku": "A-1"}); err != nil {
		return err
	}
	if err := deliverWaha(ctx, tenant, "seed-1"); err != nil {
		return err
	}
	if _, err := tenant.Client.call(ctx, http.MethodPost, "/events", object{"type": "order.created", "eventId": "evt-seed", "payload": object{"id": 7}}); err != nil {
		return err
	}
	for name, input := range map[string]any{"batch": nil, "export": nil, "parent": nil, "chat": object{"chatInput": "halo", "sessionId": "s1"}} {
		run, err := manualRun(ctx, tenant, name, input)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err := expectStatus(run, "succeeded"); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	tenant.IdempotencyKey = "upgrade-" + tenant.ID
	queued, err := manualRun(ctx, tenant, "chat", object{"chatInput": "once"}, "Idempotency-Key", tenant.IdempotencyKey)
	if err != nil {
		return err
	}
	tenant.IdempotentRun = text(queued, "id")
	return nil
}

// seedAccess mints everything a host keeps outside KilasFlow: keys, a login,
// an embed token.
func seedAccess(ctx context.Context, _ *installation, tenant *Tenant) error {
	key, err := tenant.Client.call(ctx, http.MethodPost, "/api-keys", object{
		"label": "orders only", "workflowId": tenant.Workflows["orders"], "scopes": []string{"workflow:read", "workflow:run"},
	})
	if err != nil {
		return err
	}
	tenant.WorkflowKey = text(key, "token")
	session, err := tenant.Client.call(ctx, http.MethodPost, "/embed-sessions", object{
		"workflowId": tenant.Workflows["orders"], "scopes": []string{"workflow:read", "workflow:write", "workflow:run"},
		"origin": embedOrigin, "ttlSeconds": 900, "actor": object{"id": "u1", "displayName": "Host user"},
	})
	if err != nil {
		return err
	}
	tenant.EmbedToken = text(session, "token")
	cookie, err := login(ctx, tenant.Client.base, tenant.UserEmail, tenant.UserPassword)
	tenant.SessionCookie = cookie
	return err
}

func login(ctx context.Context, base, email, password string) (string, error) {
	reply, err := newAPI(base, "").send(ctx, http.MethodPost, "/api/v1/auth/login", object{"email": email, "password": password})
	if err != nil {
		return "", err
	}
	if reply.Status/100 != 2 {
		return "", fmt.Errorf("login: %d %s", reply.Status, reply.text())
	}
	cookie, _, _ := strings.Cut(reply.Header.Get("Set-Cookie"), ";")
	if cookie == "" {
		return "", errors.New("login answered no cookie")
	}
	return cookie, nil
}

// pendingKeys are the runs left unfinished at the moment of the upgrade.
const (
	queuedRuns   = 12
	reminderWait = 25 // seconds: longer than the stop and the first boot
)

// seedPending leaves work in every unfinished state: a run suspended on a
// timer, one suspended on a call, two on a person's decision, runs a worker
// holds and runs still queued.
// It returns the keys whose effect must happen once.
func seedPending(ctx context.Context, seeded *installation) error {
	for _, tenant := range seeded.Tenants {
		if _, err := deliver(ctx, tenant, "reminder", object{"key": tenant.ID, "seconds": reminderWait}); err != nil {
			return err
		}
		for _, name := range []string{"approval", "decision", "limited"} {
			if _, err := deliver(ctx, tenant, name, object{"key": tenant.ID}); err != nil {
				return err
			}
		}
		if err := eventually(ctx, 20*time.Second, func() error {
			for name, resumeURL := range map[string]*string{"reminder": nil, "approval": &tenant.ResumeURL, "decision": &tenant.DecisionURL, "limited": nil} {
				answer, err := tenant.Client.call(ctx, http.MethodGet, "/executions?status=waiting&workflowId="+tenant.Workflows[name], nil)
				if err != nil {
					return err
				}
				runs := list(answer, "items")
				if len(runs) != 1 {
					return fmt.Errorf("%s has %d waiting runs, want 1", name, len(runs))
				}
				if resumeURL == nil {
					continue
				}
				run, err := tenant.Client.call(ctx, http.MethodGet, "/executions/"+text(runs[0], "id"), nil)
				if err != nil {
					return err
				}
				if *resumeURL = text(run, "resumeUrl"); *resumeURL == "" {
					return fmt.Errorf("the waiting run of %s carries no resumeUrl", name)
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	for index := range queuedRuns {
		for _, tenant := range seeded.Tenants {
			if _, err := deliver(ctx, tenant, "slow", object{"key": fmt.Sprintf("%s-%d", tenant.ID, index)}); err != nil {
				return err
			}
		}
	}
	return nil
}
