package loadoptions

// SetGoogleSheetsBasesForTest aims the Sheets loaders at a stub and returns the
// function that puts the real addresses back. An empty argument leaves that
// base alone.
func SetGoogleSheetsBasesForTest(drive, sheets string) func() {
	previousDrive, previousSheets := googleDriveBase, googleSheetsBase
	if drive != "" {
		googleDriveBase = drive
	}
	if sheets != "" {
		googleSheetsBase = sheets
	}
	return func() { googleDriveBase, googleSheetsBase = previousDrive, previousSheets }
}

// SetGoogleServiceAccountTokenURLForTest aims the service-account exchange of
// the Sheets loaders registered afterwards at a stub, and returns the function
// that puts Google's own endpoint back.
func SetGoogleServiceAccountTokenURLForTest(tokenURL string) func() {
	previous := googleServiceAccountTokenURL
	googleServiceAccountTokenURL = tokenURL
	return func() { googleServiceAccountTokenURL = previous }
}
