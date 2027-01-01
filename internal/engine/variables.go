package engine

import (
	"context"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// VariableSource supplies a tenant's variables, the `$vars` an execution reads.
// *repository.GORMVariableStore satisfies it.
type VariableSource interface {
	VariablesFor(ctx context.Context, tenant repository.TenantScope, staging bool) (map[string]any, error)
}

// variablesFor reads the tenant's variables for one execution.
//
// A failed read fails the run rather than running it with an empty `$vars`:
// a workflow that reads `$vars.API_BASE` and gets nothing would call the wrong
// place, or nowhere, and report success.
//
// What staging starts reads staging's values, at any depth: every workflow of
// the workspace knows a variable by the same name.
func (service *Service) variablesFor(ctx context.Context, tenantID string, staging bool) (map[string]any, error) {
	if service.variables == nil {
		return map[string]any{}, nil
	}
	variables, err := service.variables.VariablesFor(ctx, repository.TenantScope{ID: tenantID}, staging)
	if err != nil {
		return nil, fmt.Errorf("read the tenant's variables: %w", err)
	}
	return variables, nil
}

// rememberedVariables is the key a process remembers a tenant's variables by.
func rememberedVariables(tenantID string, staging bool) string {
	if staging {
		return tenantID + "\x00staging"
	}
	return tenantID
}
