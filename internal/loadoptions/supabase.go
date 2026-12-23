package loadoptions

import (
	"context"
	"fmt"
	"net/http"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// SupabaseProjectsLoader lists the projects of a connected Supabase account,
// valued by project reference.
const SupabaseProjectsLoader = "supabase.projects"

// RegisterSupabase installs the loader behind the Supabase node's project
// picker.
func RegisterSupabase(resolver *Resolver) error {
	return registerSupabase(resolver, nil)
}

func registerSupabase(resolver *Resolver, client *http.Client) error {
	if resolver == nil {
		return fmt.Errorf("an options resolver is required")
	}
	return resolver.RegisterInternal(SupabaseProjectsLoader, supabaseProjects(credentials.NewSupabaseManagement(resolver.policy, client)))
}

func supabaseProjects(management *credentials.SupabaseManagement) InternalLoader {
	return func(ctx context.Context, scope Scope) (Result, error) {
		if scope.Credential == nil {
			return Result{}, fmt.Errorf("this field needs a connected Supabase account before it can be filled in")
		}
		projects, err := management.Projects(ctx, scope.Credential.Record, scope.Credential.Fields)
		if err != nil {
			return Result{}, err
		}
		options := make([]Option, 0, len(projects))
		for _, project := range projects {
			label := project.Name
			if label == "" {
				label = project.Ref
			}
			if project.Region != "" {
				label += " (" + project.Region + ")"
			}
			if project.Unavailable() != "" {
				label += ", paused or removed"
			}
			options = append(options, Option{Label: label, Value: project.Ref})
		}
		if len(options) == 0 {
			return Result{Options: options, Reason: "the connected Supabase account has no projects"}, nil
		}
		return Result{Options: options}, nil
	}
}
