package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

// soakOptions is one long run.
type soakOptions struct {
	Binary   string
	Driver   string
	Split    bool
	Duration time.Duration
	Rate     float64 // scales every arrival rate; 1 is about 17 runs a second
	// MaxConcurrent is set in the configuration if it is not 0.
	MaxConcurrent int
	WorkDir       string
	Out           string
	Admin         *postgresAdmin
}

const soakTenants = 4

// soakTenant is a tenant under load.
type soakTenant struct{ *Tenant }

// kind is one sort of traffic: how often it arrives over the whole
// installation, and what one arrival does.
type kind struct {
	name      string
	perSecond float64
	act       func(ctx context.Context, tenant *soakTenant, sequence int64) error
}

// samplePeriod is how often every gauge is read, and the window latencies are
// reduced over.
const samplePeriod = 15 * time.Second

// progressPeriod is how often the log says how it is going. A machine that
// disappears takes its files along, but not the log of its job.
const progressPeriod = 10 * time.Minute

// runSoak puts a steady, mixed load on one installation for hours with every
// retention setting on, and records what a leak would show up in. The rate is
// well inside what the machine can do: the question is whether hour six looks
// like hour one, not how fast it goes.
func runSoak(ctx context.Context, options soakOptions) (*Report, error) {
	name := "soak-" + options.Driver
	if options.Split {
		name += "-split"
	}
	report := newReport(name)
	stub, err := StartStub()
	if err != nil {
		return nil, err
	}
	defer stub.Close()
	dsn, shop := "", ""
	if options.Driver == "postgres" {
		if dsn, err = options.Admin.create(ctx, name); err != nil {
			return nil, err
		}
		defer options.Admin.drop(name)
		// The database of a customer's own system, for the transactions.
		if shop, err = options.Admin.create(ctx, name+"-shop"); err != nil {
			return nil, err
		}
		defer options.Admin.drop(name + "-shop")
		if err := fillShop(ctx, shop); err != nil {
			return nil, err
		}
	}
	deployment, err := NewDeployment(name, options.WorkDir, options.Driver, dsn)
	if err != nil {
		return nil, err
	}
	defer deployment.Kill()
	deployment.Split, deployment.Workers = options.Split, 2
	reach(deployment, stub)
	if shop != "" {
		config, err := pgx.ParseConfig(shop)
		if err != nil {
			return nil, err
		}
		deployment.Settings["outbound"]["allowed_private_endpoints"] = []string{stub.Endpoint, fmt.Sprintf("%s:%d", config.Host, config.Port)}
	}
	deployment.Settings["execution"] = object{"retention": "20m", "wait_sweep_interval": "5s"}
	if options.MaxConcurrent > 0 {
		deployment.Settings["execution"]["max_concurrent"] = options.MaxConcurrent
	}
	deployment.Settings["history"] = object{"retention": "1h", "max_versions": 20}
	deployment.Settings["idempotency"] = object{"retention": "1h"}
	deployment.Settings["notifications"] = object{"retention": "1h"}
	deployment.Settings["ai"] = object{"max_memory_messages_per_tenant": 2000}
	deployment.Settings["log"] = object{"level": "warn", "execution_level": "off"}
	// Every collection writes one line with the live heap: the runtime's own
	// count, free of what RSS adds to it.
	deployment.Environment = []string{"GODEBUG=gctrace=1"}
	// A customer's commands need Linux 6.12 and a server that is not root, which
	// not every machine this runs on has, so they are asked for.
	customers := os.Getenv("KILASFLOW_RESILIENCE_CUSTOMER_COMMANDS") != ""
	if customers {
		granted := []string{}
		for index := range soakTenants {
			granted = append(granted, fmt.Sprintf("kilasflow.executeCommand=tenant-%d", index))
		}
		deployment.Settings["nodes"] = object{"grant": granted}
	}
	if err := deployment.Start(ctx, options.Binary); err != nil {
		return nil, err
	}

	operator := newAPI(deployment.BaseURL(), deployment.OperatorKey)
	var tenants []*soakTenant
	for index := range soakTenants {
		tenant, err := provisionSoakTenant(ctx, operator, stub, fmt.Sprintf("tenant-%d", index))
		if err != nil {
			return nil, err
		}
		if shop != "" {
			if err := saveSale(ctx, tenant.Tenant, stub, shop); err != nil {
				return nil, err
			}
		}
		if customers {
			if err := saveCommand(ctx, tenant.Tenant, stub); err != nil {
				return nil, err
			}
		}
		tenants = append(tenants, tenant)
	}
	home, err := provisionHome(ctx, operator, stub)
	if err != nil {
		return nil, err
	}

	load := &soakLoad{stub: stub, latency: map[string][]float64{}, counts: map[string]int64{}, failures: map[string]int64{}, examples: map[string]string{}}
	loadCtx, stopLoad := context.WithTimeout(ctx, options.Duration)
	defer stopLoad()
	var arrivals sync.WaitGroup
	kinds := append(soakKinds(load), commandKind(load, "command", func(int64) *Tenant { return home }))
	if customers {
		kinds = append(kinds, commandKind(load, "confined", func(sequence int64) *Tenant { return tenants[sequence%soakTenants].Tenant }))
	}
	if shop != "" {
		kinds = append(kinds, kind{"sale", 1, load.sell})
	}
	for _, traffic := range kinds {
		arrivals.Go(func() { load.run(loadCtx, traffic, options.Rate, tenants) })
	}
	arrivals.Go(func() { load.followStreams(loadCtx, tenants) })

	sampler, err := newSampler(deployment, filepath.Join(options.Out, name+".csv"))
	if err != nil {
		return nil, err
	}
	for _, tenant := range tenants {
		sampler.failing = append(sampler.failing, "'"+tenant.Workflows["failing"]+"'")
	}
	defer sampler.close()
	started := time.Now()
	ticker := time.NewTicker(samplePeriod)
	defer ticker.Stop()
	progressed := started
	for loadCtx.Err() == nil {
		select {
		case <-loadCtx.Done():
		case <-ticker.C:
			if err := sampler.sample(ctx, time.Since(started), load.window()); err != nil {
				sampler.unread++
				fmt.Printf("  sample: %v\n", err)
			}
			if time.Since(progressed) >= progressPeriod {
				progressed = time.Now()
				fmt.Printf("  %s\n", load.progress(sampler.rows))
			}
			if alive := len(deployment.Processes()); alive != deployment.processCount() {
				report.check("every process survived", fmt.Errorf("%d of %d are left; see %s", alive, deployment.processCount(), deployment.Dir))
				return report, nil
			}
		}
	}
	arrivals.Wait()
	if shop != "" {
		sold, err := soldIn(ctx, shop)
		if missing := load.sold.Load() - int64(len(sold)); err == nil && missing > 0 {
			err = fmt.Errorf("%d sales were answered as saved and are not there", missing)
		}
		report.check(fmt.Sprintf("every transaction in the customer's database is whole (%d)", len(sold)), err)
	}
	return report, judgeSoak(ctx, report, deployment, options, load, sampler)
}

func (deployment *Deployment) processCount() int {
	if deployment.Split {
		return deployment.Workers + 1
	}
	return 1
}

func agentChat(stub *Stub) object {
	return object{
		"schemaVersion": 1, "name": "Support chat", "settings": object{},
		"nodes": []object{
			node("chat", "kilasflow.chatTrigger", object{"public": true, "mode": "webhook", "authentication": "none", "options": object{"loadPreviousSession": "memory"}}),
			node("agent", "kilasflow.agent", object{"prompt": expr("$json.chatInput"), "systemMessage": "You help."}),
			node("model", "kilasflow.chatModel", object{"model": "scripted", "baseUrl": stub.URL("/model"), "stream": false}),
			node("memory", "kilasflow.memoryBuffer", object{"sessionIdType": "fromInput", "sessionKey": expr("$json.sessionId")}),
		},
		"connections": []object{
			connect("chat", "main", "agent"), wire("ai_languageModel", "model", "model", "agent"),
			wire("ai_memory", "memory", "memory", "agent"), wire("ai_memory", "memory", "memory", "chat"),
		},
	}
}

func wire(kind, source, port, target string) object {
	return wireTo(kind, source, port, target, port)
}

func wireTo(kind, source, port, target, targetPort string) object {
	return object{
		"id": source + "-" + target, "kind": kind,
		"source": object{"nodeId": source, "port": port}, "target": object{"nodeId": target, "port": targetPort},
	}
}

func provisionSoakTenant(ctx context.Context, operator *api, stub *Stub, id string) (*soakTenant, error) {
	if _, err := operator.call(ctx, http.MethodPost, "/tenants", object{"id": id, "name": id}); err != nil {
		return nil, err
	}
	if _, err := operator.call(ctx, http.MethodPatch, "/tenants/"+id, object{"settings": object{
		"notifications": object{"url": stub.URL("/notify"), "events": []string{"execution.failed"}},
	}}); err != nil {
		return nil, err
	}
	key, err := operator.call(ctx, http.MethodPost, "/tenants/"+id+"/api-keys", object{"label": "soak"})
	if err != nil {
		return nil, err
	}
	tenant := &soakTenant{Tenant: &Tenant{
		ID: id, Client: newAPI(operator.base, text(key, "token")),
		Workflows: map[string]string{}, Webhooks: map[string]string{}, Cred: map[string]string{},
	}}
	created, err := tenant.Client.call(ctx, http.MethodPost, "/datastores", object{"name": "Orders", "columns": []object{
		{"name": "email", "type": "string"}, {"name": "total", "type": "number"},
	}})
	if err != nil {
		return nil, err
	}
	tenant.Datastore = text(created, "id")
	documents := []struct {
		name     string
		document object
	}{
		{"child", chain("Child", node("start", "kilasflow.executeWorkflowTrigger", object{}), set("tag", object{"child": "done"}))},
		{"errors", chain("Error handler", node("trigger", "kilasflow.errorTrigger", object{}), set("seen", object{"seen": true}))},
		{"light", chain("Light", webhookNode("light", "POST", "immediate"), set("a", object{"kind": "load"}), set("b", object{"kind": "more"}),
			callStub("done", stub, "light", "$('hook').item.json.body.key", 0))},
		{"answer", chain("Answer", webhookNode("answer", "POST", "lastNode"),
			javascript("total", `return [{json: {total: items[0].json.body.n * 2}}];`))},
		{"store", chain("Store", webhookNode("store", "POST", "immediate"),
			insertRow("row", tenant.Datastore, object{"email": expr("$json.body.email"), "total": expr("$json.body.total")}))},
		{"pause", chain("Pause", webhookNode("pause", "POST", "immediate"),
			node("wait", "kilasflow.wait", object{"resume": "timeInterval", "amount": 45, "unit": "seconds"}),
			callStub("done", stub, "pause", "$('hook').item.json.body.key", 0))},
		{"slow", chain("Slow third party", webhookNode("slow", "POST", "immediate"), callStub("done", stub, "slow", "$json.body.key", 800))},
		{"big", chain("Big items", webhookNode("big", "POST", "immediate"),
			javascript("make", `return Array.from({length: 1500}, (_, i) => ({json: {i, text: 'row ' + i + ' ' + 'x'.repeat(300)}}));`),
			javascript("work", `return items.map(item => ({json: {...item.json, double: item.json.i * 2}}));`),
			set("end", object{"end": true}))},
		{"file", chain("Make a file", webhookNode("file", "POST", "immediate"),
			javascript("rows", `return Array.from({length: 400}, (_, i) => ({json: {i, text: 'y'.repeat(100)}}));`),
			node("csv", "kilasflow.convertToFile", object{"operation": "csv"}))},
		{"parent", chain("Parent", webhookNode("parent", "POST", "immediate"), set("call", object{}), set("end", object{"parent": "done"}))},
		{"failing", chain("Always fails", webhookNode("failing", "POST", "immediate"), node("stop", "kilasflow.stopAndError", object{"errorMessage": "on purpose"}))},
		{"schedule", chain("Every minute", node("clock", "kilasflow.schedule", object{"cron": "* * * * *"}), set("tick", object{"tick": true}))},
		{"endpoint", chain("Endpoint", endpointNode("/totals", "POST", ""), set("answer", object{"email": expr("$json.body.email")}))},
		{"auto", chain("Automatic endpoint", endpointNode("/auto-orders", "POST", ""),
			insertRow("row", tenant.Datastore, object{"email": expr("$json.body.email"), "total": expr("$json.body.total")}))},
		{"durable", chain("Durable endpoint", endpointNode("/orders", "POST", "durable"),
			insertRow("row", tenant.Datastore, object{"email": expr("$json.body.email"), "total": expr("$json.body.total")}))},
		{"fast", chain("Fast endpoint", endpointNode("/fast-orders", "POST", "fast"),
			insertRow("row", tenant.Datastore, object{"email": expr("$json.body.email"), "total": expr("$json.body.total")}))},
		{"lookup", chain("Lookup endpoint", endpointNode("/lookup", "POST", ""),
			findRows("rows", tenant.Datastore, "total", expr("$json.body.total"), 20),
			set("answer", object{"email": expr("$('hook').first().json.body.email")}))},
		{"once", chain("Once", endpointNode("/once", "POST", ""), callStub("done", stub, "once", "$('hook').item.json.body.key", 0),
			set("answer", object{"key": expr("$execution.id + '~' + $('hook').first().json.body.key")}))},
		{"merge", meet("Ways that meet", []object{endpointNode("/merge", "POST", "")}, "$json.body.total % 2", set("answer", object{"email": expr("$('hook').first().json.body.email")}))},
		{"loop", rounds("Loop", endpointNode("/loop", "POST", ""), set("step", object{"i": expr("$json.i")}), nil, set("answer", object{"email": expr("$('hook').first().json.body.email")}))},
		{"rounds", rounds("Loop with a pause", webhookNode("rounds", "POST", "immediate"), set("step", object{"i": expr("$json.i")}), []object{node("wait", "kilasflow.wait", object{"resume": "timeInterval", "amount": 5, "unit": "seconds"})},
			callStub("last", stub, "rounds", "$('hook').first().json.body.key", 0))},
		// What people write in expressions, over a list of 200.
		{"report", chain("Report", endpointNode("/report", "POST", ""),
			javascript("rows", `const {email, total} = items[0].json.body; return [{json: {email, total, rows: Array.from({length: 200}, (_, i) => ({name: 'Customer ' + i, city: ['Bandung', 'Jakarta', 'Medan'][i % 3], paid: i * 1000 + total}))}}];`),
			set("answer", object{
				"text":   expr("$json.rows.filter(r => r.city === 'Jakarta').sort((a, b) => b.paid - a.paid).slice(0, 20).map(r => r.name + ': ' + r.paid.toFixed(2)).join('\\n')"),
				"sum":    expr("$json.rows.reduce((sum, r) => sum + r.paid, 0)"),
				"date":   expr("$now.setZone('Asia/Jakarta').toFormat('yyyy-MM-dd HH:mm')"),
				"cities": expr("$json.rows.map(r => r.city).unique().sort().join(', ')"),
				"email":  expr("$('hook').first().json.body.email.trim().toLowerCase()"),
				"total":  expr("$json.total"),
			}))},
		{"upload", upload("$json.text", set("mark", object{"seen": true}))},
		{"form", form(callStub("done", stub, "once", "$json.text", 0))},
		{"chat", agentChat(stub)},
	}
	for _, entry := range documents {
		switch entry.name {
		case "failing":
			entry.document["settings"] = object{"errorWorkflow": tenant.Workflows["errors"]}
		case "parent":
			entry.document["nodes"].([]object)[1] = node("call", "kilasflow.executeWorkflow", object{"workflowId": locator(tenant.Workflows["child"])})
		}
		if err := saveWorkflow(ctx, tenant.Tenant, entry.name, entry.document, true); err != nil {
			return nil, err
		}
	}
	return tenant, nil
}

// leftBehind is how long the program that every command starts in the background
// would sleep. Another number each time tells it from another soak's.
var leftBehind = strconv.Itoa(86400 + rand.IntN(1_000_000))

// provisionHome puts a workflow with Execute Command in the server's own
// workspace, the only one that has the node without being granted it.
func provisionHome(ctx context.Context, operator *api, stub *Stub) (*Tenant, error) {
	key, err := operator.call(ctx, http.MethodPost, "/tenants/default/api-keys", object{"label": "soak"})
	if err != nil {
		return nil, err
	}
	home := &Tenant{ID: "default", Client: newAPI(operator.base, text(key, "token")), Workflows: map[string]string{}, Webhooks: map[string]string{}}
	return home, saveCommand(ctx, home, stub)
}

func saveCommand(ctx context.Context, tenant *Tenant, stub *Stub) error {
	return saveWorkflow(ctx, tenant, "command", chain("Command", webhookNode("command", "POST", "immediate"),
		node("run", "kilasflow.executeCommand", object{
			"command":   `sleep ` + leftBehind + ` & echo "$KEY" >> ` + commandLedger + `; printf %s "$KEY" > "$KEY.txt" && cat "$KEY.txt" && rm "$KEY.txt"`,
			"variables": object{"values": []object{{"name": "KEY", "value": expr("$json.body.key")}}},
		}),
		callStub("done", stub, "command", "$json.stdout", 0)), true)
}

func commandKind(load *soakLoad, name string, whose func(sequence int64) *Tenant) kind {
	return kind{name, 0.5, func(ctx context.Context, _ *soakTenant, sequence int64) error {
		key := fmt.Sprintf("%s-%d", name, sequence)
		_, err := deliver(ctx, whose(sequence), "command", object{"key": key})
		if err == nil {
			load.accepted.Store("command/"+key, true)
		}
		return err
	}}
}

// commandLedger is the file in a workspace's folder to which every command adds
// a line: one that ran twice shows there, also if its run called the stub once.
const commandLedger = "ran.txt"

// commandsRun reads how often each command ran, over all workspaces.
func commandsRun(deployment *Deployment) (map[string]int, error) {
	ran := map[string]int{}
	return ran, filepath.WalkDir(deployment.Dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Name() != commandLedger {
			return err
		}
		content, err := os.ReadFile(path)
		for key := range strings.FieldsSeq(string(content)) {
			ran[key]++
		}
		return err
	})
}

// commandsLeft counts the background programs that outlived the command that
// started them.
func commandsLeft() (int, error) {
	entries, err := filepath.Glob("/proc/[0-9]*/cmdline")
	left, read := 0, 0
	for _, entry := range entries {
		line, _ := os.ReadFile(entry)
		if len(line) > 0 {
			read++
		}
		if strings.Contains(string(line), "sleep\x00"+leftBehind) {
			left++
		}
	}
	if err == nil && read == 0 {
		err = errors.New("the running programs cannot be read")
	}
	return left, err
}

// soakLoad delivers the traffic and keeps count.
type soakLoad struct {
	stub *Stub

	mu       sync.Mutex
	latency  map[string][]float64 // since the last window, milliseconds
	counts   map[string]int64
	failures map[string]int64
	examples map[string]string // the first failure of each kind
	accepted sync.Map          // "name/key" of runs that must call the stub once
	found    atomic.Int64      // lookups that found rows
	sold     atomic.Int64      // sales that were answered as saved
}

func saveSale(ctx context.Context, tenant *Tenant, stub *Stub, shop string) error {
	config, err := pgx.ParseConfig(shop)
	if err != nil {
		return err
	}
	body, err := sale(ctx, tenant, stub, config, "$('hook').first().json.body.key")
	if err != nil {
		return err
	}
	return saveWorkflow(ctx, tenant, "sale", body, true)
}

func (load *soakLoad) sell(ctx context.Context, tenant *soakTenant, sequence int64) error {
	key := fmt.Sprintf("%s-%d", tenant.ID, sequence)
	reply, err := deliver(ctx, tenant.Tenant, "sale", object{"key": key})
	if answered := reply.JSON(); err == nil && (text(answered, "key") != key || answered["saved"] != true) {
		return fmt.Errorf("the sale of %s was answered %s", key, reply.text())
	}
	if err == nil {
		load.sold.Add(1)
	}
	return err
}

func soakKinds(load *soakLoad) []kind {
	hook := func(name string) func(context.Context, *soakTenant, int64) error {
		return func(ctx context.Context, tenant *soakTenant, sequence int64) error {
			key := fmt.Sprintf("%s-%d", tenant.ID, sequence)
			_, err := deliver(ctx, tenant.Tenant, name, object{"key": key, "n": sequence, "email": key + "@example.com", "total": sequence % 100})
			if err == nil && (name == "light" || name == "pause" || name == "slow" || name == "rounds") {
				load.accepted.Store(name+"/"+key, true)
			}
			return err
		}
	}
	// Each answer has to be the one to its own request: many are in flight.
	endpoint := func(name string) func(context.Context, *soakTenant, int64) error {
		return func(ctx context.Context, tenant *soakTenant, sequence int64) error {
			email := fmt.Sprintf("%s-%s-%d@example.com", name, tenant.ID, sequence)
			reply, err := deliver(ctx, tenant.Tenant, name, object{"email": email, "total": sequence % 100})
			if err == nil && text(reply.JSON(), "email") != email {
				err = fmt.Errorf("the endpoint answered %s to %s", reply.text(), email)
			}
			if name == "report" && err == nil {
				answer := reply.JSON()
				if want := float64(19_900_000 + 200*(sequence%100)); answer["sum"] != want || !strings.HasPrefix(text(answer, "text"), "Customer 199: ") || answer["cities"] != "Bandung, Jakarta, Medan" {
					err = fmt.Errorf("the report of %d answered %.300s", sequence%100, reply.text())
				}
			}
			if name != "lookup" || err != nil {
				return err
			}
			// The table is cleared now and then, so none is an answer too.
			if row := reply.JSON(); row["id"] != nil {
				load.found.Add(1)
				if row["total"] != float64(sequence%100) {
					err = fmt.Errorf("the lookup of total %d answered %s", sequence%100, reply.text())
				}
			}
			return err
		}
	}
	return []kind{
		{"light", 3, hook("light")},
		{"answer", 2, hook("answer")},
		{"endpoint", 1, endpoint("endpoint")},
		{"auto", 2, endpoint("auto")},
		{"durable", 1, endpoint("durable")},
		{"fast", 3, endpoint("fast")},
		{"lookup", 2, endpoint("lookup")},
		{"merge", 1, endpoint("merge")},
		{"loop", 1, endpoint("loop")},
		{"rounds", 0.3, hook("rounds")},
		{"report", 1, endpoint("report")},
		{"store", 1, hook("store")},
		{"slow", 0.7, hook("slow")},
		{"pause", 0.4, hook("pause")},
		{"parent", 0.3, hook("parent")},
		{"failing", 0.2, hook("failing")},
		{"big", 0.1, hook("big")},
		{"file", 0.1, hook("file")},
		{"once", 1, func(ctx context.Context, tenant *soakTenant, sequence int64) error {
			key := fmt.Sprintf("%s-%d", tenant.ID, sequence)
			_, differs, err := askTwice(ctx, tenant.Tenant, key)
			if err == nil {
				load.accepted.Store("once/"+key, true)
			}
			return errors.Join(differs, err)
		}},
		{"upload", 0.3, func(ctx context.Context, tenant *soakTenant, sequence int64) error {
			content := strings.Repeat(fmt.Sprintf("%s-%d ", tenant.ID, sequence), 5000)
			reply, err := deliverFile(ctx, tenant.Tenant, content)
			if err == nil && strings.TrimSpace(text(reply.JSON(), "key")) != strings.TrimSpace(content) {
				err = fmt.Errorf("a file of %d bytes was answered with %d", len(content), len(text(reply.JSON(), "key")))
			}
			return err
		}},
		{"form", 0.2, func(ctx context.Context, tenant *soakTenant, sequence int64) error {
			key := fmt.Sprintf("%s-form-%d", tenant.ID, sequence)
			_, err := sendForm(ctx, tenant.Tenant, key)
			if err == nil {
				load.accepted.Store("once/"+key, true)
			}
			return err
		}},
		{"chat", 0.3, func(ctx context.Context, tenant *soakTenant, sequence int64) error {
			// Five messages to a conversation, then the next one.
			reply, err := deliver(ctx, tenant.Tenant, "chat", object{"action": "sendMessage", "sessionId": fmt.Sprintf("s-%d", sequence/(5*soakTenants)), "chatInput": "halo"})
			if err == nil && !strings.Contains(string(reply.Body), "Halo") {
				err = fmt.Errorf("the chat answered %s", reply.text())
			}
			return err
		}},
		{"rows", 1, func(ctx context.Context, tenant *soakTenant, sequence int64) error {
			_, err := tenant.Client.call(ctx, http.MethodPost, "/datastores/"+tenant.Datastore+"/rows/upsert", object{
				"filter": object{"type": "and", "filters": []object{{"columnName": "email", "condition": "eq", "value": fmt.Sprintf("upsert-%d", sequence%500)}}},
				"values": object{"email": fmt.Sprintf("upsert-%d", sequence%500), "total": sequence},
			}, "Idempotency-Key", fmt.Sprintf("%s-%d", tenant.ID, sequence))
			return err
		}},
		{"clear", 1.0 / 120, func(ctx context.Context, tenant *soakTenant, _ int64) error {
			_, err := tenant.Client.call(ctx, http.MethodPost, "/datastores/"+tenant.Datastore+"/clear", nil)
			return err
		}},
		{"read", 1, func(ctx context.Context, tenant *soakTenant, _ int64) error {
			page, err := tenant.Client.call(ctx, http.MethodGet, "/executions?limit=20", nil)
			if err != nil {
				return err
			}
			runs := list(page, "items")
			if len(runs) == 0 {
				return nil
			}
			_, err = tenant.Client.call(ctx, http.MethodGet, "/executions/"+text(runs[len(runs)/2], "id"), nil)
			return err
		}},
		{"save", 0.1, func(ctx context.Context, tenant *soakTenant, sequence int64) error {
			_, err := tenant.Client.call(ctx, http.MethodPut, "/workflows/"+tenant.Workflows["child"],
				chain("Child", node("start", "kilasflow.executeWorkflowTrigger", object{}), set("tag", object{"child": sequence})))
			return err
		}},
		{"embed", 0.1, func(ctx context.Context, tenant *soakTenant, _ int64) error {
			_, err := tenant.Client.call(ctx, http.MethodPost, "/embed-sessions", object{
				"workflowId": tenant.Workflows["light"], "scopes": []string{"workflow:read"}, "origin": embedOrigin,
			})
			return err
		}},
	}
}

// run delivers one kind at a steady rate until the context ends, whether or
// not earlier deliveries have been answered.
func (load *soakLoad) run(ctx context.Context, traffic kind, rate float64, tenants []*soakTenant) {
	interval := time.Duration(float64(time.Second) / (traffic.perSecond * rate))
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var pending sync.WaitGroup
	defer pending.Wait()
	slots := make(chan struct{}, 64)
	for sequence := int64(0); ; sequence++ {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		select {
		case slots <- struct{}{}:
		default:
			load.record(traffic.name, 0, errors.New("64 deliveries are unanswered"))
			continue
		}
		pending.Go(func() {
			defer func() { <-slots }()
			// Not the load's context: a delivery under way when the time is
			// up is finished, so its outcome is known.
			sent := time.Now()
			err := traffic.act(context.WithoutCancel(ctx), tenants[sequence%int64(len(tenants))], sequence)
			load.record(traffic.name, time.Since(sent), err)
		})
	}
}

func (load *soakLoad) record(name string, took time.Duration, err error) {
	load.mu.Lock()
	defer load.mu.Unlock()
	load.counts[name]++
	if err != nil {
		load.failures[name]++
		if load.examples[name] == "" {
			load.examples[name] = err.Error()
			fmt.Printf("  first failure of %s: %v\n", name, err)
		}
		return
	}
	load.latency[name] = append(load.latency[name], float64(took.Microseconds())/1000)
}

// window returns and clears the latencies since the last call.
func (load *soakLoad) window() map[string][]float64 {
	load.mu.Lock()
	defer load.mu.Unlock()
	current := load.latency
	load.latency = map[string][]float64{}
	return current
}

// progress is one line: requests and failures so far, and the latest gauges.
func (load *soakLoad) progress(rows []map[string]float64) string {
	load.mu.Lock()
	defer load.mu.Unlock()
	var sent, failed int64
	for name, count := range load.counts {
		sent, failed = sent+count, failed+load.failures[name]
	}
	line := fmt.Sprintf("%d requests, %d failed", sent, failed)
	if len(rows) == 0 {
		return line
	}
	last := rows[len(rows)-1]
	line = fmt.Sprintf("%.0f minutes: %s", last["minutes"], line)
	for _, column := range sortedKeys(last) {
		if strings.HasSuffix(column, "rssMiB") || column == "db.sizeMiB" || column == "runs.queued" || column == "runs.unexpected" {
			line += fmt.Sprintf(", %s %.0f", column, last[column])
		}
	}
	return line
}

// followStreams opens a run's event stream over and over and leaves it, the
// way browser tabs do.
func (load *soakLoad) followStreams(ctx context.Context, tenants []*soakTenant) {
	for turn := 0; ctx.Err() == nil; turn++ {
		tenant := tenants[turn%len(tenants)]
		// Not the load's context, as in run, for the stream below as well: hanging
		// up on the server as the time is up would put an error in the log this
		// soak is judged by.
		page, err := tenant.Client.call(context.WithoutCancel(ctx), http.MethodGet, "/executions?limit=1", nil)
		if runs := list(page, "items"); err == nil && len(runs) == 1 {
			streamCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			request, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, tenant.Client.base+"/api/v1/executions/"+text(runs[0], "id")+"/events", nil)
			request.Header.Set("Authorization", "Bearer "+tenant.Client.token)
			if response, err := http.DefaultClient.Do(request); err == nil {
				_, _ = io.Copy(io.Discard, response.Body)
				response.Body.Close()
			}
			cancel()
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

// sampler writes one CSV row per sample and keeps the series for the verdict.
type sampler struct {
	deployment *Deployment
	file       *os.File
	writer     *csv.Writer
	columns    []string
	rows       []map[string]float64
	ticks      map[int]float64 // process id to CPU ticks at the last sample
	previous   time.Time
	logOffset  map[string]int64
	heap       map[string]float64
	failing    []string             // quoted ids of the workflows that are meant to fail
	unread     int                  // samples with a gauge that could not be read
	failed     map[string]failedRun // by id, the runs that should have succeeded
	firstError string
}

func newSampler(deployment *Deployment, path string) (*sampler, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	file, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	_ = os.Remove(failedRunsPath(path)) // of an earlier soak
	return &sampler{deployment: deployment, file: file, writer: csv.NewWriter(file), ticks: map[int]float64{}, logOffset: map[string]int64{}, heap: map[string]float64{}, failed: map[string]failedRun{}}, nil
}

func (sampler *sampler) close() {
	sampler.writer.Flush()
	sampler.file.Close()
}

func (sampler *sampler) sample(ctx context.Context, elapsed time.Duration, latencies map[string][]float64) error {
	row := map[string]float64{"minutes": elapsed.Minutes()}
	now := time.Now()
	workers := 0
	for _, process := range sampler.deployment.Processes() {
		label := process.Role
		if process.Role == "worker" {
			workers++
			label = fmt.Sprintf("worker%d", workers)
		}
		usage := readProcess(process.PID())
		row[label+".cpu"] = 0
		row[label+".rssMiB"], row[label+".threads"], row[label+".fds"] = usage.rss, usage.threads, usage.fds
		if last, there := sampler.ticks[process.PID()]; there {
			row[label+".cpu"] = (usage.ticks - last) / 100 / now.Sub(sampler.previous).Seconds()
		}
		sampler.ticks[process.PID()] = usage.ticks
		row[label+".liveHeapMiB"] = sampler.liveHeap(process)
	}
	sampler.previous = now
	for _, name := range []string{"answer", "endpoint", "auto", "durable", "fast", "lookup", "light", "chat", "rows", "read"} {
		row[name+".p50ms"], row[name+".p99ms"] = percentile(latencies[name], 50), percentile(latencies[name], 99)
	}
	err := sampler.database(ctx, row)
	if sampler.columns == nil {
		sampler.columns = sortedKeys(row)
		_ = sampler.writer.Write(sampler.columns)
	}
	record := make([]string, len(sampler.columns))
	for index, column := range sampler.columns {
		if value, read := row[column]; read {
			record[index] = strconv.FormatFloat(value, 'f', 3, 64)
		}
	}
	_ = sampler.writer.Write(record)
	sampler.writer.Flush()
	sampler.rows = append(sampler.rows, row)
	return err
}

// database reads what the database holds and how it is doing.
func (sampler *sampler) database(ctx context.Context, row map[string]float64) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	db, err := sampler.deployment.openDatabase()
	if err != nil {
		return err
	}
	defer db.Close()
	unexpected := ` WHERE status IN ('failed', 'cancelled') AND workflow_id NOT IN (` + strings.Join(sampler.failing, ", ") + `)`
	queries := map[string]string{
		"runs.queued":  `SELECT count(*) FROM executions WHERE status = 'queued'`,
		"runs.running": `SELECT count(*) FROM executions WHERE status = 'running'`,
		"runs.waiting": `SELECT count(*) FROM executions WHERE status = 'waiting'`,
		"runs.stored":  `SELECT count(*) FROM executions`,
		// Runs that should have succeeded. Every run is stored for far longer
		// than a sample takes, so none ends between two of them unseen.
		"runs.unexpected": `SELECT count(*) FROM executions` + unexpected,
	}
	if sampler.deployment.Driver == "postgres" {
		maps.Copy(queries, map[string]string{
			"db.sizeMiB":            `SELECT pg_database_size(current_database()) / 1048576.0`,
			"db.connections":        `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database()`,
			"db.idleInTransaction":  `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND state LIKE 'idle in transaction%' AND state_change < now() - interval '5 seconds'`,
			"db.deadTuples":         `SELECT coalesce(sum(n_dead_tup), 0) FROM pg_stat_user_tables`,
			"db.walMiB":             `SELECT pg_wal_lsn_diff(pg_current_wal_lsn(), '0/0') / 1048576.0`,
			"queue.oldestSeconds":   `SELECT coalesce(extract(epoch FROM now() - min(started_at)), 0) FROM executions WHERE status = 'queued'`,
			"db.executionsMiB":      `SELECT pg_total_relation_size('executions') / 1048576.0`,
			"db.nodeRunsMiB":        `SELECT pg_total_relation_size('execution_node_runs') / 1048576.0`,
			"db.outboundEventsMiB":  `SELECT pg_total_relation_size('outbound_events') / 1048576.0`,
			"db.endpointRequestMiB": `SELECT pg_total_relation_size('endpoint_requests') / 1048576.0`,
		})
	} else {
		maps.Copy(queries, map[string]string{
			"db.freePagesMiB": `SELECT f.freelist_count * p.page_size / 1048576.0 FROM pragma_freelist_count f, pragma_page_size p`,
		})
		for column, suffix := range map[string]string{"db.sizeMiB": "", "db.walMiB": "-wal"} {
			if info, err := os.Stat(filepath.Join(sampler.deployment.DataDir(), "kilasflow.db"+suffix)); err == nil {
				row[column] = float64(info.Size()) / (1 << 20)
			} else {
				row[column] = 0
			}
		}
	}
	var errs []error
	for column, query := range queries {
		var value float64
		if err := db.QueryRowContext(ctx, query).Scan(&value); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", column, err))
			continue
		}
		row[column] = value
	}
	if row["runs.unexpected"] > 0 {
		errs = append(errs, sampler.keepFailed(ctx, db, unexpected))
	}
	size, files := directorySize(filepath.Join(sampler.deployment.DataDir(), "binary"))
	row["files.MiB"], row["files.count"] = size, files
	return errors.Join(errs...)
}

// keepFailed writes the runs that should have succeeded beside the samples,
// each with its steps: the server clears its old runs, and the database is
// dropped at the end. It keeps the first hundred, twenty at a time.
func (sampler *sampler) keepFailed(ctx context.Context, db *sql.DB, unexpected string) error {
	if len(sampler.failed) >= 100 {
		return nil
	}
	var kept []string
	for id := range sampler.failed {
		kept = append(kept, quote(id, '\''))
	}
	if len(kept) > 0 {
		unexpected += ` AND id NOT IN (` + strings.Join(kept, ", ") + `)`
	}
	runs, err := readRows(ctx, db, `SELECT * FROM executions`+unexpected+` ORDER BY started_at LIMIT 20`, []string{"id"}, plain)
	if err != nil {
		return fmt.Errorf("read the failed runs: %w", err)
	}
	if len(runs) == 0 {
		return nil
	}
	var errs []error
	for _, id := range slices.Sorted(maps.Keys(runs)) { // ids begin with their time
		steps, err := readRows(ctx, db, `SELECT * FROM execution_node_runs WHERE execution_id = `+quote(id, '\''), []string{"sequence"}, plain)
		errs = append(errs, err)
		sampler.failed[id] = failedRun{Run: runs[id], Steps: steps}
		if sampler.firstError == "" {
			sampler.firstError = fmt.Sprintf("%s: %.500s", id, runs[id]["error"])
		}
	}
	encoded, err := json.MarshalIndent(sampler.failed, "", "  ")
	if err == nil {
		err = os.WriteFile(failedRunsPath(sampler.file.Name()), encoded, 0o600)
	}
	return errors.Join(append(errs, err)...)
}

func failedRunsPath(samples string) string {
	return strings.TrimSuffix(samples, ".csv") + "-failed-runs.json"
}

type failedRun struct {
	Run   map[string]string            `json:"run"`
	Steps map[string]map[string]string `json:"steps"`
}

// plain renders a value as text, and only the start of a very long one.
func plain(value any) string {
	var rendered string
	switch value := value.(type) {
	case nil:
		return ""
	case []byte:
		rendered = string(value)
	case time.Time:
		rendered = value.UTC().Format(time.RFC3339Nano)
	default:
		rendered = fmt.Sprint(value)
	}
	if len(rendered) > 20000 {
		return fmt.Sprintf("%s … (%d bytes)", rendered[:20000], len(rendered))
	}
	return rendered
}

func directorySize(root string) (mebibytes, count float64) {
	_ = filepath.WalkDir(root, func(_ string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil //nolint:nilerr // a file pruned while it was being counted
		}
		if info, err := entry.Info(); err == nil {
			mebibytes += float64(info.Size()) / (1 << 20)
			count++
		}
		return nil
	})
	return mebibytes, count
}

type processUsage struct{ rss, threads, fds, ticks float64 }

// readProcess reads /proc: resident memory, threads, open files, CPU ticks.
func readProcess(pid int) processUsage {
	var usage processUsage
	root := fmt.Sprintf("/proc/%d/", pid)
	status, _ := os.ReadFile(root + "status")
	for line := range strings.Lines(string(status)) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, _ := strconv.ParseFloat(fields[1], 64)
		switch fields[0] {
		case "VmRSS:":
			usage.rss = value / 1024
		case "Threads:":
			usage.threads = value
		}
	}
	if entries, err := os.ReadDir(root + "fd"); err == nil {
		usage.fds = float64(len(entries))
	}
	stat, _ := os.ReadFile(root + "stat")
	if _, after, found := bytes.Cut(stat, []byte(") ")); found {
		if fields := strings.Fields(string(after)); len(fields) > 12 {
			user, _ := strconv.ParseFloat(fields[11], 64)
			system, _ := strconv.ParseFloat(fields[12], 64)
			usage.ticks = user + system
		}
	}
	return usage
}

// gcTrace is the runtime's line about one collection: "4->4->2 MB", the last
// being what was still live.
var gcTrace = regexp.MustCompile(`gc \d+ @.* (\d+)->(\d+)->(\d+) MB`)

// liveHeap returns the smallest live heap any collection since the last
// sample left, which is the floor a leak raises.
func (sampler *sampler) liveHeap(process *Process) float64 {
	file, err := os.Open(process.LogPath)
	if err != nil {
		return 0
	}
	defer file.Close()
	_, _ = file.Seek(sampler.logOffset[process.LogPath], io.SeekStart)
	content, _ := io.ReadAll(file)
	sampler.logOffset[process.LogPath] += int64(len(content))
	lowest := -1.0
	for _, match := range gcTrace.FindAllStringSubmatch(string(content), -1) {
		live, _ := strconv.ParseFloat(match[3], 64)
		if lowest < 0 || live < lowest {
			lowest = live
		}
	}
	if lowest >= 0 {
		sampler.heap[process.LogPath] = lowest
	}
	return sampler.heap[process.LogPath]
}

func percentile(values []float64, rank float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	index := int(rank/100*float64(len(sorted))+0.5) - 1
	return sorted[max(0, min(index, len(sorted)-1))]
}

func median(values []float64) float64 { return percentile(values, 50) }

// judgeSoak waits for the work to drain, checks that every accepted run did
// its work once, and compares the last quarter of the run with an early part of it.
func judgeSoak(ctx context.Context, report *Report, deployment *Deployment, options soakOptions, load *soakLoad, sampler *sampler) error {
	lost, repeated, delivered := []string{}, []string{}, 0
	drained := eventually(ctx, 3*time.Minute, func() error {
		lost, repeated, delivered = lost[:0], repeated[:0], 0
		calls := map[string]map[string]int{}
		for _, name := range []string{"light", "pause", "slow", "command", "once", "rounds"} {
			calls[name] = load.stub.Calls(name)
		}
		load.accepted.Range(func(key, _ any) bool {
			name, id, _ := strings.Cut(key.(string), "/")
			delivered++
			switch count := calls[name][id]; {
			case count == 0:
				lost = append(lost, key.(string))
			case count > 1:
				repeated = append(repeated, key.(string))
			}
			return true
		})
		if len(lost) > 0 {
			return fmt.Errorf("%d of %d accepted runs did nothing, such as %s", len(lost), delivered, lost[0])
		}
		return nil
	})
	report.check("every accepted run did its work", drained)
	var err error
	if len(repeated) > 0 {
		err = fmt.Errorf("%d of %d did it more than once, such as %s", len(repeated), delivered, repeated[0])
	}
	report.check(fmt.Sprintf("none of the %d did it twice", delivered), err)

	load.mu.Lock()
	counts, failures, examples := maps.Clone(load.counts), maps.Clone(load.failures), maps.Clone(load.examples)
	load.mu.Unlock()
	err = nil
	for name, count := range failures {
		if count > 0 {
			err = errors.Join(err, fmt.Errorf("%s: %d of %d failed; the first: %s", name, count, counts[name], examples[name]))
		}
	}
	report.check("no request failed", err)
	err = nil
	if found := load.found.Load(); found < counts["lookup"]/4 {
		err = fmt.Errorf("%d of %d did", found, counts["lookup"])
	}
	report.check("lookups find rows", err)
	report.check("the logs hold no error", scanLogs(deployment, options.Binary))
	err = nil
	for _, row := range sampler.rows {
		if count := row["runs.unexpected"]; count > 0 {
			err = fmt.Errorf("%.0f runs that should have succeeded had not, %.0f minutes in; the first is %s; see %s", count, row["minutes"], sampler.firstError, failedRunsPath(sampler.file.Name()))
			break
		}
	}
	report.check("only the workflows that are meant to fail failed", err)
	err = nil
	if sampler.unread > len(sampler.rows)/100 {
		err = fmt.Errorf("%d samples of %d are missing one", sampler.unread, len(sampler.rows))
	}
	report.check("the gauges could be read", err)
	ran, err := commandsRun(deployment)
	once := 0
	load.accepted.Range(func(key, _ any) bool {
		if name, id, _ := strings.Cut(key.(string), "/"); name == "command" {
			if ran[id] == 1 {
				once++
			} else if err == nil {
				err = fmt.Errorf("%s ran %d times", id, ran[id])
			}
		}
		return true
	})
	report.check(fmt.Sprintf("every command ran once (%d)", once), err)
	report.check("no command left a program behind", eventually(ctx, 20*time.Second, func() error {
		left, err := commandsLeft()
		if err == nil && left > 0 {
			err = fmt.Errorf("%d programs outlived the command that started them", left)
		}
		return err
	}))

	quarter := len(sampler.rows) / 4
	if quarter < 4 {
		report.check("there are enough samples to compare", fmt.Errorf("%d samples", len(sampler.rows)))
		return deployment.Stop()
	}
	level := func(column string, from, to int) float64 {
		values := make([]float64, 0, to-from)
		for _, row := range sampler.rows[from:to] {
			if value, read := row[column]; read {
				values = append(values, value)
			}
		}
		return median(values)
	}
	settledFrom, settledTo := settledPart(sampler.rows)
	facts := map[string]any{}
	for _, column := range sampler.columns {
		// The first quarter is warm-up: caches fill, and connections open. What
		// is pruned takes longer to settle.
		from, to := quarter, 2*quarter
		if pruned(column) && settledTo > 0 {
			from, to = settledFrom, settledTo
		}
		early, late := level(column, from, to), level(column, 3*quarter, len(sampler.rows))
		facts[column] = []float64{early, late}
		limit, watched := growthLimit(deployment.Driver, column)
		if !watched || pruned(column) && settledTo == 0 {
			continue
		}
		var err error
		if late > early*limit.factor+limit.slack {
			err = fmt.Errorf("the median went from %.1f between minutes %.0f and %.0f to %.1f in the last quarter", early, sampler.rows[from]["minutes"], sampler.rows[to]["minutes"], late)
		}
		report.check(column+" is level", err)
	}
	report.Facts["medians"] = facts
	report.Facts["longEnoughForPrunedSizes"] = settledTo > 0
	if settledTo == 0 {
		fmt.Println("  too short to tell whether the sizes of what is pruned are level")
	}
	report.Facts["requests"] = counts
	report.Facts["failures"] = failures
	report.Facts["minutes"] = options.Duration.Minutes()
	report.Facts["goVersion"] = runtime.Version()

	// With the load gone, what is still running is what the servers keep for
	// themselves, or what they leaked.
	time.Sleep(20 * time.Second)
	goroutines := map[string]any{}
	for _, process := range deployment.Processes() {
		origins, err := process.Dump()
		if err != nil {
			return err
		}
		total := 0
		var crowded error
		for origin, count := range origins {
			total += count
			if count > 40 {
				crowded = errors.Join(crowded, fmt.Errorf("%d goroutines started by %s", count, origin))
			}
		}
		goroutines[filepath.Base(process.LogPath)] = object{"total": total, "origins": origins}
		report.check(fmt.Sprintf("%s keeps no pile of goroutines (%d in all)", process.Role, total), crowded)
	}
	report.Facts["goroutines"] = goroutines
	return nil
}

// settled is the minute from which the sizes of what is pruned are compared.
// Runs are kept for twenty minutes and the pruner comes by every quarter of an
// hour, so the first go at minute 30. The database grows a little until minute
// 45, which the limits leave room for.
const settled = 35

// pruned are the columns that fill up until the pruner has come by.
func pruned(column string) bool {
	return column == "runs.stored" || strings.HasPrefix(column, "db.") && strings.HasSuffix(column, "MiB") || column == "files.MiB"
}

// settledPart is what the last quarter is compared with for them: the second
// quarter without what is before settled, or the minutes after it where that
// leaves nothing. A soak in which these run into the last quarter is too short,
// and to is 0.
func settledPart(rows []map[string]float64) (from, to int) {
	quarter := len(rows) / 4
	from = quarter
	for from < len(rows) && rows[from]["minutes"] < settled {
		from++
	}
	if to = max(2*quarter, from+quarter/3); to > 3*quarter {
		return 0, 0
	}
	return from, to
}

type growth struct{ factor, slack float64 }

// growthLimit is how much a median may rise between the early part and the
// last quarter and still be called level. A leak worth the name outgrows both.
func growthLimit(driver, column string) (growth, bool) {
	switch {
	case strings.HasSuffix(column, ".liveHeapMiB"):
		return growth{1.15, 8}, true
	case strings.HasSuffix(column, ".rssMiB"):
		return growth{1.2, 30}, true
	case strings.HasSuffix(column, ".fds"), strings.HasSuffix(column, ".threads"):
		return growth{1.1, 10}, true
	case column == "db.connections":
		return growth{1.1, 3}, true
	case column == "db.idleInTransaction", column == "runs.queued", column == "queue.oldestSeconds":
		return growth{1, 2}, true
	case column == "db.sizeMiB", column == "runs.stored":
		return growth{1.25, 20}, true
	case column == "db.walMiB":
		// On PostgreSQL this counts what was ever written, not what is kept.
		return growth{1.5, 16}, driver == "sqlite"
	case column == "files.MiB":
		return growth{1.25, 2}, true
	case strings.HasSuffix(column, ".p50ms"):
		// Not a measure of speed: a latency that climbs with the hours.
		return growth{2, 25}, true
	}
	return growth{}, false
}
