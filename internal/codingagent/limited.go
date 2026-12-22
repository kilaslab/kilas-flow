package codingagent

import (
	"context"
	"slices"
)

// Limited holds a runner on another machine to what this server's own operator
// decided. The runner checks its own settings too; the two may be different
// people's.
type Limited struct {
	Runner
	tenants       []string
	maxPermission Permission
	limits        Limits
}

// NewLimited puts a server's own ceilings in front of a runner.
func NewLimited(runner Runner, tenants []string, maxPermission Permission, limits Limits) *Limited {
	return &Limited{Runner: runner, tenants: tenants, maxPermission: maxPermission, limits: limits}
}

// Run implements Runner.
func (limited *Limited) Run(ctx context.Context, request Request, progress Progress) (Result, error) {
	if err := allow(request, limited.tenants, limited.maxPermission); err != nil {
		return Result{}, err
	}
	request.Limits = clamp(request.Limits, limited.limits)
	return limited.Runner.Run(ctx, request, progress)
}

// allow checks who asks for a run and how much it asks to be allowed.
func allow(request Request, tenants []string, ceiling Permission) error {
	if !plainName(request.Tenant) || (!slices.Contains(tenants, "*") && !slices.Contains(tenants, request.Tenant)) {
		return failf(CodeRefused, "this workspace may not run coding agents; the operator lists the ones that may in codingagent.tenants")
	}
	if !request.Permission.Within(ceiling) {
		return failf(CodeRefused, "the permission %q is more than this server allows, which is %q (codingagent.max_permission)", request.Permission, ceiling)
	}
	return nil
}
