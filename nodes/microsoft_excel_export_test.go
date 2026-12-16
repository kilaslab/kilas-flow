package nodes

import "github.com/kilaslab/kilas-flow/internal/safehttp"

// NewMicrosoftExcelExecutorAt aims the Excel executor at a stand-in for
// Microsoft Graph.
func NewMicrosoftExcelExecutorAt(policy safehttp.Policy, root string) *MicrosoftExcelExecutor {
	return newMicrosoftExcelExecutor(policy, root)
}
