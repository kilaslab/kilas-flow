package nodes

import "strings"

func SetGoogleAPIRootsForTest(drive, gmail string) func() {
	previousDrive, previousUpload, previousGmail := driveAPIRoot, driveUploadAPIRoot, gmailAPIRoot
	if drive != "" {
		driveAPIRoot = strings.TrimRight(drive, "/")
		// The upload endpoint sits beside the API on the same host, as
		// Google's does: …/drive/v3 → …/upload/drive/v3.
		driveUploadAPIRoot = strings.TrimSuffix(driveAPIRoot, "/drive/v3") + "/upload/drive/v3"
	}
	if gmail != "" {
		gmailAPIRoot = strings.TrimRight(gmail, "/")
	}
	return func() {
		driveAPIRoot, driveUploadAPIRoot, gmailAPIRoot = previousDrive, previousUpload, previousGmail
	}
}
