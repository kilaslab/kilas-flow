package n8n

import (
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// How a Google node signs in. Drive, its trigger, Docs, Gmail and the Gmail
// Trigger have an Authentication choice in n8n and here, under the same values.
// n8n's Calendar and Tasks nodes know OAuth2 alone.

// googleSignIn reads n8n's Authentication, which an export leaves out at its
// default: a service account on version 1 of Google Drive and Google Docs, and
// OAuth2 on everything else. Then the one credential the file names says it,
// and the default only where it names both or none. computed is a choice that an
// expression makes.
func googleSignIn(node Node, oauthType string, serviceAccountByDefault bool) (authentication string, computed bool) {
	authentication, computed = chatSelector(node, "authentication", "")
	if authentication != "" || computed {
		return authentication, computed
	}
	_, signedIn := node.Credentials[oauthType]
	_, serviceAccount := node.Credentials[credentials.GoogleServiceAccountType]
	if signedIn == serviceAccount {
		serviceAccount = serviceAccountByDefault
	}
	if serviceAccount {
		return nodes.GoogleAuthServiceAccount, false
	}
	return nodes.GoogleAuthOAuth2, false
}

func atVersionOne(node Node) bool { return node.TypeVersion > 0 && node.TypeVersion < 2 }

func never(Node) bool { return false }

// googleSignInToKilas writes the sign-in down where it is a service account.
// OAuth2 is this node's default.
func googleSignInToKilas(parameters map[string]any, node Node, oauthType string, serviceAccountByDefault func(Node) bool) {
	if authentication, computed := googleSignIn(node, oauthType, serviceAccountByDefault(node)); !computed && authentication == nodes.GoogleAuthServiceAccount {
		parameters["authentication"] = authentication
	}
}

// googleCredentialInUse is the credential a node signs in with, of the two that
// a file names after a switch from one to the other.
func googleCredentialInUse(oauthType string, serviceAccountByDefault func(Node) bool) func(node Node) []string {
	return func(node Node) []string {
		listed := sortedKeys(node.Credentials)
		if len(listed) < 2 {
			return listed
		}
		authentication, computed := googleSignIn(node, oauthType, serviceAccountByDefault(node))
		switch {
		case computed:
			return listed
		case authentication == nodes.GoogleAuthServiceAccount:
			return []string{credentials.GoogleServiceAccountType}
		}
		return []string{oauthType}
	}
}

// googleDriveTriggerToKilas carries the trigger's parameters, whose names are
// n8n's.
func googleDriveTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	googleSignInToKilas(parameters, node, credentials.GoogleDriveOAuthType, never)
	return parameters, issues
}

// withoutGoogleSignIn exports a node whose n8n counterpart knows OAuth2 alone.
func withoutGoogleSignIn(toN8N func(workflow.Node) (map[string]any, []Lossy)) func(workflow.Node) (map[string]any, []Lossy) {
	return func(node workflow.Node) (map[string]any, []Lossy) {
		parameters, lossy := toN8N(node)
		delete(parameters, "authentication")
		if stringParameter(node.Parameters, "authentication") == nodes.GoogleAuthServiceAccount {
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "authentication",
				Reason: "this node signs in with a service account, and n8n's node signs in with OAuth2 only: connect a Google account to it there",
			})
		}
		return parameters, lossy
	}
}
