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
	signIn        SignIn
}

// NewLimited puts a server's own ceilings in front of a runner.
func NewLimited(runner Runner, tenants []string, maxPermission Permission, limits Limits, signIn SignIn) *Limited {
	return &Limited{Runner: runner, tenants: tenants, maxPermission: maxPermission, limits: limits, signIn: signIn}
}

// Run implements Runner.
func (limited *Limited) Run(ctx context.Context, request Request, progress Progress) (Result, error) {
	if err := allow(request, limited.tenants, limited.maxPermission); err != nil {
		return Result{}, err
	}
	if err := limited.signIn.allow(request); err != nil {
		return Result{}, err
	}
	request.Limits = clamp(request.Limits, limited.limits)
	return limited.Runner.Run(ctx, request, progress)
}

// PurgeTenant implements Runner. A tenant that may not run agents has nothing on
// the runner, and its deletion does not wait for one.
func (limited *Limited) PurgeTenant(ctx context.Context, tenant string) error {
	if !allowed(tenant, limited.tenants) {
		return nil
	}
	return limited.Runner.PurgeTenant(ctx, tenant)
}

func allowed(tenant string, tenants []string) bool {
	return plainName(tenant) && (slices.Contains(tenants, "*") || slices.Contains(tenants, tenant))
}

// allow checks who asks for a run and how much it asks to be allowed.
func allow(request Request, tenants []string, ceiling Permission) error {
	if !allowed(request.Tenant, tenants) {
		return failf(CodeRefused, "this workspace may not run coding agents; the operator lists the ones that may in codingagent.tenants")
	}
	return Ceilings{Permission: ceiling}.checkAll(request.Permission)
}

// Ceilings are the most a server lets its agents do: every one, and one that
// uses a subscription. The node is held to them when it is saved, and the run
// again, since an operator may have lowered them since.
type Ceilings struct{ Permission, Subscription Permission }

// Check says why a permission is over its ceiling, or nil.
func (ceilings Ceilings) Check(permission Permission, subscription bool) error {
	if err := ceilings.checkAll(permission); err != nil || !subscription {
		return err
	}
	return ceilings.checkSubscription(permission)
}

func (ceilings Ceilings) checkAll(permission Permission) error {
	if !permission.Within(ceilings.Permission) {
		return failf(CodeRefused, "the permission %q is more than this server allows, which is %q (codingagent.max_permission)", permission, ceilings.Permission)
	}
	return nil
}

func (ceilings Ceilings) checkSubscription(permission Permission) error {
	if !permission.Within(ceilings.Subscription) {
		return failf(CodeRefused, "the permission %q is more than a run with a subscription may have here, which is %q: a command could read the sign-in (codingagent.subscription_max_permission)", permission, ceilings.Subscription)
	}
	return nil
}
