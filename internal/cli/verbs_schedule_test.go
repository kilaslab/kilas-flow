package cli

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestScheduleListReadsAPage(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/schedules": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Next-Cursor", "cur_2")
			_, _ = io.WriteString(w, `[{"id":"sch_1","workflowId":"wf_1","cron":"0 * * * *","active":true,"createdAt":"2026-09-20T10:00:00Z","updatedAt":"2026-09-20T10:00:00Z"}]`)
		},
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"schedule", "list", "--url", srv.URL, "--limit", "5", "--cursor", "cur_1", "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	call := api.last(t)
	if call.Method != http.MethodGet || call.Path != apiPrefix+"/schedules" {
		t.Fatalf("call = %+v, want GET %s", call, apiPrefix+"/schedules")
	}
	for _, want := range []string{"limit=5", "cursor=cur_1"} {
		if !strings.Contains(call.Query, want) {
			t.Errorf("query %q is missing %s", call.Query, want)
		}
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["count"] != float64(1) || data["nextCursor"] != "cur_2" {
		t.Fatalf("data = %v, want the page", data)
	}
	if meta, _ := doc["meta"].(map[string]any); meta["operation"] != "list-schedules" {
		t.Fatalf("meta.operation = %v, want list-schedules", meta["operation"])
	}
}

func TestScheduleVerbsSendTheirOperation(t *testing.T) {
	const listing = `[{"id":"sch_1","workflowId":"wf_1","cron":"0 9 * * *","active":false},{"id":"sch_2","workflowId":"wf_1","cron":"5 5 * * *","active":true}]`
	for name, test := range map[string]struct {
		args                []string
		method, path, query string
		body                string
		requests            int
	}{
		"create": {
			args:   []string{"create", "wf_1", "--cron", "0 9 * * *", "--node", "trigger"},
			method: http.MethodPost, path: "/schedules", body: `{"workflowId":"wf_1","nodeId":"trigger","cron":"0 9 * * *","active":true}`, requests: 1,
		},
		"create paused": {
			args:   []string{"create", "wf_1", "--cron", "0 9 * * *", "--active", "false"},
			method: http.MethodPost, path: "/schedules", body: `{"workflowId":"wf_1","cron":"0 9 * * *","active":false}`, requests: 1,
		},
		"update both": {
			args:   []string{"update", "sch_1", "--cron", "0 8 * * *", "--active", "true"},
			method: http.MethodPut, path: "/schedules/sch_1", body: `{"cron":"0 8 * * *","active":true}`, requests: 1,
		},
		"pausing keeps the expression": {
			args:   []string{"update", "sch_2", "--active", "false"},
			method: http.MethodPut, path: "/schedules/sch_2", body: `{"cron":"5 5 * * *","active":false}`, requests: 2,
		},
		"a new expression keeps the state": {
			args:   []string{"update", "sch_1", "--cron", "0 8 * * *"},
			method: http.MethodPut, path: "/schedules/sch_1", body: `{"cron":"0 8 * * *","active":false}`, requests: 2,
		},
		"delete": {args: []string{"delete", "sch_1"}, method: http.MethodDelete, path: "/schedules/sch_1", requests: 1},
		"preview": {
			args:   []string{"preview", "--cron", "0 9 * * *", "--count", "2", "--locale", "id"},
			method: http.MethodGet, path: "/schedules/preview", query: "count=2&cron=0+9+%2A+%2A+%2A&locale=id", requests: 1,
		},
		"timezones": {args: []string{"timezones"}, method: http.MethodGet, path: "/schedules/timezones", requests: 1},
	} {
		t.Run(name, func(t *testing.T) {
			api := newRecordingAPI(map[string]http.HandlerFunc{
				apiPrefix + "/schedules": func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet {
						jsonBody(http.StatusOK, listing)(w, r)

						return
					}
					jsonBody(http.StatusCreated, `{"id":"sch_9"}`)(w, r)
				},
				apiPrefix + "/schedules/sch_1":     jsonBody(http.StatusOK, `{"id":"sch_1"}`),
				apiPrefix + "/schedules/sch_2":     jsonBody(http.StatusOK, `{"id":"sch_2"}`),
				apiPrefix + "/schedules/preview":   jsonBody(http.StatusOK, `{"nextRuns":["2026-12-22T09:00:00Z"]}`),
				apiPrefix + "/schedules/timezones": jsonBody(http.StatusOK, `{"timezones":["UTC","Asia/Jakarta"]}`),
			})
			routes := api.routesFor(t)
			routes[apiPrefix+"/auth/me"] = jsonBody(http.StatusOK, identityWithoutScopes)
			srv := stubAPI(t, routes)
			args := append([]string{"schedule"}, test.args...)
			args = append(args, "--url", srv.URL, "--token", "k", "--json")
			if code, _, stdout, _ := runCLI(t, Env{Args: append(args, "--yes"), Getenv: homeEnv(t.TempDir(), nil)}); code != ExitOK {
				t.Fatalf("exit = %d (stdout=%q)", code, stdout)
			}
			if len(api.calls) != test.requests {
				t.Fatalf("the verb made %d requests, want %d: %+v", len(api.calls), test.requests, api.calls)
			}
			call := api.calls[len(api.calls)-1]
			if call.Method != test.method || call.Path != apiPrefix+test.path || call.Query != test.query {
				t.Errorf("call = %+v, want %s %s?%s", call, test.method, test.path, test.query)
			}
			if test.body != "" {
				sameJSON(t, call.Body, test.body)
			}
		})
	}
}

func TestScheduleUpdateRefusesWhatItCannotDo(t *testing.T) {
	for name, test := range map[string]struct {
		args []string
		exit int
	}{
		"nothing to change":   {[]string{"update", "sch_1"}, ExitUsage},
		"an unknown state":    {[]string{"update", "sch_1", "--active", "yes"}, ExitUsage},
		"an unknown schedule": {[]string{"update", "sch_404", "--active", "false"}, ExitNotFound},
		"no expression":       {[]string{"create", "wf_1"}, ExitUsage},
	} {
		t.Run(name, func(t *testing.T) {
			api := newRecordingAPI(map[string]http.HandlerFunc{apiPrefix + "/schedules": jsonBody(http.StatusOK, `[]`)})
			routes := api.routesFor(t)
			routes[apiPrefix+"/auth/me"] = jsonBody(http.StatusOK, identityWithoutScopes)
			srv := stubAPI(t, routes)
			args := append(append([]string{"schedule"}, test.args...), "--url", srv.URL, "--token", "k", "--yes", "--json")
			if code, _, stdout, _ := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)}); code != test.exit {
				t.Errorf("exit = %d, want %d (stdout=%q)", code, test.exit, stdout)
			}
			for _, call := range api.calls {
				if call.Method != http.MethodGet {
					t.Errorf("the refused call wrote: %+v", call)
				}
			}
		})
	}
}

// A schedule runs a workflow with nobody there: each write needs the user's
// word and the tenant's own key.
func TestScheduleWritesAreGuarded(t *testing.T) {
	for _, args := range [][]string{
		{"schedule", "create", "wf_1", "--cron", "0 9 * * *"},
		{"schedule", "update", "sch_1", "--active", "false"},
		{"schedule", "delete", "sch_1"},
	} {
		api := newRecordingAPI(map[string]http.HandlerFunc{apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithScopes)})
		srv := stubAPI(t, api.routesFor(t))
		args = append(args, "--url", srv.URL, "--token", "k", "--json")

		code, _, stdout, _ := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)})
		if code != ExitRefused || envelopeFailure(envelope(t, stdout)) != confirmationCode || len(api.calls) != 0 {
			t.Errorf("%v without --yes: exit = %d, calls = %+v (stdout=%q)", args[:2], code, api.calls, stdout)
		}
		code, _, stdout, _ = runCLI(t, Env{Args: append(args, "--yes"), Getenv: homeEnv(t.TempDir(), nil)})
		if code != ExitRefused || envelopeFailure(envelope(t, stdout)) != scopeDeniedCode || len(api.calls) != 1 {
			t.Errorf("%v with a scoped token: exit = %d, calls = %+v (stdout=%q)", args[:2], code, api.calls, stdout)
		}
	}
}
