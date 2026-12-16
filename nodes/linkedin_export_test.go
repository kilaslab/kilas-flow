package nodes

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// NewLinkedInExecutorAt aims the LinkedIn node at a stand-in for the API.
// uploadOrigin is the stand-in's scheme://host, which an upload address may
// then name besides LinkedIn's own hosts; empty keeps LinkedIn's alone.
func NewLinkedInExecutorAt(policy safehttp.Policy, root, uploadOrigin string) *LinkedInExecutor {
	executor := NewLinkedInExecutor(policy)
	executor.root = strings.TrimRight(root, "/")
	executor.uploadOrigin = uploadOrigin
	return executor
}

// CheckUploadAddress reports whether the node would send the token to an
// upload address LinkedIn handed out.
func (executor *LinkedInExecutor) CheckUploadAddress(raw string) error {
	_, err := executor.uploadTarget(raw)
	return err
}
