package handlers

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// This file is the handler half of a workspace session (FEAT-7t0xks): an embed
// session minted for a host metadata folder, key=value, that may list the
// folder's workflows, read one, create one in it and duplicate one of them.
//
// The gate (workspacePermits in internal/api/middleware) decides which routes
// such a session reaches and with which scope. It cannot decide which
// workflows are in the folder — that needs the workflow's metadata, which
// only the store has — so each of the four handlers asks here:
//
//   - the list is narrowed to the folder whatever the request asked for;
//   - a read or a duplicate of a workflow outside the folder answers the same
//     404 an unknown id does, so a session cannot learn that an id exists;
//   - a create, and a duplicate's copy, are put in the folder server-side.
//
// The session sees none of a workflow's metadata, the folder pair included,
// exactly as every other embed session: the map is the host's.

// sessionWorkspace returns the folder the request's embed session is confined
// to, and false for every other caller.
func sessionWorkspace(ctx context.Context) (embed.Workspace, bool) {
	session, embedded := middleware.EmbedSessionFrom(ctx)
	if !embedded || session.Workspace == nil {
		return embed.Workspace{}, false
	}
	return *session.Workspace, true
}

// workspaceFilter is the list filter a workspace session is held to: its
// folder, and nothing the request adds.
//
// A metadata filter from the session is refused rather than combined with the
// folder's. Combining it would only ever narrow the list, but every answer
// would say whether a folder workflow carries a key the session is not shown:
// one request per guess reads the host's whole map back, flag by flag.
func workspaceFilter(folder embed.Workspace, requested []string) ([]repository.MetadataMatch, error) {
	if len(requested) > 0 {
		return nil, huma.Error403Forbidden("this workspace session cannot filter by host metadata: it lists the workflows of its own folder")
	}
	return []repository.MetadataMatch{{Key: folder.Key, Value: folder.Value}}, nil
}

// workspaceMember answers a workflow outside the caller's folder as not found.
// It answers nil for every caller that is not a workspace session.
func (handler *Workflows) workspaceMember(ctx context.Context, stored workflow.StoredWorkflow) error {
	folder, confined := sessionWorkspace(ctx)
	if !confined || folder.Contains(stored.Metadata) {
		return nil
	}
	return handler.problem(ctx, repository.ErrNotFound)
}

// folderMetadata is the metadata a workspace session's new workflow is created
// with: the folder pair and nothing else.
func folderMetadata(folder embed.Workspace) map[string]string {
	return map[string]string{folder.Key: folder.Value}
}
