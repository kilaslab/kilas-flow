package cli

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// A person who saves a workflow in the editor sees a missing credential on the
// node, and the time of the next run beside the switch. An agent sees only the
// answer it gets, and tells its user what that says, and so does whoever saves from
// the command line. So the answer of a save says what would stop a run, and an agent's
// answer of a switch when it starts.

// addAgentNotes adds that to what a verb answered. It is a courtesy: whatever
// goes wrong here, the verb did what it was asked.
func addAgentNotes(ctx *Context) {
	absoluteAddresses(ctx)
	raw, ok := ctx.Data.(json.RawMessage)
	// An id alone, as --quiet prints it, has no room for a note.
	if !ok || resolveMode(ctx.Flags, ctx.Env.TTY) == modeQuiet {
		return
	}
	var saved struct {
		ID            string `json:"id"`
		LatestVersion struct {
			Document json.RawMessage `json:"document"`
		} `json:"latestVersion"`
	}
	switch ctx.Verb.Path {
	case "workflow create", "workflow update", "workflow activate":
		if json.Unmarshal(raw, &saved) != nil || len(saved.LatestVersion.Document) == 0 {
			return
		}
		for _, warning := range documentWarnings(ctx, saved.LatestVersion.Document) {
			if ctx.Env.agent {
				ctx.Warnings = append(ctx.Warnings, warning)
			} else {
				ctx.warn("%s", plainText(warning))
			}
		}
	}
	if ctx.Verb.Path != "workflow activate" || !ctx.Env.agent {
		return
	}

	var settings struct {
		Settings struct {
			Timezone string `json:"timezone"`
		} `json:"settings"`
	}
	_ = json.Unmarshal(saved.LatestVersion.Document, &settings)
	runs := nextRuns(ctx, saved.ID, settings.Settings.Timezone)
	var answer map[string]json.RawMessage
	if len(runs) == 0 || json.Unmarshal(raw, &answer) != nil {
		return
	}
	answer["nextRuns"], _ = json.Marshal(runs)
	if encoded, err := json.Marshal(answer); err == nil {
		ctx.Data = json.RawMessage(encoded)
	}
}

// documentWarnings is what the server says would stop a run of a document that
// is good enough to save.
func documentWarnings(ctx *Context, document json.RawMessage) []string {
	// The stored document names its own id, which a document that is sent doesn't.
	source, err := workflowDocumentOf(document)
	if err != nil {
		return nil
	}
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodPost, apiPath("/workflows/validate"), nil, nil, source.document)
	if err != nil {
		return nil
	}
	var verdict struct {
		Warnings []struct {
			Reason string `json:"reason"`
		} `json:"warnings"`
	}
	if json.Unmarshal(resp.Body, &verdict) != nil {
		return nil
	}
	reasons := make([]string, 0, len(verdict.Warnings))
	for _, warning := range verdict.Warnings {
		reasons = append(reasons, warning.Reason)
	}

	return reasons
}

type nextRun struct {
	NodeID string `json:"nodeId,omitempty"`
	At     string `json:"at"`
}

// nextRuns is when each schedule of a workflow starts it next, in the
// workflow's own time zone.
func nextRuns(ctx *Context, workflowID, timezone string) []nextRun {
	zone, err := time.LoadLocation(timezone)
	if err != nil {
		zone = time.UTC
	}
	var runs []nextRun
	_ = ctx.walkPages("/schedules", url.Values{}, func(item json.RawMessage) bool {
		var schedule struct {
			WorkflowID string     `json:"workflowId"`
			NodeID     string     `json:"nodeId"`
			Active     bool       `json:"active"`
			NextRunAt  *time.Time `json:"nextRunAt"`
		}
		if json.Unmarshal(item, &schedule) == nil && schedule.WorkflowID == workflowID && schedule.Active && schedule.NextRunAt != nil {
			runs = append(runs, nextRun{NodeID: schedule.NodeID, At: schedule.NextRunAt.In(zone).Format(time.RFC3339)})
		}

		return len(runs) < 10
	})

	return runs
}

// absoluteAddresses completes the addresses a workflow is called at, which the
// API gives from the root of its own server. A person sees them whole in the
// editor; an agent passes on what it reads.
func absoluteAddresses(ctx *Context) {
	if !slices.Contains([]string{"workflow webhooks", "endpoint list", "endpoint host get", "workflow staging get", "workflow staging set"}, ctx.Verb.Path) {
		return
	}
	base, err := url.Parse(editorBase(ctx))
	if !ctx.Env.overMCP || err != nil || base.Host == "" {
		return
	}
	encoded, err := json.Marshal(ctx.Data)
	if err != nil {
		return
	}
	var answer map[string]any
	if json.Unmarshal(encoded, &answer) != nil {
		return
	}
	complete := func(held map[string]any, field string) {
		if address, ok := held[field].(string); ok && strings.HasPrefix(address, "/") && !strings.HasPrefix(address, "//") {
			held[field] = base.Scheme + "://" + base.Host + address
		}
	}
	complete(answer, "baseUrl")
	for _, list := range []string{"items", "endpoints"} {
		items, _ := answer[list].([]any)
		for _, item := range items {
			if held, ok := item.(map[string]any); ok {
				complete(held, "url")
			}
		}
	}
	ctx.Data = answer
}
