package nodes

import "github.com/kilaslab/kilas-flow/internal/safehttp"

// NewMicrosoftOutlookExecutorAt aims the Outlook executor at a stand-in for
// Microsoft Graph's v1.0 root.
func NewMicrosoftOutlookExecutorAt(policy safehttp.Policy, root string) *MicrosoftOutlookExecutor {
	return newMicrosoftOutlookExecutor(policy, root)
}

// OutlookMaxPages is the bound on the pages one listing reads.
const OutlookMaxPages = outlookMaxPages
