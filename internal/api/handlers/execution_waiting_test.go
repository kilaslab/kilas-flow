package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// The engine is what answers the waiting lookup in a real server. If its
// signature drifted from the handler's, the type assertion in Get would fail
// silently and every waiting execution would lose its links.
var _ waitingLinker = (*engine.Service)(nil)

type waitingController struct {
	record execution.Record
	links  engine.ResumeLinks
}

func (controller *waitingController) Wake() {}

func (controller *waitingController) Get(context.Context, repository.TenantScope, string) (execution.Record, error) {
	return controller.record, nil
}

func (controller *waitingController) Cancel(context.Context, repository.TenantScope, string) (execution.Record, error) {
	return controller.record, nil
}

func (controller *waitingController) WaitingLinks(context.Context, repository.TenantScope, string) (engine.ResumeLinks, bool) {
	return controller.links, true
}

// A timer wait answers with when it resumes and no approval page: there is no
// decision to record, and the page offered Approve and Reject buttons anyway.
func TestAWaitingTimerExecutionAnswersWithItsResumeTimeAndNoApprovalPage(t *testing.T) {
	resumeAt := time.Date(2026, 9, 23, 10, 5, 0, 0, time.UTC)
	controller := &waitingController{
		record: execution.Record{
			ID: "exec-timer", WorkflowID: "wf-1", WorkflowVersionID: "wfv-1",
			Status: execution.StatusWaiting, Trigger: execution.TriggerManual,
		},
		links: engine.ResumeLinks{ResumeURL: "/resume/tok", ResumeMethod: "POST", ResumeAt: &resumeAt},
	}
	handler := NewExecutions(controller, nil, nil, nil, nil)
	output, err := handler.Get(context.Background(), &getExecutionInput{Data: true, ID: "exec-timer"})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	encoded, err := json.Marshal(output.Body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &body); err != nil {
		t.Fatalf("decode %s: %v", encoded, err)
	}
	if _, ok := body["approvalUrl"]; ok {
		t.Errorf("body = %s, want no approvalUrl for a timer wait", encoded)
	}
	if got := strings.Trim(string(body["resumeAt"]), `"`); got != "2026-09-23T10:05:00Z" {
		t.Errorf("resumeAt = %s, want the timer's deadline", body["resumeAt"])
	}
	if got := strings.Trim(string(body["resumeUrl"]), `"`); got != "/resume/tok" {
		t.Errorf("resumeUrl = %s, want the machine resume link", body["resumeUrl"])
	}
	if got := strings.Trim(string(body["resumeMethod"]), `"`); got != "POST" {
		t.Errorf("resumeMethod = %s, want the method the link takes", body["resumeMethod"])
	}

	// An approval wait links its page and has no resume time of its own.
	controller.links = engine.ResumeLinks{ResumeURL: "/resume/tok", ApprovalURL: "/approve/tok"}
	output, err = handler.Get(context.Background(), &getExecutionInput{Data: true, ID: "exec-timer"})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if output.Body.ApprovalURL != "/approve/tok" || output.Body.ResumeAt != nil {
		t.Errorf("approval wait = (%q, %v), want the approval page and no resume time", output.Body.ApprovalURL, output.Body.ResumeAt)
	}
}

// An embed session and a scoped key read that a run waits and until when, but
// not the links that answer the wait: they work for whoever holds them, and
// neither caller may answer one. The tenant's own key and a signed-in person
// read them.
func TestAConfinedCallerReadsAWaitWithoutItsLinks(t *testing.T) {
	key := func(workflowID string, scopes ...embed.Scope) context.Context {
		return auth.WithPrincipal(context.Background(), auth.Principal{
			TenantID: "tenant-a", KeyID: "key-1", Kind: auth.KindAPIKey, Scopes: scopes, WorkflowID: workflowID,
		})
	}
	for name, test := range map[string]struct {
		ctx       context.Context
		wantLinks bool
	}{
		"embed session":             {ctx: embedded(t, ada())},
		"key bound to a workflow":   {ctx: key("wf-1", embed.ScopeRead, embed.ScopeRun)},
		"tenant-wide scoped key":    {ctx: key("", embed.ScopeRead, embed.ScopeRun)},
		"the tenant's own key":      {ctx: key(""), wantLinks: true},
		"a signed-in person":        {ctx: auth.WithPrincipal(context.Background(), auth.Principal{TenantID: "tenant-a", UserID: "user-1", Kind: auth.KindSession}), wantLinks: true},
		"an installation with none": {ctx: context.Background(), wantLinks: true},
	} {
		t.Run(name, func(t *testing.T) {
			resumeAt := time.Date(2026, 9, 23, 10, 5, 0, 0, time.UTC)
			controller := &waitingController{
				record: execution.Record{ID: "exec-1", WorkflowID: "wf-1", Status: execution.StatusWaiting, Trigger: execution.TriggerManual},
				links:  engine.ResumeLinks{ResumeURL: "/resume/tok", ApprovalURL: "/approve/tok", ResumeAt: &resumeAt, ChatWait: true, ChatMessage: "Which size?", Question: "Refund 40?"},
			}
			output, err := NewExecutions(controller, nil, nil, fixedTenant("tenant-a"), nil).Get(test.ctx, &getExecutionInput{Data: true, ID: "exec-1"})
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			encoded, err := json.Marshal(output.Body)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if test.wantLinks {
				if output.Body.ResumeURL != "/resume/tok" || output.Body.ApprovalURL != "/approve/tok" {
					t.Errorf("body = %s, want both links", encoded)
				}
			} else if strings.Contains(string(encoded), "/tok") {
				t.Errorf("body = %s, want no link that answers the wait", encoded)
			}
			if output.Body.ResumeAt == nil || output.Body.WaitingChatMessage == nil {
				t.Errorf("resumeAt = %v, waitingChatMessage = %v, want both kept", output.Body.ResumeAt, output.Body.WaitingChatMessage)
			}
			if output.Body.WaitingQuestion != "Refund 40?" {
				t.Errorf("waitingQuestion = %q, want what the person is asked", output.Body.WaitingQuestion)
			}
		})
	}
}
