package agentmcp

import (
	"strconv"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/auth"
)

// A few workspaces with all their calls open leave room for the others.
func TestBusyWorkspacesLeaveRoomForOthers(t *testing.T) {
	e := &endpoint{keys: map[string]int{}, tenants: map[string]int{}}
	caller := func(tenant string, call int) auth.Principal {
		return auth.Principal{TenantID: tenant, KeyID: tenant + strconv.Itoa(call/callsPerKey)}
	}
	open := 0
	for _, tenant := range []string{"a", "b", "c", "d"} {
		for call := range callsPerTenant {
			if e.enter(caller(tenant, call)) == nil {
				open++
			}
		}
	}
	if open < callsBeforeSharing || open > callsBeforeSharing+callsWhenBusy {
		t.Errorf("four busy workspaces have %d calls open", open)
	}
	for call := range callsWhenBusy {
		if refusal := e.enter(caller("quiet", call)); refusal != nil {
			t.Errorf("call %d of a quiet workspace: %s", call, refusal.Message)
		}
	}
	if e.enter(caller("quiet", callsWhenBusy)) == nil {
		t.Error("a workspace got more than its share of a busy server")
	}
	for call := range callsWhenBusy {
		e.leave(caller("quiet", call))
	}
	if e.tenants["quiet"] != 0 || e.all != open {
		t.Errorf("left behind: %d, %d", e.tenants["quiet"], e.all)
	}
}
