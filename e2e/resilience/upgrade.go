package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// upgradeOptions is one row of the upgrade matrix.
type upgradeOptions struct {
	Old, New string // binaries
	Driver   string
	Split    bool
	// Kill ends the old release with SIGKILL instead of SIGTERM.
	Kill     bool
	WorkDir  string
	Rows     int
	SDK      string // directory with @kilaslab/flow-sdk@0.1.0 installed, "" to skip
	Pictures string // directory for screenshots before and after, "" for none
	Admin    *postgresAdmin
}

func (options upgradeOptions) name() string {
	parts := []string{"upgrade", options.Driver}
	if options.Split {
		parts = append(parts, "split")
	}
	if options.Kill {
		parts = append(parts, "kill")
	}
	return strings.Join(parts, "-")
}

// runUpgrade fills an installation under the old release, stops it with work
// outstanding, starts the new release on it and compares everything. Then it
// goes back: the old release must refuse the new schema without touching it,
// and the backup must bring back what was there.
func runUpgrade(ctx context.Context, options upgradeOptions) (*Report, error) {
	report := newReport(options.name())
	stub, err := StartStub()
	if err != nil {
		return nil, err
	}
	defer stub.Close()
	stub.notificationsDown.Store(true)

	dsn := ""
	if options.Driver == "postgres" {
		if dsn, err = options.Admin.create(ctx, options.name()); err != nil {
			return nil, err
		}
		defer options.Admin.drop(options.name())
	}
	deployment, err := NewDeployment(options.name(), options.WorkDir, options.Driver, dsn)
	if err != nil {
		return nil, err
	}
	defer deployment.Kill()
	deployment.Split, deployment.Workers = options.Split, 2
	reach(deployment, stub)
	// A run whose worker is killed waits out its lease, which in the old
	// release is twice the longest a run may take.
	// The example file of 0.1.0 sets how many runs there may be at once, too.
	deployment.Settings["execution"] = object{"default_timeout": "30s", "max_concurrent": 4}

	// --- The old release, in use.
	if err := deployment.Start(ctx, options.Old); err != nil {
		return nil, fmt.Errorf("start the old release: %w", err)
	}
	seeded, err := seedInstallation(ctx, deployment, stub, options.Rows)
	if err != nil {
		return nil, err
	}
	before := map[string]Snapshot{}
	for _, tenant := range seeded.Tenants {
		if before[tenant.ID], err = snapshotTenant(ctx, tenant); err != nil {
			return nil, fmt.Errorf("snapshot before: %w", err)
		}
	}
	if err := takePictures(ctx, options, seeded.Tenants[0], "before"); err != nil {
		return nil, err
	}
	pendingSince := time.Now()
	if err := seedPending(ctx, seeded); err != nil {
		return nil, fmt.Errorf("leave work outstanding: %w", err)
	}
	if options.Kill {
		deployment.Kill()
	} else if err := deployment.Stop(); err != nil {
		return nil, err
	}
	tablesBefore, err := deployment.readTables(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the database before: %w", err)
	}
	filesBefore, err := readFiles(filepath.Join(deployment.DataDir(), "binary"))
	if err != nil {
		return nil, err
	}
	backup, err := takeBackup(ctx, options, deployment)
	if err != nil {
		return nil, fmt.Errorf("back up: %w", err)
	}
	states := map[string]int{}
	for _, row := range tablesBefore["executions"] {
		states[row["status"]]++
	}
	report.Facts["runsAtTheUpgrade"] = states
	fmt.Printf("  runs at the upgrade: %v\n", states)

	// --- The new release, on the same data.
	booted := time.Now()
	if !report.check("the new release boots on the old data", deployment.Start(ctx, options.New)) {
		return report, nil
	}
	report.Facts["firstBootSeconds"] = time.Since(booted).Seconds()
	report.check("work outstanding at the upgrade finishes", checkPending(ctx, seeded, tablesBefore, pendingSince))
	for _, tenant := range seeded.Tenants {
		after, err := snapshotTenant(ctx, tenant)
		if err == nil {
			err = differences(compareSnapshots(before[tenant.ID], after))
		}
		report.check(tenant.ID+": everything the API answered reads the same", err)
	}
	if options.Pictures != "" {
		report.check("the dashboard shows the old installation", takePictures(ctx, options, seeded.Tenants[0], "after"))
	}
	tablesAfter, err := deployment.readTables(ctx)
	if err == nil {
		err = differences(compareTables(tablesBefore, tablesAfter, movesDuringUpgrade(tablesBefore)))
	}
	report.check("no stored row changed", err)
	filesAfter, err := readFiles(filepath.Join(deployment.DataDir(), "binary"))
	if err == nil {
		for path, digest := range filesBefore {
			if filesAfter[path] != digest {
				err = errors.Join(err, fmt.Errorf("%s changed or is gone", path))
			}
		}
	}
	report.check(fmt.Sprintf("the %d files of finished runs are untouched", len(filesBefore)), err)
	for _, tenant := range seeded.Tenants {
		checkAccess(ctx, report, tenant)
		checkBehaviour(ctx, report, seeded, tenant)
	}
	stub.notificationsDown.Store(false)
	report.check("notifications the old release queued are delivered", checkNotifications(ctx, tablesBefore, stub))
	if options.SDK != "" {
		report.check("@kilaslab/flow-sdk 0.1.0 works against the new release", runOldSDK(ctx, options, seeded))
	}
	report.check("the logs hold no error", scanLogs(deployment, options.New))

	// --- Resealing, the step the upgrade notes ask for afterwards.
	output, err := deployment.RunOnce(ctx, options.New, "-reseal-credentials")
	if err != nil {
		err = fmt.Errorf("%w: %s", err, output)
	}
	report.check("-reseal-credentials runs beside the server", err)
	if err := deployment.Stop(); err != nil {
		return nil, err
	}
	deployment.Settings["security"] = object{"legacy_seals": "refuse"}
	if report.check("the server boots with legacy seals refused", deployment.Start(ctx, options.New)) {
		for _, tenant := range seeded.Tenants {
			_, err := placeOrder(ctx, tenant)
			report.check(tenant.ID+": credentials open after the reseal with legacy seals refused", err)
		}
	}
	if err := deployment.Stop(); err != nil {
		return nil, err
	}
	delete(deployment.Settings, "security")

	// --- Going back.
	report.check("the old release refuses the new database and changes nothing", checkRefusal(ctx, options, deployment))
	if err := backup.restore(ctx); err != nil {
		return nil, fmt.Errorf("restore the backup: %w", err)
	}
	if report.check("the old release boots on the restored backup", deployment.Start(ctx, options.Old)) {
		for _, tenant := range seeded.Tenants {
			restored, err := snapshotTenant(ctx, tenant)
			if err == nil {
				err = differences(compareSnapshots(before[tenant.ID], restored))
			}
			report.check(tenant.ID+": the restored backup reads as it did", err)
			_, err = placeOrder(ctx, tenant)
			report.check(tenant.ID+": the restored installation takes an order", err)
		}
	}
	return report, deployment.Stop()
}

// movesDuringUpgrade names the rows that are expected to move once a server
// runs: those of runs that had not ended, and queues of outgoing work.
func movesDuringUpgrade(before Tables) func(string, map[string]string) bool {
	unfinished := map[string]bool{}
	for id, row := range before["executions"] {
		if !terminal(row["status"]) {
			unfinished[id] = true
		}
	}
	return func(table string, row map[string]string) bool {
		switch table {
		case "executions":
			return unfinished[row["id"]]
		case "execution_node_runs", "execution_waits", "execution_plans":
			return unfinished[row["execution_id"]]
		case "outbound_events", "rate_limit_buckets":
			return true
		}
		return false
	}
}

// checkPending waits for every run the old release left unfinished, then
// checks what each did, and how often.
func checkPending(ctx context.Context, seeded *installation, before Tables, since time.Time) error {
	var errs []error
	for _, tenant := range seeded.Tenants {
		reply, err := newAPI("", "").send(ctx, http.MethodPost, tenant.ResumeURL, object{"approved": true})
		if err != nil {
			return err
		}
		if reply.Status/100 != 2 {
			errs = append(errs, fmt.Errorf("%s: resume: %d %s", tenant.ID, reply.Status, reply.text()))
		}
		// The page a person opens reads the mode, and a decision counts once.
		for _, step := range []struct {
			method string
			want   int
		}{{http.MethodGet, http.StatusOK}, {http.MethodPost, http.StatusOK}, {http.MethodPost, http.StatusConflict}} {
			var body any
			if step.method == http.MethodPost {
				body = object{"approved": true}
			}
			reply, err := newAPI("", "").send(ctx, step.method, tenant.DecisionURL, body, "Accept", "application/json")
			if err != nil {
				return err
			}
			if reply.Status != step.want || step.method == http.MethodGet && text(reply.JSON(), "mode") != "approval" {
				errs = append(errs, fmt.Errorf("%s: %s of an approval from before: %d %s, want %d", tenant.ID, step.method, reply.Status, reply.text(), step.want))
			}
		}
	}
	// A 0.1.0 worker process that is told to stop leaves the runs it held as
	// running, just as a killed one does, but may get to write some of them
	// down as cancelled; a 0.1.0 process that is API and worker in one writes
	// all of them down.
	abandoned, waiting := false, 0
	cancelled := map[string]int{}
	for id, row := range before["executions"] {
		for _, tenant := range seeded.Tenants {
			if row["status"] == "cancelled" && row["workflow_id"] == tenant.Workflows["slow"] {
				cancelled[tenant.ID]++
			}
		}
		if terminal(row["status"]) {
			continue
		}
		if row["status"] == "waiting" {
			waiting++
		}
		abandoned = abandoned || row["status"] == "running"
		tenant := seeded.Tenants[0]
		if row["tenant_id"] == seeded.Tenants[1].ID {
			tenant = seeded.Tenants[1]
		}
		run, err := finished(ctx, tenant, id)
		if err == nil {
			err = expectStatus(run, "succeeded")
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	if want := 4 * len(seeded.Tenants); waiting != want {
		errs = append(errs, fmt.Errorf("%d runs were waiting when the old release ended, want %d: this machine took longer than the %ds they wait", waiting, want, reminderWait))
	}
	for _, name := range []string{"reminder", "limited"} {
		for _, tenant := range seeded.Tenants {
			if after := seeded.Stub.Arrived(name, tenant.ID).Sub(since); after < reminderWait*time.Second {
				errs = append(errs, fmt.Errorf("%s: %s went on after %s, want %ds", tenant.ID, name, after, reminderWait))
			}
		}
	}
	// The decision reaches the workflow as a yes. Nobody answered the one with a
	// limit, which goes on with what its node was given.
	for name, suffix := range map[string]string{"reminder": "", "approval": "", "decision": ":true", "limited": ""} {
		want := map[string]int{seeded.Tenants[0].ID + suffix: 1, seeded.Tenants[1].ID + suffix: 1}
		if calls := seeded.Stub.Calls(name); !maps.Equal(calls, want) {
			errs = append(errs, fmt.Errorf("%s ran for %v, want %v", name, calls, want))
		}
	}
	interrupted := 0
	started, done := seeded.Stub.Calls("slow"), seeded.Stub.Calls("slow-done")
	for _, tenant := range seeded.Tenants {
		count, err := slowJobs(tenant.ID, started, done, cancelled[tenant.ID], abandoned)
		interrupted += count
		errs = append(errs, err)
	}
	if interrupted > 8 {
		errs = append(errs, fmt.Errorf("%d slow jobs were interrupted, more than the workers could hold", interrupted))
	}
	fmt.Printf("  %d runs were in a worker's hands when the old release ended\n", interrupted)
	return errors.Join(errs...)
}

// slowJobs holds the calls of a tenant's slow jobs against what the old
// release left behind, and counts the jobs it was working on when it ended.
//
// Every slow job reaches its second call once. A cancelled one never does; an
// abandoned one runs again from its start when its lease has run out, so its
// first call may have happened twice, and the second as well when the kill
// came between that call and the write that records it.
func slowJobs(tenant string, started, done map[string]int, cancelled int, abandoned bool) (int, error) {
	var errs []error
	interrupted, unfinished := 0, 0
	for index := range queuedRuns {
		key := fmt.Sprintf("%s-%d", tenant, index)
		switch {
		case started[key] == 1 && done[key] == 1:
		case abandoned && started[key] == 2 && (done[key] == 1 || done[key] == 2):
			interrupted++
		case started[key] == 1 && done[key] == 0 && unfinished < cancelled:
			interrupted++
			unfinished++
		default:
			errs = append(errs, fmt.Errorf("slow job %s: started %d times, finished %d times", key, started[key], done[key]))
		}
	}
	return interrupted, errors.Join(errs...)
}

func placeOrder(ctx context.Context, tenant *Tenant) (object, error) {
	reply, err := deliver(ctx, tenant, "orders", order("after@example.com"), "X-Api-Key", credentialSecret)
	if err != nil {
		return nil, err
	}
	got := reply.JSON()
	if got["total"] != 25.0 || got["charged"] != true || got["region"] != "id-jkt" {
		return got, fmt.Errorf("orders answered %s", reply.text())
	}
	return got, nil
}

// checkAccess uses everything a host or a person kept from before.
func checkAccess(ctx context.Context, report *Report, tenant *Tenant) {
	bound := newAPI(tenant.Client.base, tenant.WorkflowKey)
	_, err := bound.call(ctx, http.MethodGet, "/workflows/"+tenant.Workflows["orders"], nil)
	if err == nil {
		if reply, other := bound.send(ctx, http.MethodGet, "/api/v1/workflows/"+tenant.Workflows["batch"], nil); other != nil || reply.Status/100 == 2 {
			err = fmt.Errorf("the key bound to one workflow read another: %d %w", reply.Status, other)
		}
	}
	report.check(tenant.ID+": the workflow-bound API key still opens its workflow only", err)

	person := newAPI(tenant.Client.base, "")
	person.header.Set("Cookie", tenant.SessionCookie)
	me, err := person.call(ctx, http.MethodGet, "/auth/me", nil)
	if err == nil && !strings.Contains(fmt.Sprint(me), tenant.UserEmail) {
		err = fmt.Errorf("auth/me answered %v", me)
	}
	report.check(tenant.ID+": a session signed in before the upgrade is still signed in", err)
	_, err = login(ctx, tenant.Client.base, tenant.UserEmail, tenant.UserPassword)
	report.check(tenant.ID+": the password still signs in", err)

	frame := newAPI(tenant.Client.base, "")
	frame.header.Set("X-KilasFlow-Embed", tenant.EmbedToken)
	frame.header.Set("Origin", embedOrigin)
	path := "/workflows/" + tenant.Workflows["orders"]
	document, err := frame.call(ctx, http.MethodGet, path, nil)
	if err == nil && text(document, "id") != tenant.Workflows["orders"] {
		err = fmt.Errorf("the embed session read %v", document)
	}
	if err == nil {
		if reply, other := frame.send(ctx, http.MethodGet, "/api/v1/workflows/"+tenant.Workflows["batch"], nil); other != nil || reply.Status/100 == 2 {
			err = fmt.Errorf("the embed session read another workflow: %d %w", reply.Status, other)
		}
	}
	report.check(tenant.ID+": an embed token minted before the upgrade still opens its workflow only", err)
	// The browser loads the frame's page without the token, which reaches the
	// frame by message.
	page, err := newAPI(tenant.Client.base, "").send(ctx, http.MethodGet, "/embed/workflows/"+tenant.Workflows["orders"], nil)
	if err == nil && page.Status != http.StatusOK {
		err = fmt.Errorf("%d %s", page.Status, page.text())
	}
	report.check(tenant.ID+": the embed page loads", err)

	replayed, err := tenant.Client.call(ctx, http.MethodPost, "/workflows/"+tenant.Workflows["chat"]+"/run",
		object{"input": object{"chatInput": "once"}}, "Idempotency-Key", tenant.IdempotencyKey)
	if err == nil && text(replayed, "id") != tenant.IdempotentRun {
		err = fmt.Errorf("the replay answered run %s, the first call %s", text(replayed, "id"), tenant.IdempotentRun)
	}
	report.check(tenant.ID+": an idempotency key used before the upgrade replays", err)
}

// checkBehaviour runs every seeded workflow once more, by the address or the
// call it had before.
func checkBehaviour(ctx context.Context, report *Report, seeded *installation, tenant *Tenant) {
	stub := seeded.Stub
	rowsBefore, err := countRows(ctx, tenant)
	if err == nil {
		_, err = placeOrder(ctx, tenant)
	}
	if err == nil {
		var rowsAfter int
		if rowsAfter, err = countRows(ctx, tenant); err == nil && rowsAfter != rowsBefore+1 {
			err = fmt.Errorf("the data table went from %d to %d rows", rowsBefore, rowsAfter)
		}
	}
	report.check(tenant.ID+": the order webhook answers, with its credential, variable and data table", err)

	refused, err := newAPI(tenant.Client.base, "").send(ctx, http.MethodPost, tenant.Webhooks["orders"], order("x@example.com"), "X-Api-Key", "wrong")
	if err == nil && refused.Status != http.StatusUnauthorized && refused.Status != http.StatusForbidden {
		err = fmt.Errorf("a wrong key was answered %d", refused.Status)
	}
	report.check(tenant.ID+": the order webhook still refuses a wrong key", err)

	big, err := deliver(ctx, tenant, "route", object{"size": 11})
	if err == nil && big.JSON()["route"] != "big" {
		err = fmt.Errorf("answered %s", big.text())
	}
	report.check(tenant.ID+": IF routes as it did", err)

	revision, err := newAPI(tenant.Client.base, "").send(ctx, http.MethodGet, tenant.Webhooks["revisions"], nil)
	if err == nil && revision.JSON()["revision"] != "one" {
		err = fmt.Errorf("answered %s, want the published revision", revision.text())
	}
	report.check(tenant.ID+": the published revision runs, not the newer draft", err)

	form, err := newAPI(tenant.Client.base, "").send(ctx, http.MethodGet, tenant.Webhooks["form"], nil)
	if err == nil && (form.Status != http.StatusOK || !strings.Contains(string(form.Body), "Sign up "+tenant.ID)) {
		err = fmt.Errorf("%d %s", form.Status, form.text())
	}
	report.check(tenant.ID+": the hosted form loads", err)

	report.check(tenant.ID+": a signed WAHA delivery runs", oneMore(ctx, stub, "waha", func() error {
		return deliverWaha(ctx, tenant, "after-upgrade")
	}))
	report.check(tenant.ID+": a host event runs", oneMore(ctx, stub, "event", func() error {
		_, err := tenant.Client.call(ctx, http.MethodPost, "/events", object{"type": "order.created", "eventId": "evt-after", "payload": object{"id": 8}})
		return err
	}))
	report.check(tenant.ID+": a failing run starts its error workflow", oneMore(ctx, stub, "error", func() error {
		_, err := deliver(ctx, tenant, "failing", object{"sku": "B-2"})
		return err
	}))
	// A schedule fires on the minute, so at most one minute from now. The run itself may
	// take a while on a slow machine.
	scheduled := len(stub.Calls("schedule-" + tenant.ID))
	report.check(tenant.ID+": the schedule fires", eventually(ctx, 100*time.Second, func() error {
		if now := len(stub.Calls("schedule-" + tenant.ID)); now <= scheduled {
			return fmt.Errorf("%d runs, as before", now)
		}
		return nil
	}))
	for _, name := range []string{"batch", "export", "parent", "chat"} {
		run, err := manualRun(ctx, tenant, name, object{"chatInput": "halo"})
		if err == nil {
			err = expectStatus(run, "succeeded")
		}
		report.check(tenant.ID+": "+name+" runs", err)
	}
	report.check(tenant.ID+": saving, publishing and restoring an old workflow works", editOldWorkflow(ctx, tenant))
	report.check(tenant.ID+": deactivating removes the webhook the old release registered at WAHA", func() error {
		registered := len(stub.Webhooks("default"))
		if registered == 0 {
			return errors.New("the old release registered nothing")
		}
		if _, err := tenant.Client.call(ctx, http.MethodPost, "/workflows/"+tenant.Workflows["whatsapp"]+"/deactivate", nil); err != nil {
			return err
		}
		if left := len(stub.Webhooks("default")); left != registered-1 {
			return fmt.Errorf("%d webhooks are left of %d", left, registered)
		}
		return nil
	}())
}

func countRows(ctx context.Context, tenant *Tenant) (int, error) {
	reply, err := tenant.Client.send(ctx, http.MethodGet, "/api/v1/datastores/"+tenant.Notes+"/rows/export", nil)
	if err != nil || reply.Status != http.StatusOK {
		return 0, fmt.Errorf("export: %d %w", reply.Status, err)
	}
	reply, err = tenant.Client.send(ctx, http.MethodGet, "/api/v1/datastores/"+tenant.Datastore+"/rows/export", nil)
	return strings.Count(string(reply.Body), "@example.com") + strings.Count(string(reply.Body), "Brien"), err
}

// oneMore runs act and waits for one more call under name.
func oneMore(ctx context.Context, stub *Stub, name string, act func() error) error {
	total := func() int {
		sum := 0
		for _, count := range stub.Calls(name) {
			sum += count
		}
		return sum
	}
	before := total()
	if err := act(); err != nil {
		return err
	}
	return eventually(ctx, 20*time.Second, func() error {
		if now := total(); now != before+1 {
			return fmt.Errorf("%d calls after %d", now, before)
		}
		return nil
	})
}

// editOldWorkflow saves a workflow the old release wrote, publishes the new
// revision, and goes back to the first one.
func editOldWorkflow(ctx context.Context, tenant *Tenant) error {
	path := "/workflows/" + tenant.Workflows["revisions"]
	current, err := tenant.Client.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	latest, _ := current["latestVersion"].(object)
	body, _ := latest["document"].(object)
	nodes := list(body, "nodes")
	if len(nodes) != 2 {
		return fmt.Errorf("the latest revision has %d nodes, want 2", len(nodes))
	}
	nodes[1]["parameters"] = object{"assignments": object{"revision": "four"}}
	saved, err := tenant.Client.call(ctx, http.MethodPut, path, object{
		"schemaVersion": 1, "name": body["name"], "settings": body["settings"], "nodes": nodes, "connections": body["connections"], "tags": []string{"billing"},
	})
	if err != nil {
		return err
	}
	answers := func(want string) error {
		reply, err := newAPI(tenant.Client.base, "").send(ctx, http.MethodGet, tenant.Webhooks["revisions"], nil)
		if err == nil && reply.JSON()["revision"] != want {
			err = fmt.Errorf("the webhook answered %s, want revision %s", reply.text(), want)
		}
		return err
	}
	latest, _ = saved["latestVersion"].(object)
	newest := text(latest, "id")
	if _, err := tenant.Client.call(ctx, http.MethodPost, path+"/versions/"+newest+"/publish", object{"reason": "after the upgrade"}); err != nil {
		return err
	}
	if err := answers("four"); err != nil {
		return err
	}
	reply, err := tenant.Client.call(ctx, http.MethodGet, path+"/versions?limit=100", nil)
	if err != nil {
		return err
	}
	versions := list(reply, "items")
	if len(versions) == 0 {
		return fmt.Errorf("no versions listed: %v", sortedKeys(reply))
	}
	oldest := text(versions[len(versions)-1], "id")
	if _, err := tenant.Client.call(ctx, http.MethodPost, path+"/versions/"+oldest+"/publish", object{"reason": "back"}); err != nil {
		return err
	}
	return answers("one")
}

// checkNotifications waits until the receiver, down since the first event, has
// accepted every event the old release stored.
func checkNotifications(ctx context.Context, before Tables, stub *Stub) error {
	stored := before["outbound_events"]
	if len(stored) == 0 {
		return errors.New("the old release stored no event")
	}
	// A failed attempt is retried after 30 seconds doubled per failure. The slower the
	// machine, the longer the receiver was down, and the next one may be 8 minutes off.
	return eventually(ctx, 9*time.Minute, func() error {
		accepted := stub.Notified()
		missing := 0
		for id := range stored {
			if accepted[id] == 0 {
				missing++
			}
		}
		if missing > 0 {
			return fmt.Errorf("%d of %d events were not delivered", missing, len(stored))
		}
		return nil
	})
}

var logLine = regexp.MustCompile(`level=(ERROR|WARN) msg=("[^"]*"|\S+)`)

// expectedWarnings are how the lines begin that the seeded workflows cause on
// purpose, or a PostgreSQL without pgvector, or a tool that runs as root.
var expectedWarnings = []string{`"execution finished"`, `"http request"`, `"notification delivery failed"`, `"vector store unavailable"`, `"skipped a vector migration`, `"tenants are granted node types`, `"this server runs as root`}

func scanLogs(deployment *Deployment, binary string) error {
	paths, err := filepath.Glob(filepath.Join(deployment.Dir, "*-"+filepath.Base(binary)+"-*.log"))
	if err != nil {
		return err
	}
	var errs []error
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
	lines:
		for line := range strings.Lines(string(content)) {
			if strings.HasPrefix(line, "panic:") || strings.Contains(line, "DATA RACE") {
				errs = append(errs, errors.New(strings.TrimSpace(line)))
			}
			match := logLine.FindStringSubmatch(line)
			if match == nil {
				continue
			}
			if match[1] == "WARN" {
				for _, expected := range expectedWarnings {
					if strings.HasPrefix(match[2], expected) {
						continue lines
					}
				}
			}
			errs = append(errs, errors.New(strings.TrimSpace(line)))
			if len(errs) > 10 {
				return errors.Join(errs...)
			}
		}
	}
	return errors.Join(errs...)
}

var refusal = regexp.MustCompile(`database is at schema version (\d+) but this build of kilasflow knows migrations only up to (\d+)`)

func checkRefusal(ctx context.Context, options upgradeOptions, deployment *Deployment) error {
	before, err := deployment.readTables(ctx)
	if err != nil {
		return err
	}
	err = deployment.Start(ctx, options.Old)
	if err == nil {
		_ = deployment.Stop()
		return errors.New("the old release started on the new database")
	}
	match := refusal.FindStringSubmatch(err.Error())
	if match == nil {
		return fmt.Errorf("refused with something else: %w", err)
	}
	if known, _ := strconv.Atoi(match[2]); known != 38 {
		return fmt.Errorf("the old release knows %d migrations, want 38: is it 0.1.0?", known)
	}
	deployment.Kill()
	after, err := deployment.readTables(ctx)
	if err != nil {
		return err
	}
	// Both ways round, so that something added shows as well.
	all := func(string, map[string]string) bool { return false }
	return differences(append(compareTables(before, after, all), compareTables(after, before, all)...))
}

// takePictures photographs the dashboard as a signed-in user sees it.
func takePictures(ctx context.Context, options upgradeOptions, tenant *Tenant, when string) error {
	if options.Pictures == "" {
		return nil
	}
	if err := os.MkdirAll(options.Pictures, 0o755); err != nil {
		return err
	}
	cookie, err := login(ctx, tenant.Client.base, tenant.UserEmail, tenant.UserPassword)
	if err != nil {
		return err
	}
	page, err := tenant.Client.call(ctx, http.MethodGet, "/executions?status=succeeded&workflowId="+tenant.Workflows["orders"], nil)
	if err != nil {
		return err
	}
	runs := list(page, "items")
	if len(runs) == 0 {
		return errors.New("no finished order to show")
	}
	cmd := exec.CommandContext(ctx, "node", "e2e/resilience/pictures.mjs")
	cmd.Env = append(os.Environ(), "BASE_URL="+tenant.Client.base, "COOKIE="+cookie, "WORKFLOW="+tenant.Workflows["orders"],
		"EXECUTION="+text(runs[0], "id"), "DATASTORE="+tenant.Datastore, "OUT="+filepath.Join(options.Pictures, when))
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pictures: %w: %s", err, output)
	}
	return nil
}

func runOldSDK(ctx context.Context, options upgradeOptions, seeded *installation) error {
	tenant := seeded.Tenants[0]
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "e2e/resilience/sdk-0.1.0.mjs", options.SDK)
	cmd.Env = append(os.Environ(),
		"KILASFLOW_URL="+tenant.Client.base, "KILASFLOW_API_KEY="+tenant.Client.token, "KILASFLOW_OPERATOR_KEY="+seeded.OperatorKey,
		"WORKFLOW_ID="+tenant.Workflows["orders"], "RUN_WORKFLOW_ID="+tenant.Workflows["chat"], "DATASTORE_ID="+tenant.Datastore,
		"EMBED_ORIGIN="+embedOrigin, "TENANT_ID="+tenant.ID)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w\n%s", err, output)
	}
	fmt.Printf("        %s\n", strings.TrimSpace(string(output)))
	return nil
}
